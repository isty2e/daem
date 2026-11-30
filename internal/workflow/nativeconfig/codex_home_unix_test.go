//go:build darwin || linux

package nativeconfig

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/observe/codexplugin"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/subprocess"
)

func TestBoundCodexChildCanUseDefaultBeforeOrAfterCreation(t *testing.T) {
	userHome, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", userHome)
	t.Setenv("CODEX_HOME", "")
	paths, err := daempaths.Resolve(filepath.Join(userHome, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	approved, err := codexplugin.ObserveHome(t.Context(), paths, physicalwork.NewPathBudget())
	if err != nil || approved.Exists() {
		t.Fatalf("fresh default home: %v", err)
	}
	defaultHome := filepath.Join(userHome, ".codex")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())

	var child map[string]string
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
			child = map[string]string{}
			for _, entry := range request.Env {
				name, value, _ := strings.Cut(entry, "=")
				child[name] = value
			}
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})
	bound := BindCodexHome(executor, paths, approved.Reference())
	attempt := subprocess.CommandAttemptRequest{Command: "codex"}
	if result := bound.Execute(t.Context(), attempt); !result.Succeeded() {
		t.Fatal(result.ErrorDetail())
	}
	if _, set := child["CODEX_HOME"]; set || child["HOME"] != userHome {
		t.Fatalf("first launch did not use captured default selection: HOME=%q CODEX_HOME set=%t", child["HOME"], set)
	}
	if _, err := os.Stat(defaultHome); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("binding unexpectedly made a directory: %v", err)
	}
	if err := os.Mkdir(defaultHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if result := bound.Execute(t.Context(), attempt); !result.Succeeded() || child["CODEX_HOME"] != defaultHome {
		t.Fatalf("creating the approved namespace changed its selection: %q, %v", child["CODEX_HOME"], result.ErrorDetail())
	}
}

func TestBoundCodexChildRefusesRetargetedAlias(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	original, replacement := filepath.Join(root, "original"), filepath.Join(root, "replacement")
	for _, dir := range []string{original, replacement} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	selector := filepath.Join(root, "alias")
	if err := os.Symlink(original, selector); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", "alias")
	paths, err := daempaths.Resolve(filepath.Join(root, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	approved, err := codexplugin.ObserveHome(t.Context(), paths, physicalwork.NewPathBudget())
	if err != nil {
		t.Fatal(err)
	}

	var launches int
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Runner: func(_ context.Context, request subprocess.CommandRequest) subprocess.CommandResult {
			launches++
			var got []string
			for _, entry := range request.Env {
				if strings.HasPrefix(entry, "CODEX_HOME=") {
					got = append(got, entry)
				}
			}
			if len(got) != 1 || got[0] != "CODEX_HOME="+original {
				t.Fatalf("relative selector was not bound to one physical home: %v", got)
			}
			return subprocess.CommandResult{Started: true, HasExitCode: true, ExitCode: 0}
		},
	})
	bound := BindCodexHome(executor, paths, approved.Reference())
	attempt := subprocess.CommandAttemptRequest{Command: "codex"}
	if result := bound.Execute(t.Context(), attempt); !result.Succeeded() {
		t.Fatal(result.ErrorDetail())
	}
	if err := os.Remove(selector); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(replacement, selector); err != nil {
		t.Fatal(err)
	}
	if result := bound.Execute(t.Context(), attempt); result.RunnerInvoked() || result.Succeeded() || launches != 1 {
		t.Fatal("replaced alias reached the child runner")
	}
}
