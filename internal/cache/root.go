package cache

import (
	"os"
	"path/filepath"
)

var libraryAppName = "Token Cache"

// DefaultRoot is the library selected by this build and its launch environment.
func DefaultRoot() string {
	if root := os.Getenv("TOKEN_CACHE_ROOT"); root != "" {
		return root
	}
	return filepath.Join(os.Getenv("HOME"), "Library", "Application Support", libraryAppName, "Topics")
}
