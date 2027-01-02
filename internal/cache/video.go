package cache

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const MaxVideoDurationMS = 120_000
const MaxVideoStills = 8

type VideoDerivatives struct {
	Directory    string  `json:"directory"`
	SourceSHA256 string  `json:"sourceSHA256"`
	FrameTimesMS []int64 `json:"frameTimesMS"`
}

type GeneratedVideo struct {
	SourceID     string
	SourceSHA256 string
	Transcript   []byte
	Frames       []GeneratedStill
}

type GeneratedStill struct {
	TimeMS int64
	PNG    []byte
}

func VideoTime(ms int64) string {
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

func (d VideoDerivatives) TranscriptPath() string {
	return path.Join(d.Directory, "transcript.vtt")
}

func (d VideoDerivatives) FramePath(at int64) string {
	return path.Join(d.Directory, fmt.Sprintf("still-%06d.png", at))
}

func (s Source) videoOriginalName(dir string) (string, error) {
	name := "library/" + s.ID + ".mp4"
	if s.Kind != "local" || !validID(s.ID) || !strings.EqualFold(filepath.Ext(s.Reference), ".mp4") ||
		(s.File != name && s.File != libraryPath(dir, name)) {
		return "", errors.New("select a retained local MP4 original")
	}
	return name, nil
}

// ReadVideoOriginal bounds the read to the existing local-original limit and
// keeps media tools away from the caller's original path and the topic folder.
func ReadVideoOriginal(dir string, source Source) ([]byte, error) {
	name, err := source.videoOriginalName(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat("library")
	if err != nil || !info.IsDir() {
		return nil, errors.New("topic library is missing or is a symbolic link")
	}
	file, err := root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFileSize {
		return nil, errors.New("expected a retained regular MP4 no larger than 8 MB")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxFileSize+1))
	if len(data) > maxFileSize {
		return nil, errors.New("retained video exceeds the 8 MB proof limit")
	}
	return data, err
}

func (s Source) HasVideoDerivatives(dir string) bool {
	if s.Video == nil {
		return false
	}
	_, err := s.videoOriginalName(dir)
	prefix := "library/" + s.ID + "-video-"
	suffix, hasPrefix := strings.CutPrefix(s.Video.Directory, prefix)
	hash, hashErr := hex.DecodeString(s.Video.SourceSHA256)
	if err != nil || !hasPrefix || !validID(suffix) || hashErr != nil || len(hash) != sha256.Size ||
		len(s.Video.FrameTimesMS) == 0 || len(s.Video.FrameTimesMS) > MaxVideoStills {
		return false
	}
	prev := int64(-1)
	for _, at := range s.Video.FrameTimesMS {
		if at <= prev || at >= MaxVideoDurationMS {
			return false
		}
		prev = at
	}
	return true
}

// CheckVideoDerivativeFiles verifies that the catalog's artifact paths can be
// opened before a command exposes the set as available.
func (s Source) CheckVideoDerivativeFiles(dir string) error {
	if !s.HasVideoDerivatives(dir) {
		return errors.New("invalid stored video derivative metadata")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	files := []string{s.Video.TranscriptPath()}
	for _, at := range s.Video.FrameTimesMS {
		files = append(files, s.Video.FramePath(at))
	}
	for _, name := range files {
		if err := checkVideoDerivativeFile(root, name); err != nil {
			return fmt.Errorf("stored video derivative %s is unavailable: %w", name, err)
		}
	}
	return nil
}

func checkVideoDerivativeFile(root *os.Root, name string) error {
	file, err := root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxFileSize {
		return errors.New("expected a nonempty regular file no larger than 8 MB")
	}
	return nil
}

func saveVideoDerivatives(dir string, output *GeneratedVideo) error {
	if output == nil {
		return errors.New("missing generated video artifacts")
	}
	var sources catalog
	catalogPath := filepath.Join(dir, catalogName)
	if err := readJSON(catalogPath, &sources); err != nil {
		return err
	}
	i := slices.IndexFunc(sources.Sources, func(source Source) bool { return source.ID == output.SourceID })
	if i < 0 {
		return errors.New("the local original no longer exists")
	}
	source := &sources.Sources[i]
	original, err := ReadVideoOriginal(dir, *source)
	if err != nil {
		return err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(original))
	if digest != output.SourceSHA256 {
		return errors.New("retained original changed during video derivation")
	}
	if source.Video != nil {
		if source.HasVideoDerivatives(dir) && source.Video.SourceSHA256 == digest {
			return source.CheckVideoDerivativeFiles(dir)
		}
		return errors.New("the source already has derivatives for a different original or invalid metadata")
	}
	if !bytes.HasPrefix(output.Transcript, []byte("WEBVTT\n\n")) || !utf8.Valid(output.Transcript) {
		return errors.New("expected a UTF-8 WebVTT transcript")
	}
	video := &VideoDerivatives{
		Directory: "library/" + source.ID + "-video-" + newID(), SourceSHA256: digest,
	}
	for _, frame := range output.Frames {
		video.FrameTimesMS = append(video.FrameTimesMS, frame.TimeMS)
		info, err := png.DecodeConfig(bytes.NewReader(frame.PNG))
		if err != nil || info.Width < 1 || info.Height < 1 || info.Width > 960 || info.Height > 960 {
			return errors.New("expected a generated PNG still no larger than 960 pixels per side")
		}
	}
	source.Video = video
	if !source.HasVideoDerivatives(dir) {
		return errors.New("expected distinct, ascending video still times")
	}
	stage, err := os.MkdirTemp(dir, ".video-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := writeFile(filepath.Join(stage, path.Base(video.TranscriptPath())), output.Transcript); err != nil {
		return err
	}
	for _, frame := range output.Frames {
		if err := writeFile(filepath.Join(stage, path.Base(video.FramePath(frame.TimeMS))), frame.PNG); err != nil {
			return err
		}
	}
	final := filepath.Join(dir, video.Directory)
	if err := publishNewDirectory(stage, final); err != nil {
		return err
	}
	sources.Refreshed = time.Now().UTC().Format(time.RFC3339Nano)
	if err := writeJSON(catalogPath, sources); err != nil {
		os.RemoveAll(final)
		return err
	}
	return nil
}
