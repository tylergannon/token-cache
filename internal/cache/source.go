package cache

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var timestampPattern = regexp.MustCompile(`^(?:[0-9]+:)?[0-9]{1,2}:[0-5][0-9]$`)

func validateSource(source Source) error {
	if _, err := topicName(source.Title); err != nil {
		return errors.New("enter a source title on one line (up to 256 bytes)")
	}
	switch source.Kind {
	case "text":
		if source.File == "" && source.Note == "" {
			return errors.New("enter a text note or choose a local UTF-8 text file")
		}
	case "local":
		suffix, _ := localOriginalType(source.Reference)
		if suffix == "" || !validOriginalName(source.Reference) ||
			source.File != "library/"+source.ID+suffix || source.Timestamp != "" || source.Image != "" {
			return errors.New("expected a local original with a filename and its own stored file")
		}
	case "web", "video":
		link, err := url.ParseRequestURI(source.Reference)
		if err != nil || link == nil || (link.Scheme != "https" && link.Scheme != "http") || link.Hostname() == "" || link.User != nil {
			return errors.New("enter a full http or https URL without embedded credentials")
		}
		if source.Kind == "video" && !timestampPattern.MatchString(source.Timestamp) {
			return errors.New("enter a video timestamp as MM:SS or H:MM:SS")
		}
	default:
		return errors.New("choose text, local, web or video")
	}
	return nil
}

func addSource(dir string, request Request) error {
	source := Source{
		ID: newID(), Title: strings.TrimSpace(request.Title), Kind: strings.ToLower(strings.TrimSpace(request.Kind)),
		Reference: strings.TrimSpace(request.Reference), Timestamp: strings.TrimSpace(request.Timestamp),
		Note: strings.TrimSpace(request.Note),
	}
	if request.Path != "" && source.Kind == "text" {
		source.File = "library/" + source.ID + ".txt"
	}
	var original []byte
	if source.Kind == "local" {
		if request.Reference != "" || request.Timestamp != "" || request.ImagePath != "" {
			return errors.New("a local original takes a file, title and optional note")
		}
		name, suffix, data, err := readLocalOriginal(request.Path)
		if err != nil {
			return err
		}
		source.Reference = name
		source.File = "library/" + source.ID + suffix
		original = data
	}
	if request.RenderedText != "" && (source.Kind != "web" || !utf8.ValidString(request.RenderedText) || strings.ContainsRune(request.RenderedText, 0)) {
		return errors.New("rendered source text must be UTF-8 from a web source")
	}
	if err := validateSource(source); err != nil {
		return err
	}
	var sources catalog
	path := filepath.Join(dir, catalogName)
	if err := readJSON(path, &sources); err != nil {
		return err
	}

	var saved []string
	cleanup := true
	defer func() {
		if cleanup {
			for _, path := range saved {
				os.Remove(path)
			}
		}
	}()

	if source.Kind == "local" || source.Kind == "text" || request.RenderedText != "" {
		content := original
		if request.RenderedText != "" {
			content = []byte(request.RenderedText)
			source.File = "library/" + source.ID + ".txt"
		}
		if source.Kind == "text" {
			content = []byte(source.Note)
			source.File = "library/" + source.ID + ".txt"
		}
		if source.Kind == "text" && request.Path != "" {
			var err error
			content, err = readFile(request.Path)
			if err != nil {
				return fmt.Errorf("open local text file: %w", err)
			}
			if !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
				return errors.New("choose a UTF-8 text file")
			}
			if source.Note == "" {
				source.Note = preview(content)
			}
			if source.Reference == "" {
				source.Reference = filepath.Base(request.Path)
			}
		}
		path := filepath.Join(dir, source.File)
		if err := writeFile(path, content); err != nil {
			return err
		}
		saved = append(saved, path)
	}

	if source.Kind == "video" && request.ImagePath != "" {
		data, err := readFile(request.ImagePath)
		if err != nil {
			return fmt.Errorf("open screenshot: %w", err)
		}
		config, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || config.Width > 8192 || config.Height > 8192 {
			return errors.New("choose a PNG or JPEG screenshot up to 8192 pixels per side")
		}
		source.Image = "library/" + source.ID + "." + format
		path := filepath.Join(dir, source.Image)
		if err := writeFile(path, data); err != nil {
			return err
		}
		saved = append(saved, path)
	}

	sources.Sources = append(sources.Sources, source)
	sources.Refreshed = time.Now().UTC().Format(time.RFC3339Nano)
	if err := writeJSON(path, sources); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func preview(content []byte) string {
	if len(content) <= 4096 {
		return string(content)
	}
	return strings.ToValidUTF8(string(content[:4096]), "") + "\n\n[Preview. Open the local file for the rest.]"
}
