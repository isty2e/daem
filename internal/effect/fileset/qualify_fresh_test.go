package fileset

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestQualifyFreshControlsRefusesEvidenceOverlapThroughDirectoryAlias(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(root, "project")
	stateDir := filepath.Join(project, ".daem")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(project, alias); err != nil {
		t.Fatal(err)
	}

	path := transactionDir(stateDir)
	control, err := NewFileRetain(path)
	if err != nil {
		t.Fatal(err)
	}
	proposed := []FileTarget{control}
	expected := []RecoveryTarget{{Path: path}}
	for _, selected := range []string{stateDir, filepath.Join(alias, ".daem")} {
		err := QualifyFreshControls(t.Context(), selected, proposed, expected, commitPointTestBudget(t))
		if !errors.Is(err, ErrRecoveryIntentMismatch) {
			t.Fatalf("control overlapping its own evidence was not refused for %q: %v", selected, err)
		}
	}
}
