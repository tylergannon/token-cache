package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The registry is the user's collection of separately managed libraries. It
// records where each named library lives; it never holds library content.
type libraryEntry struct {
	Name     string `json:"name"`
	Location string `json:"location"`
	Added    string `json:"added"`
}

type registry struct {
	path      string
	Libraries []libraryEntry `json:"libraries"`
}

func subjectHome() (string, error) {
	if h := os.Getenv("SUBJECT_HOME"); h != "" {
		return filepath.Abs(h)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Subjective"), nil
}

func loadRegistry() (*registry, error) {
	home, err := subjectHome()
	if err != nil {
		return nil, err
	}
	r := &registry{path: filepath.Join(home, "libraries.json")}
	data, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, r); err != nil {
		return nil, fmt.Errorf("library registry %s is unreadable: %v", r.path, err)
	}
	sort.Slice(r.Libraries, func(i, j int) bool { return r.Libraries[i].Name < r.Libraries[j].Name })
	return r, nil
}

func (r *registry) save() error {
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}

func (r *registry) find(name string) (libraryEntry, bool) {
	for _, e := range r.Libraries {
		if strings.EqualFold(e.Name, name) {
			return e, true
		}
	}
	return libraryEntry{}, false
}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func (r *registry) add(name, loc string) (libraryEntry, error) {
	if !nameRE.MatchString(name) || reserved[name] {
		return libraryEntry{}, fmt.Errorf("%q cannot be a library name; use lowercase letters, digits, '.', '_' or '-', and not a command word", name)
	}
	if e, ok := r.find(name); ok {
		return libraryEntry{}, fmt.Errorf("a library named %s already exists at %s", e.Name, e.Location)
	}
	e := libraryEntry{Name: name, Location: loc, Added: time.Now().UTC().Format(time.RFC3339)}
	r.Libraries = append(r.Libraries, e)
	return e, r.save()
}

// A project opts into libraries with a small reference file at its root. The
// file names libraries; the libraries themselves stay in the shared registry.
const projectFile = ".subjective.json"

type project struct {
	Root      string   `json:"-"`
	Libraries []string `json:"libraries"`
}

// findProject walks up from dir to the nearest project file.
func findProject(dir string) (*project, error) {
	for d := dir; ; d = filepath.Dir(d) {
		data, err := os.ReadFile(filepath.Join(d, projectFile))
		if err == nil {
			p := &project{Root: d}
			if err := json.Unmarshal(data, p); err != nil {
				return nil, fmt.Errorf("%s is unreadable: %v", filepath.Join(d, projectFile), err)
			}
			return p, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if filepath.Dir(d) == d {
			return nil, nil
		}
	}
}

// projectRootFor chooses where `use` records an association: an existing
// project file, else the enclosing Git worktree, else the current directory.
func projectRootFor(dir string) (*project, error) {
	p, err := findProject(dir)
	if err != nil || p != nil {
		return p, err
	}
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return &project{Root: d}, nil
		}
		if filepath.Dir(d) == d {
			return &project{Root: dir}, nil
		}
	}
}

func (p *project) save() error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(p.Root, projectFile), append(data, '\n'), 0o644)
}

func (p *project) has(name string) bool {
	for _, n := range p.Libraries {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}
