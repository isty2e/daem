//go:build darwin || linux

package invocation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/subprocess"
)

func TestInvocationRefusesMissingOrExpiredAuthorityBeforeArm(t *testing.T) {
	for _, change := range []string{"unprepared", "released lease", "changed mode"} {
		t.Run(change, func(t *testing.T) {
			fixture, layout, bind := invocationFixture(t)
			var input InvocationInput
			if change != "unprepared" {
				input = prepareInvocationFixture(t, fixture, layout)
			}
			switch change {
			case "released lease":
				if err := layout.Leases.Release(); err != nil {
					t.Fatal(err)
				}
			case "changed mode":
				if err := os.Chmod(fixture.Documents[0], 0o640); err != nil {
					t.Fatal(err)
				}
			}
			marker := filepath.Join(fixture.Paths.ManifestRoot, "must-not-run")
			result, err := ExecuteInvocation(t.Context(), input, subprocess.CommandExecutor{}, subprocess.CommandAttemptRequest{Command: "/usr/bin/touch", Args: []string{marker}}, bind, nil)
			if err == nil {
				t.Fatal("invocation accepted without current authority")
			}
			if _, attempted := result.Process(); attempted {
				t.Fatal("refused invocation reached process execution")
			}
			if _, present := result.Protection(); present {
				t.Fatal("refused invocation published protection")
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("refused invocation reached command execution", err)
			}
			if rows, err := fixture.Store.LoadPendingProtections(t.Context()); err != nil || len(rows) != 0 {
				t.Fatal("refused invocation changed the registry", err)
			}
		})
	}
}

func TestInvocationPreparationDoesNotFreezeFinalFileInode(t *testing.T) {
	fixture, layout, bind := invocationFixture(t)
	input := prepareInvocationFixture(t, fixture, layout)
	for _, path := range fixture.Documents {
		replacement := path + ".replacement"
		if err := os.WriteFile(replacement, []byte("malformed host payload\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(replacement, path); err != nil {
			t.Fatal(err)
		}
	}
	result, err := ExecuteInvocation(t.Context(), input, subprocess.CommandExecutor{}, subprocess.CommandAttemptRequest{Command: "/bin/true"}, bind, nil)
	if err != nil {
		t.Fatal("ordinary inode replacement invalidated prepared invocation", err)
	}
	assertInvocationSettled(t, fixture, result)
}
