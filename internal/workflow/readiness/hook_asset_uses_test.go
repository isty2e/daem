package readiness

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/reconcile"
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
		want reconcile.HookEvidence
	}{
		{"recorded root", root + suffix, reconcile.HookYes},
		{"same root through an alias with spaces", alias + suffix, reconcile.HookYes},
		{"different root with the same asset suffix", other + suffix, reconcile.HookNo},
		{"different file at the same root", root + suffix + ".backup", reconcile.HookNo},
		{"missing root", root + "/lost" + suffix, reconcile.HookUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got, _ := paths.reference(asset, []string{test.path}, nil); got != test.want {
				t.Fatalf("reference matched = %v, want %v for %q", got, test.want, test.path)
			}
		})
	}
}
