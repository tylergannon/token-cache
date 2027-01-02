package cache

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	manifestName = "topic.json"
	catalogName  = "sources.json"
	indexName    = "index/README.md"
	maxFileSize  = 8 << 20
)

type Store struct {
	root string
}

func New(root string) *Store {
	return &Store{root: root}
}

type manifest struct {
	Version   int    `json:"version"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	ParentID  string `json:"parentID"`
	Revision  int    `json:"revision"`
	Cadence   string `json:"cadence"`
	RateLimit string `json:"rateLimit"`
}

type catalog struct {
	Refreshed string   `json:"refreshed"`
	Sources   []Source `json:"sources"`
}

func (s *Store) Apply(request Request) (Snapshot, error) {
	// The directory inode is the shared lock. Reads do not create a lock file,
	// and all rebuilt app and CLI instances serialize across processes.
	if request.Action != "list" {
		if err := os.MkdirAll(s.root, 0700); err != nil {
			return Snapshot{}, err
		}
	}
	root, err := os.Open(s.root)
	if request.Action == "list" && errors.Is(err, fs.ErrNotExist) {
		return Snapshot{Topics: []Topic{}, Sources: []Source{}}, nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	defer root.Close()
	mode := unix.LOCK_EX
	if request.Action == "list" {
		mode = unix.LOCK_SH
	}
	for {
		err = unix.Flock(int(root.Fd()), mode)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("lock cache library: %w", err)
	}

	if request.Action == "export" {
		dir, err := s.topicDir(request.ID)
		if err != nil {
			return Snapshot{}, err
		}
		path, err := s.exportTopic(dir, request.Path)
		if err != nil {
			return Snapshot{}, err
		}
		return Snapshot{SelectedID: request.ID, ExportPath: path, Message: "Portable topic folder exported."}, nil
	}
	selected, message, err := s.perform(request)
	if err != nil {
		return Snapshot{}, err
	}
	return s.snapshot(selected, message)
}

func (s *Store) perform(request Request) (string, string, error) {
	id := request.ID
	switch request.Action {
	case "list":
		return id, "", nil
	case "create":
		name, err := topicName(request.Name)
		if err != nil {
			return "", "", err
		}
		if request.ParentID != "" {
			if _, err := s.topicDir(request.ParentID); err != nil {
				return "", "", fmt.Errorf("parent topic: %w", err)
			}
		}
		item := manifest{
			Version: 1, Name: name, ParentID: request.ParentID, Revision: 1,
			Cadence: strings.TrimSpace(request.Cadence), RateLimit: strings.TrimSpace(request.RateLimit),
		}
		id, err = s.install(item, "")
		return id, "Topic created.", err
	case "import":
		id, err := s.copyTopic(request.Path, false, request.Name)
		return id, "Topic folder imported as a local copy.", err
	}

	dir, err := s.topicDir(id)
	if err != nil {
		return "", "", err
	}
	switch request.Action {
	case "add":
		return id, "Source saved to the local cache.", addSource(dir, request)
	case "index":
		return id, "Local index rebuilt.", rebuildIndex(dir)
	case "derive":
		return id, "Local video derivatives saved.", saveVideoDerivatives(dir, request.VideoOutput)
	case "metadata":
		var item manifest
		if err := readJSON(filepath.Join(dir, manifestName), &item); err != nil {
			return "", "", err
		}
		previous := item
		if !request.KeepCadence {
			item.Cadence = strings.TrimSpace(request.Cadence)
		}
		if !request.KeepRateLimit {
			item.RateLimit = strings.TrimSpace(request.RateLimit)
		}
		if item == previous {
			return id, "Maintenance settings already match.", nil
		}
		item.Revision++
		return id, "Maintenance settings saved.", writeJSON(filepath.Join(dir, manifestName), item)
	case "clone":
		id, err := s.copyTopic(dir, true, request.Name)
		return id, "Independent local copy created.", err
	default:
		return "", "", fmt.Errorf("unknown cache action %q", request.Action)
	}
}

func (s *Store) topicDir(id string) (string, error) {
	if !validID(id) {
		return "", errors.New("select a topic first")
	}
	dir := filepath.Join(s.root, id)
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("topic folder is missing or is a symbolic link")
	}
	return dir, nil
}

func (s *Store) snapshot(selected, message string) (Snapshot, error) {
	result := Snapshot{Topics: []Topic{}, Sources: []Source{}, Message: message}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return Snapshot{}, err
	}

	catalogs := make(map[string]catalog)
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		dir := filepath.Join(s.root, entry.Name())
		var item manifest
		if err := readJSON(filepath.Join(dir, manifestName), &item); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return Snapshot{}, err
		}
		if item.Version != 1 || item.ID != entry.Name() {
			return Snapshot{}, fmt.Errorf("invalid manifest in %s", dir)
		}
		var sources catalog
		if err := readJSON(filepath.Join(dir, catalogName), &sources); err != nil {
			return Snapshot{}, err
		}
		absoluteDir, err := filepath.Abs(dir)
		if err != nil {
			return Snapshot{}, err
		}
		topic := Topic{
			ID: item.ID, Name: item.Name, ParentID: item.ParentID,
			Revision: item.Revision + len(sources.Sources), Cadence: item.Cadence,
			RateLimit: item.RateLimit, Refreshed: sources.Refreshed,
			Path: absoluteDir, SourceCount: len(sources.Sources),
		}
		topic.IndexState = "missing"
		indexed, err := os.Lstat(filepath.Join(dir, indexName))
		if err == nil && indexed.Mode().IsRegular() {
			topic.Indexed = indexed.ModTime().UTC().Format(time.RFC3339)
			topic.IndexState, err = currentIndexState(filepath.Join(dir, indexName), sources)
			if err != nil {
				return Snapshot{}, err
			}
		}
		if topic.IndexState == "current" {
			for _, source := range sources.Sources {
				if source.Video == nil {
					continue
				}
				if err := source.CheckVideoDerivativeFiles(absoluteDir); err != nil {
					topic.IndexState = "stale"
					topic.IndexArtifactError = err.Error()
					break
				}
			}
		}
		catalogs[topic.ID] = sources
		result.Topics = append(result.Topics, topic)
	}
	slices.SortFunc(result.Topics, func(a, b Topic) int {
		if byName := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); byName != 0 {
			return byName
		}
		return strings.Compare(a.ID, b.ID)
	})

	if len(result.Topics) == 0 {
		return result, nil
	}
	if _, exists := catalogs[selected]; !exists {
		selected = result.Topics[0].ID
	}
	for _, topic := range result.Topics {
		if topic.ID != selected {
			continue
		}
		sources := catalogs[topic.ID]
		for _, source := range sources.Sources {
			source.File = libraryPath(topic.Path, source.File)
			source.Image = libraryPath(topic.Path, source.Image)
			result.Sources = append(result.Sources, source)
		}
		result.SelectedID = selected
		if topic.IndexState != "missing" {
			result.Index, err = readIndex(topic, sources)
			if err != nil {
				return Snapshot{}, err
			}
		}
		break
	}
	return result, nil
}

func validID(id string) bool {
	return id != "" && len(id) < 65 && strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-')
	}) == -1
}

func topicName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > 256 || strings.ContainsAny(name, "\r\n\x00") {
		return "", errors.New("enter a topic name on one line (up to 256 bytes)")
	}
	return name, nil
}

func newID() string {
	return strings.ToLower(rand.Text())
}

func libraryPath(root, name string) string {
	if filepath.IsLocal(name) && filepath.Clean(name) == name && strings.HasPrefix(name, "library/") {
		return filepath.Join(root, name)
	}
	return ""
}

func readFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFileSize {
		return nil, fmt.Errorf("expected a regular file no larger than 8 MB: %s", path)
	}
	return os.ReadFile(path)
}

func readJSON(path string, value any) error {
	data, err := readFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	return nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'))
}

func writeFile(path string, data []byte) error {
	if len(data) > maxFileSize {
		return errors.New("file exceeds the 8 MB proof limit")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".writing-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
