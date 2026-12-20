// Package host observes MCP role addresses and reader settings for diagnostics.
package host

import (
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/effect/mutation"
)

// ObserveEntry compares by directory entry, not by the inode currently installed there.
func ObserveEntry(path string, err error) observe.RoleEntry {
	if err != nil {
		return observe.RoleEntry{}
	}
	key, err := mutation.CanonicalDirectoryEntryKey(path)
	if err != nil {
		return observe.RoleEntry{Path: path}
	}
	return observe.RoleEntry{Path: path, Key: key}
}
