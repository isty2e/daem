package execute

import (
	"path/filepath"
	"testing"
)

func TestJournalCleanupPathsRequireCanonicalAbsoluteRecoveryRoot(t *testing.T) {
	root := t.TempDir()
	separator := string(filepath.Separator)
	tests := []struct {
		name string
		path string
	}{
		{name: "empty"},
		{name: "relative", path: "recovery"},
		{
			name: "noncanonical",
			path: filepath.Join(root, "parent") +
				separator + ".." + separator + "recovery",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := (JournalCleanupPaths{RecoveryDir: test.path}).validate()
			if err == nil {
				t.Fatalf("JournalCleanupPaths.validate accepted %q", test.path)
			}
		})
	}

	canonical := filepath.Join(t.TempDir(), "recovery")
	if err := (JournalCleanupPaths{RecoveryDir: canonical}).validate(); err != nil {
		t.Fatalf("JournalCleanupPaths.validate(%q): %v", canonical, err)
	}
}
