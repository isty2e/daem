package cache

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/mutation"
)

// CanonicalRootPath resolves ambient ancestor aliases while rejecting a
// symlink or non-directory at the selected cache-root path itself.
func CanonicalRootPath(value string) (string, error) {
	absolute, err := filepath.Abs(value)
	if err != nil {
		return "", err
	}
	physical, err := mutation.CanonicalDirectoryEntryPath(filepath.Clean(absolute))
	if err != nil {
		return "", fmt.Errorf("resolve cache root ancestors %q: %w", value, err)
	}
	info, err := os.Lstat(physical)
	if errors.Is(err, fs.ErrNotExist) {
		return physical, nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect cache root %q: %w", value, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("cache root selection %q contains a symbolic-link component", value)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("cache root %q is not a directory", value)
	}
	return physical, nil
}

// CreatesDirectory reports whether preparing root would also create directory.
// Compare physical entry keys: the two selections may use different aliases.
func CreatesDirectory(root, directory string) (bool, error) {
	if _, err := os.Lstat(directory); !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}

	parent, err := mutation.CanonicalDirectoryEntryKey(directory)
	if err != nil {
		return false, err
	}
	child, err := mutation.CanonicalDirectoryEntryKey(root)
	if err != nil {
		return false, err
	}
	relative, err := filepath.Rel(parent, child)
	if err != nil {
		return false, err
	}
	return filepath.IsLocal(relative), nil
}
