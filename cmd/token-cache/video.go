package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"example.com/token-cache/internal/cache"
)

//go:embed speech.py
var speechAdapter string

type speechCue struct {
	StartMS int64  `json:"startMS"`
	EndMS   int64  `json:"endMS"`
	Text    string `json:"text"`
}

func (call invocation) deriveVideo(store *cache.Store, topic cache.Topic, snapshot cache.Snapshot) (any, int) {
	source, err := findSource(snapshot.Sources, call.args[1])
	if err != nil {
		return call.failure(err, call.command("source list", nil, call.args[0]))
	}
	original, err := cache.ReadVideoOriginal(topic.Path, source)
	if err != nil {
		return call.failure(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(original))
	if source.Video != nil {
		if !source.HasVideoDerivatives(topic.Path) || source.Video.SourceSHA256 != digest {
			return call.failure(errors.New("existing video derivatives do not match the retained original"))
		}
		return call.sourceView(topic, snapshot, false)
	}
	output, err := generateVideo(original, call.values["python"], call.values["model"])
	if err != nil {
		return call.failure(err, call.hint("source", "derive", "--help"))
	}
	output.SourceID = source.ID
	output.SourceSHA256 = digest
	update, err := store.Apply(cache.Request{Action: "derive", ID: topic.ID, VideoOutput: output})
	if err != nil {
		return call.failure(err)
	}
	return call.sourceView(selectedTopic(update), update, false)
}

func generateVideo(original []byte, python, model string) (*cache.GeneratedVideo, error) {
	if model == "" {
		return nil, errors.New("provide --model with an existing local faster-whisper model directory")
	}
	model, err := filepath.Abs(model)
	if err != nil {
		return nil, err
	}
	// Requiring the tokenizer also rules out faster-whisper's tokenizer fallback.
	for _, name := range []string{"model.bin", "tokenizer.json", "config.json"} {
		if info, err := os.Stat(filepath.Join(model, name)); err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("the local faster-whisper model directory needs %s", name)
		}
	}
	if python == "" {
		python = "python3"
	}
	python, err = localExecutable(python)
	if err != nil {
		return nil, fmt.Errorf("find the local Python interpreter: %w", err)
	}
	ffmpeg, err := localExecutable("ffmpeg")
	if err != nil {
		return nil, fmt.Errorf("find local FFmpeg: %w", err)
	}
	temp, err := os.MkdirTemp("", "token-cache-derive-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(temp)
	input := filepath.Join(temp, "original.mp4")
	if err := os.WriteFile(input, original, 0600); err != nil {
		return nil, err
	}
	pcm := filepath.Join(temp, "speech.pcm")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	env := []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + temp, "TMPDIR=" + temp, "HF_HOME=" + temp,
		"HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "HF_HUB_DISABLE_TELEMETRY=1",
	}
	decode := []string{"-nostdin", "-v", "error", "-filter_threads", "1", "-threads", "1", "-max_pixels", "8294400",
		"-protocol_whitelist", "file,pipe", "-f", "mov", "-enable_drefs", "0", "-use_absolute_path", "0", "-i", input}
	if _, err := videoTool(ctx, temp, env, ffmpeg, append(decode, "-map", "0:a:0",
		"-t", "120.01", "-ac", "1", "-ar", "16000", "-f", "s16le", pcm)...); err != nil {
		return nil, fmt.Errorf("decode local MP4 audio: %w", err)
	}
	info, err := os.Stat(pcm)
	if err != nil {
		return nil, err
	}
	if info.Size() == 0 || info.Size() > cache.MaxVideoDurationMS*32 {
		return nil, errors.New("video derivation requires an audio track no longer than two minutes")
	}
	payload, err := videoTool(ctx, temp, env, python, "-I", "-B", "-c", speechAdapter, model, pcm)
	if err != nil {
		return nil, fmt.Errorf("transcribe locally with faster-whisper: %w", err)
	}
	var cues []speechCue
	if err := json.Unmarshal(payload, &cues); err != nil {
		return nil, fmt.Errorf("read timestamps from local recognizer: %w", err)
	}
	if len(cues) == 0 {
		return nil, errors.New("no speech detected in the local video")
	}

	var transcript strings.Builder
	transcript.WriteString("WEBVTT\n\n")
	var prev int64
	for _, cue := range cues {
		if cue.StartMS < prev || cue.EndMS <= cue.StartMS || cue.EndMS > info.Size()/32+1 ||
			cue.Text == "" || strings.IndexFunc(cue.Text, unicode.IsControl) >= 0 {
			return nil, errors.New("the local recognizer returned an invalid speech cue")
		}
		prev = cue.EndMS
		text := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(cue.Text)
		fmt.Fprintf(&transcript, "%s --> %s\n%s\n\n", cache.VideoTime(cue.StartMS), cache.VideoTime(cue.EndMS), text)
	}
	output := &cache.GeneratedVideo{Transcript: []byte(transcript.String())}
	for _, cue := range cues[:min(len(cues), cache.MaxVideoStills)] {
		at := cue.StartMS + (cue.EndMS-cue.StartMS)/2
		frame, err := videoTool(ctx, temp, env, ffmpeg, append(decode, "-ss", cache.VideoTime(at),
			"-map", "0:v:0", "-frames:v", "1", "-vf", "scale=w='min(960,iw)':h='min(960,ih)':force_original_aspect_ratio=decrease",
			"-threads", "1", "-pix_fmt", "rgb24", "-c:v", "png", "-f", "image2pipe", "pipe:1")...)
		if err != nil {
			return nil, fmt.Errorf("extract a still at %s: %w", cache.VideoTime(at), err)
		}
		output.Frames = append(output.Frames, cache.GeneratedStill{TimeMS: at, PNG: frame})
	}
	return output, nil
}

func localExecutable(name string) (string, error) {
	found, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	return filepath.Abs(found)
}

func videoTool(ctx context.Context, dir string, env []string, executable string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir, cmd.Env = dir, env
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if failure, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(failure.Stderr)))
		}
	}
	return output, err
}
