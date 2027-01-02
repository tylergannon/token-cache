package cache

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

func localOriginalType(name string) (suffix, mediaType string) {
	switch ext := strings.ToLower(filepath.Ext(name)); ext {
	case ".png":
		return ext, "image/png"
	case ".jpg", ".jpeg":
		return ext, "image/jpeg"
	case ".gif":
		return ext, "image/gif"
	case ".webp":
		return ext, "image/webp"
	case ".mp4":
		return ext, "video/mp4"
	case ".pdf":
		return ext, "application/pdf"
	case ".txt":
		return ext, "text/plain"
	case ".html", ".htm":
		// Store the original bytes with a plain-text suffix so the path
		// does not identify an active HTML document.
		return ".html.txt", "text/html"
	default:
		return "", ""
	}
}

func validOriginalName(name string) bool {
	return name == filepath.Base(name) && utf8.ValidString(name) &&
		!strings.ContainsRune(name, '\\') && strings.IndexFunc(name, unicode.IsControl) < 0
}

func readLocalOriginal(path string) (name, suffix string, data []byte, err error) {
	if path == "" {
		return "", "", nil, errors.New("choose a local file")
	}
	name = filepath.Base(path)
	suffix, mediaType := localOriginalType(name)
	if suffix == "" || !validOriginalName(name) {
		return "", "", nil, errors.New("choose a local PNG, JPEG, GIF, WebP, MP4, TXT, HTML or PDF file")
	}
	content, err := readSelectedFile(path)
	if err != nil {
		return "", "", nil, fmt.Errorf("open local original: %w", err)
	}
	validText := utf8.Valid(content) && bytes.IndexByte(content, 0) < 0
	detected := http.DetectContentType(content)
	switch mediaType {
	case "text/plain":
		if !validText {
			return "", "", nil, errors.New("choose a UTF-8 text file")
		}
	case "text/html":
		// UTF-8 fragments may lack a recognizable document header.
		if !validText && !(strings.HasPrefix(detected, "text/html;") && bytes.IndexByte(content, 0) < 0) {
			return "", "", nil, errors.New("choose a text HTML file")
		}
	default:
		if detected != mediaType {
			return "", "", nil, fmt.Errorf("file content does not match the %s extension", filepath.Ext(name))
		}
	}
	return name, suffix, content, nil
}

func readSelectedFile(path string) ([]byte, error) {
	// Inspect the opened file without following a final symlink or blocking
	// on a FIFO. Bound the read in case the file grows after Stat.
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFileSize {
		return nil, errors.New("expected a regular file no larger than 8 MB")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxFileSize+1))
	if err == nil && len(data) > maxFileSize {
		return nil, errors.New("expected a regular file no larger than 8 MB")
	}
	return data, err
}
