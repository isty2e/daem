package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRunApplyRejectsYesWithDryRun(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runWithoutTerminal([]string{"apply", "--dry-run", "--yes"}, &stdout, &stderr)
	if exitCode != 2 {
		t.Fatalf("exitCode = %d, want 2", exitCode)
	}
	if !strings.Contains(stderr.String(), "--dry-run and --yes are mutually exclusive") {
		t.Fatalf("stderr = %q, want mutually exclusive diagnostic", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

func TestRunApplyRequiresYesForNonInteractiveMutatingApply(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runWithoutTerminal([]string{"apply"}, &stdout, &stderr)
	if exitCode != 2 {
		t.Fatalf("exitCode = %d, want 2", exitCode)
	}
	if !strings.Contains(stderr.String(), "non-interactive apply requires --yes") {
		t.Fatalf("stderr = %q, want --yes diagnostic", stderr.String())
	}
	if !strings.Contains(stderr.String(), "daem apply --dry-run") {
		t.Fatalf("stderr = %q, want dry-run hint", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

func TestRunApplyDelegatedRoutesRequireYesForNonInteractiveApply(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runWithoutTerminal([]string{"apply"}, &stdout, &stderr)
	if exitCode != 2 {
		t.Fatalf("exitCode = %d, want 2", exitCode)
	}
	if !strings.Contains(stderr.String(), "non-interactive apply requires --yes") {
		t.Fatalf("stderr = %q, want --yes diagnostic", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

func TestRunApplyJSONRequiresDryRunOrYes(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runWithoutTerminal([]string{"apply", "--json"}, &stdout, &stderr)
	if exitCode != 2 {
		t.Fatalf("exitCode = %d, want 2", exitCode)
	}
	var payload struct {
		Command string
		Error   struct{ Kind, Message string }
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil || stderr.Len() != 0 || payload.Command != "apply" || payload.Error.Kind != "usage" || !strings.Contains(payload.Error.Message, "--json requires --dry-run or --yes") {
		t.Fatalf("invalid JSON usage diagnostic: decode=%v payload=%#v stderr=%q", err, payload, stderr.String())
	}
}

func TestRunApplyRejectsUnknownFlag(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runWithoutTerminal([]string{"apply", "--unknown", "--yes"}, &stdout, &stderr)
	if exitCode != 2 {
		t.Fatalf("exitCode = %d, want 2", exitCode)
	}
	if !strings.Contains(stderr.String(), "flag provided but not defined: -unknown") {
		t.Fatalf("stderr = %q, want unknown flag diagnostic", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

func TestRunApplyRejectsRemovedAdoptExistingFlag(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runWithoutTerminal([]string{"apply", "--adopt-existing", "--dry-run"}, &stdout, &stderr)
	if exitCode != 2 {
		t.Fatalf("exitCode = %d, want 2", exitCode)
	}
	if !strings.Contains(stderr.String(), "flag provided but not defined: -adopt-existing") {
		t.Fatalf("stderr = %q, want removed flag diagnostic", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

func TestRunApplyKeepsDryRunYesRejection(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runWithoutTerminal([]string{"apply", "--dry-run", "--yes"}, &stdout, &stderr)
	if exitCode != 2 {
		t.Fatalf("exitCode = %d, want 2", exitCode)
	}
	if !strings.Contains(stderr.String(), "--dry-run and --yes are mutually exclusive") {
		t.Fatalf("stderr = %q, want mutually exclusive diagnostic", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want no runtime/readiness wording", stdout.String())
	}
}

func TestRunApplyRejectsIncompletePreviewApproval(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, example := range []struct {
		name string
		args []string
	}{
		{"empty fingerprint", []string{"--yes", "--only", "instruction/project", "--expect-plan="}},
		{"no selection", []string{"--yes", "--expect-plan", digest}},
		{"no write", []string{"--dry-run", "--only", "instruction/project", "--expect-plan", digest}},
	} {
		t.Run(example.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"apply", "--json"}, example.args...)
			if code := runWithoutTerminal(args, &stdout, &stderr); code != 2 {
				t.Fatalf("incomplete approval exit = %d, want usage error: %s%s", code, stdout.String(), stderr.String())
			}
			var payload struct{ Error struct{ Kind string } }
			if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil || payload.Error.Kind != "usage" || stderr.Len() != 0 {
				t.Fatalf("incomplete approval did not produce one JSON usage error: %v; %s%s", err, stdout.String(), stderr.String())
			}
		})
	}
}
