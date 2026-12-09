package readiness

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecordedHookAssetReferenceUsesTheSameRootAndEntry(t *testing.T) {
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "linked project")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()

	const suffix = "/.daem/hook-assets/guard/sha256-example/asset"
	asset := recordedHookAsset{root: root, suffix: suffix}
	paths := recordedHookPaths{roots: make(map[string]os.FileInfo)}
	for _, test := range []struct {
		name string
		path string
		want bool
	}{
		{"recorded root", root + suffix, true},
		{"same root through an alias with spaces", alias + suffix, true},
		{"same root in a file URL", "file://" + root + suffix, true},
		{"different root with the same asset suffix", other + suffix, false},
		{"different file at the same root", root + suffix + ".backup", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := "runner --file=\"" + test.path + "\" --verify"
			if got := paths.references(command, asset); got != test.want {
				t.Fatalf("reference matched = %v, want %v for %q", got, test.want, command)
			}
		})
	}
}
