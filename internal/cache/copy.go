package cache

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func (s *Store) copyTopic(from string, clone bool, name string) (string, error) {
	if from == "" {
		return "", errors.New("choose a Token Cache topic folder")
	}
	info, err := os.Lstat(from)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("choose a folder, with its topic.json and sources.json inside")
	}
	var item manifest
	if err := readJSON(filepath.Join(from, manifestName), &item); err != nil {
		return "", fmt.Errorf("open a Token Cache topic folder: %w", err)
	}
	if item.Version != 1 {
		return "", errors.New("unsupported topic folder version")
	}
	if name == "" {
		name = item.Name
		if clone {
			name += " Copy"
		}
	}
	item.Name, err = topicName(name)
	if err != nil {
		return "", err
	}
	if !clone {
		item.ParentID = ""
	}
	return s.install(item, from)
}

func (s *Store) install(item manifest, from string) (string, error) {
	temp, err := os.MkdirTemp(s.root, ".topic-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	item.ID = newID()
	if err := writeTopic(temp, item, from); err != nil {
		return "", err
	}
	return item.ID, os.Rename(temp, filepath.Join(s.root, item.ID))
}

func (s *Store) exportTopic(from, destination string) (string, error) {
	if destination == "" {
		return "", errors.New("choose a new folder for the export")
	}
	destination, err := filepath.Abs(destination)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(destination))
	if err != nil {
		return "", fmt.Errorf("choose an existing export parent directory: %w", err)
	}
	root, err := filepath.EvalSymlinks(s.root)
	if err != nil {
		return "", err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", err
	}
	destination = filepath.Join(parent, filepath.Base(destination))
	rel, err := filepath.Rel(root, destination)
	if err != nil {
		return "", err
	}
	if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("choose an export destination outside the managed library")
	}
	var item manifest
	if err := readJSON(filepath.Join(from, manifestName), &item); err != nil {
		return "", err
	}
	item.ParentID = ""
	temp, err := os.MkdirTemp(parent, ".token-cache-export-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	if err := writeTopic(temp, item, from); err != nil {
		return "", err
	}
	if err := publishNewDirectory(temp, destination); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return "", errors.New("export folder already exists; choose a new destination")
		}
		return "", fmt.Errorf("publish export: %w", err)
	}
	return destination, nil
}

func writeTopic(dir string, item manifest, from string) error {
	for _, component := range []string{"library", "index"} {
		if err := os.Mkdir(filepath.Join(dir, component), 0700); err != nil {
			return err
		}
	}
	if err := writeJSON(filepath.Join(dir, manifestName), item); err != nil {
		return err
	}
	if from == "" {
		return writeJSON(filepath.Join(dir, catalogName), catalog{Sources: []Source{}})
	}
	return copyContents(from, dir)
}

func copyContents(from, dest string) error {
	root, err := os.OpenRoot(from)
	if err != nil {
		return err
	}
	defer root.Close()

	// Copy the source catalog and library. Build a fresh index for the new topic
	// if the original has an index. That keeps the entrypoint title and links local.
	var total int64
	for _, path := range []string{catalogName, "library"} {
		err := fs.WalkDir(root.FS(), path, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			target := filepath.Join(dest, path)
			if entry.IsDir() {
				return os.MkdirAll(target, 0700)
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || info.Size() > maxFileSize {
				return fmt.Errorf("cannot copy %s: expected a regular file no larger than 8 MB", path)
			}
			total += info.Size()
			if total > 100<<20 {
				return errors.New("topic copy exceeds the 100 MB proof limit")
			}
			data, err := fs.ReadFile(root.FS(), path)
			if err != nil {
				return err
			}
			return writeFile(target, data)
		})
		if err != nil {
			return err
		}
	}

	var sources catalog
	if err := readJSON(filepath.Join(dest, catalogName), &sources); err != nil {
		return err
	}
	seen := make(map[string]bool)
	for _, source := range sources.Sources {
		if !validID(source.ID) || seen[source.ID] {
			return fmt.Errorf("invalid or duplicate source ID %q", source.ID)
		}
		seen[source.ID] = true
		if err := validateSource(source); err != nil {
			return fmt.Errorf("source %q: %w", source.Title, err)
		}
		files := []string{source.File, source.Image}
		if source.Video != nil {
			if !source.HasVideoDerivatives(dest) {
				return fmt.Errorf("invalid video derivatives for source %q", source.Title)
			}
			files = append(files, source.Video.TranscriptPath())
			for _, at := range source.Video.FrameTimesMS {
				files = append(files, source.Video.FramePath(at))
			}
		}
		for _, name := range files {
			if name == "" {
				continue
			}
			path := libraryPath(dest, name)
			if path == "" {
				return fmt.Errorf("source file must be within the library: %s", name)
			}
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("source file must be a regular file: %s", name)
			}
		}
	}

	_, err = root.Stat(indexName)
	switch {
	case err == nil:
		return rebuildIndex(dest)
	case errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return err
	}
}
