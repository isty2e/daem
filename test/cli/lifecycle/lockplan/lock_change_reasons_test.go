package cli_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestLockChangeReasonsDistinguishRevisionFromContent(t *testing.T) {
	testkit.RequireGit(t)

	for _, changeContent := range []bool{false, true} {
		t.Run(fmt.Sprintf("content_changed=%t", changeContent), func(t *testing.T) {
			root := t.TempDir()
			repo := testkit.InitGitRepository(t, root)
			testkit.WriteFile(t, repo, "AGENTS.md", "original instructions\n")
			firstRevision := testkit.CommitRepository(t, repo, "initial instructions")
			manifest := filepath.Join(root, "daem.toml")
			testkit.WriteFile(t, root, "daem.toml", fmt.Sprintf(`
version = 1
targets = ["codex"]

[instructions.project]
source = { git = %q, path = "AGENTS.md", ref = "main" }
`, filepath.ToSlash(repo)))
			runLockReasonCLI(t, "lock", "--manifest", manifest)
			runLockReasonCLI(t, "apply", "--manifest", manifest, "--yes")
			lockPath := filepath.Join(root, "daem.lock.toml")
			before, err := os.ReadFile(lockPath)
			if err != nil {
				t.Fatal(err)
			}

			if changeContent {
				testkit.WriteFile(t, repo, "AGENTS.md", "updated instructions\n")
			} else {
				testkit.WriteFile(t, repo, "unselected.txt", "advance revision without changing instructions\n")
			}
			secondRevision := testkit.CommitRepository(t, repo, "advance source")
			runLockReasonCLI(t, "status", "--check", "--manifest", manifest)

			wantReasons := "resolved_ref,derivation"
			wantAction := "noop"
			wantExecuted := 0
			wantContent := "original instructions\n"
			if changeContent {
				wantReasons = "resolved_ref,content_hash,derivation"
				wantAction = "update"
				wantExecuted = 1
				wantContent = "updated instructions\n"
			}

			wantCompact := "source revision: changed"
			if changeContent {
				wantCompact += "\n      source fingerprint: changed"
			}
			for _, args := range [][]string{
				{"update", "instruction/project", "--dry-run"},
				{"update", "instruction/project", "--dry-run", "--verbose"},
				{"outdated"},
				{"outdated", "--verbose"},
			} {
				output := runLockReasonCLI(t, append(args, "--manifest", manifest)...)
				want := " changed=" + wantReasons + "\n"
				if !strings.Contains(strings.Join(args, " "), "--verbose") {
					want = "      " + wantCompact + "\n"
					if strings.Contains(compactLockBlock(string(output), "~ instruction/project"), "derivation:") {
						t.Fatalf("default %v repeats a direct derivation:\n%s", args, output)
					}
				}
				if !bytes.Contains(output, []byte(want)) {
					t.Fatalf("%v output = %s, want change reasons %q", args, output, want)
				}
				for _, private := range []string{repo, firstRevision, secondRevision, "sha256:"} {
					if !strings.Contains(strings.Join(args, " "), "--verbose") && bytes.Contains(output, []byte(private)) {
						t.Fatalf("default %v output discloses %q: %s", args, private, output)
					}
				}
			}

			syncPreview := clijson.DecodeLock(t, runLockReasonCLI(t, "lock", "--dry-run", "--json", "--manifest", manifest))
			if syncPreview.HasChanges == nil || *syncPreview.HasChanges {
				t.Fatal("lock would move a pinned branch")
			}
			payload := clijson.DecodeLock(t, runLockReasonCLI(t, "update", "instruction", "project", "--dry-run", "--json", "--manifest", manifest))
			code, out, stderr := testkit.RunCapturedCLI("outdated", "instruction/project", "--check", "--json", "--manifest", manifest)
			if code != 1 || stderr != "" {
				t.Fatalf("outdated --check: %d %s", code, stderr)
			}
			checked := clijson.DecodeLock(t, []byte(out))
			if checked.Command != "outdated" || checked.Mode != "check" || payload.Command != "update" || payload.Mode != "dry-run" || !reflect.DeepEqual(checked.SubjectChanges, payload.SubjectChanges) {
				t.Fatal("selected previews disagree")
			}
			if payload.ChangeCounts.Changed != 1 {
				t.Fatalf("changed lock entries = %d, want 1", payload.ChangeCounts.Changed)
			}
			found := false
			for _, change := range payload.SubjectChanges {
				if change.Status != "changed" {
					continue
				}
				found = true
				if change.Before == nil || change.After == nil || change.Before.ExactSupply == nil || change.After.ExactSupply == nil {
					t.Fatalf("changed entry lacks exact identities: %+v", change)
				}
				old, new := change.Before.ExactSupply, change.After.ExactSupply
				if old.ResolvedRef != firstRevision || new.ResolvedRef != secondRevision || old.SourceID != new.SourceID || old.Kind != new.Kind {
					t.Fatalf("exact identity revision transition = %+v -> %+v", old, new)
				}
				if (old.ContentHash != new.ContentHash) != changeContent {
					t.Fatalf("content hashes = %q -> %q, content_changed=%t", old.ContentHash, new.ContentHash, changeContent)
				}
			}
			if !found {
				t.Fatal("lock JSON omitted the changed identity")
			}
			afterPreview, err := os.ReadFile(lockPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, afterPreview) {
				t.Fatal("dry-run or outdated changed the lockfile")
			}

			runLockReasonCLI(t, "lock", "--manifest", manifest)
			if !bytes.Equal(before, testkit.ReadFile(t, lockPath)) {
				t.Fatal("ordinary lock advanced the branch")
			}
			written := runLockReasonCLI(t, "update", "--manifest", manifest, "instruction/project")
			if !bytes.Contains(written, []byte(wantCompact)) {
				t.Fatalf("update output = %s, want change reasons %q", written, wantCompact)
			}
			plan := clijson.DecodePlan(t, runLockReasonCLI(t, "status", "--json", "--manifest", manifest))
			if plan.HasErrors || len(plan.Actions) != 1 || plan.Actions[0].Kind != wantAction {
				t.Fatalf("status plan = %+v, want one %s output entry", plan, wantAction)
			}
			result := clijson.DecodeApplyResult(t, runLockReasonCLI(t, "apply", "--yes", "--json", "--manifest", manifest))
			if result.HasErrors || result.ActionCount != wantExecuted {
				t.Fatalf("apply result = %+v, want %d executed actions", result, wantExecuted)
			}
			testkit.AssertFileContent(t, filepath.Join(root, "AGENTS.md"), wantContent)
		})
	}
}

func TestLockContentHashChangeDoesNotPredictNormalizedInstructionWork(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("executable-class changes require Unix file permissions")
	}

	root := t.TempDir()
	manifest := filepath.Join(root, "daem.toml")
	source := filepath.Join(root, "instructions", "AGENTS.md")
	destination := filepath.Join(root, "AGENTS.md")
	const content = "unchanged instruction bytes\n"
	testkit.WriteFile(t, root, "instructions/AGENTS.md", content)
	if err := os.Chmod(source, 0o644); err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, root, "daem.toml", `
version = 1
targets = ["codex"]

[instructions.project]
source = "instructions/AGENTS.md"
`)
	runLockReasonCLI(t, "lock", "--manifest", manifest)
	runLockReasonCLI(t, "apply", "--yes", "--manifest", manifest)
	before, err := os.Stat(destination)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(source, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"lock", "--dry-run"}, {"lock", "--dry-run", "--verbose"}} {
		output := runLockReasonCLI(t, append(args, "--manifest", manifest)...)
		want := "source fingerprint: changed\n      derivation: direct -> deterministic transform"
		if strings.Contains(strings.Join(args, " "), "--verbose") {
			want = " changed=content_hash,derivation"
		}
		if !bytes.Contains(output, []byte(want)) {
			t.Fatalf("mode-only lock output = %s, want %q", output, want)
		}
	}
	runLockReasonCLI(t, "lock", "--manifest", manifest)
	plan := clijson.DecodePlan(t, runLockReasonCLI(t, "apply", "--dry-run", "--json", "--manifest", manifest))
	if plan.HasErrors || len(plan.Actions) != 1 || plan.Actions[0].Kind != "noop" || plan.Actions[0].Reason != "already_current" {
		t.Fatalf("normalized instruction plan = %+v, want one current no-op", plan)
	}
	result := clijson.DecodeApplyResult(t, runLockReasonCLI(t, "apply", "--yes", "--json", "--manifest", manifest))
	if result.HasErrors || result.ActionCount != 0 {
		t.Fatalf("normalized instruction apply = %+v, want zero executed actions", result)
	}
	after, err := os.Stat(destination)
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) || !os.SameFile(before, after) {
		t.Fatal("mode-only source change rewrote the normalized output")
	}
	testkit.AssertFileContent(t, destination, content)
}

func TestCompactLockFoldsDerivationOnlyBetweenDirectResolutions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("executable-class changes require Unix file permissions")
	}

	const directMode = 0o644
	sourceModes := []struct {
		name string
		mode os.FileMode
	}{
		{name: "direct", mode: directMode},
		{name: "transform", mode: 0o755},
	}
	for _, before := range sourceModes {
		for _, after := range sourceModes {
			t.Run(before.name+"_to_"+after.name, func(t *testing.T) {
				root := t.TempDir()
				manifest := filepath.Join(root, "daem.toml")
				const sourcePath = "instructions/AGENTS.md"
				source := filepath.Join(root, sourcePath)
				testkit.WriteFile(t, root, "daem.toml", `
version = 1
targets = ["codex"]

[instructions.project]
source = "instructions/AGENTS.md"
`)
				testkit.WriteFile(t, root, sourcePath, "original instructions\n")
				if err := os.Chmod(source, before.mode); err != nil {
					t.Fatal(err)
				}
				runLockReasonCLI(t, "lock", "--manifest", manifest)

				if before.mode == after.mode {
					testkit.WriteFile(t, root, sourcePath, "updated instructions\n")
				}
				if err := os.Chmod(source, after.mode); err != nil {
					t.Fatal(err)
				}

				output := string(runLockReasonCLI(t, "lock", "--dry-run", "--manifest", manifest))
				block := compactLockBlock(output, "~ instruction/project")
				var derivation string
				switch {
				case before.mode == after.mode && before.mode != directMode:
					derivation = "derivation: changed"
				case before.mode == directMode && after.mode != directMode:
					derivation = "derivation: direct -> deterministic transform"
				case before.mode != directMode && after.mode == directMode:
					derivation = "derivation: deterministic transform -> direct"
				}
				if !strings.Contains(block, "source fingerprint: changed") ||
					(derivation == "" && strings.Contains(block, "derivation:")) ||
					(derivation != "" && !strings.Contains(block, derivation)) ||
					strings.Contains(block, "replay:") != (before.mode != after.mode) {
					t.Fatalf("wrong instruction change fields (derivation=%q):\n%s", derivation, output)
				}
			})
		}
	}
}

func TestLockChangeReasonsForAgentConfigDestination(t *testing.T) {
	const (
		originalPath    = "prefs-original.toml"
		revisedPath     = "prefs-revised.toml"
		originalContent = "model = 'original'\neffort = 'normal'\n"
		revisedContent  = "model = 'revised'\neffort = 'normal'\n"
	)
	for _, test := range []struct {
		name, ownership, destination, content, syntax string
		compact, detailed                             string
	}{
		{
			name: "destination only", ownership: "document", destination: revisedPath, content: originalContent,
			compact: "destination path: changed", detailed: "agent_config_destination",
		},
		{
			name: "content only", ownership: "document", destination: originalPath, content: revisedContent,
			compact: "source fingerprint: changed", detailed: "content_hash,derivation",
		},
		{
			name: "document destination and content", ownership: "document", destination: revisedPath, content: revisedContent,
			compact: "source fingerprint: changed\n      destination path: changed", detailed: "content_hash,agent_config_destination,derivation",
		},
		{
			name: "key destinations and content", ownership: "keys", destination: revisedPath, content: revisedContent,
			compact: "source fingerprint: changed\n      destination path: changed", detailed: "content_hash,agent_config_destination,derivation",
		},
		{
			name: "explicit syntax at the same destination", ownership: "document", destination: originalPath, content: originalContent, syntax: "toml",
			compact: "locked contract: changed", detailed: "locked_contract",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			manifest := filepath.Join(root, "daem.toml")
			writeManifest := func(destination, syntax string) {
				t.Helper()
				declaration := fmt.Sprintf(`
version = 1
targets = ["codex"]

[[agent_config]]
id = "preferences"
targets = ["codex"]
scope = "project"
path = %q
source = "settings.toml"
ownership = %q
`, destination, test.ownership)
				if syntax != "" {
					declaration += fmt.Sprintf("syntax = %q\n", syntax)
				}
				testkit.WriteFile(t, root, "daem.toml", declaration)
			}

			writeManifest(originalPath, "")
			testkit.WriteFile(t, root, "settings.toml", originalContent)
			runLockReasonCLI(t, "lock", "--manifest", manifest)
			writeManifest(test.destination, test.syntax)
			testkit.WriteFile(t, root, "settings.toml", test.content)

			wantPathReasons := 0
			if test.destination != originalPath {
				wantPathReasons = 1
			}
			for _, view := range []struct {
				args    []string
				compact bool
			}{
				{args: []string{"lock", "--dry-run"}, compact: true},
				{args: []string{"lock", "--dry-run", "--verbose"}},
			} {
				output := string(runLockReasonCLI(t, append(view.args, "--manifest", manifest)...))
				if view.compact {
					block := compactLockBlock(output, "~ agent-config/preferences")
					if !strings.Contains(block, "file source: project\n      "+test.compact) ||
						strings.Count(output, "destination path: changed") != wantPathReasons {
						t.Fatalf("%v: wrong compact resource fields:\n%s", view.args, output)
					}
				} else {
					resource, reason := `resource="agent-config/preferences"`, " scope=project changed="+test.detailed
					matchingRows := 0
					for line := range strings.SplitSeq(output, "\n") {
						if strings.Contains(line, resource) && strings.HasSuffix(line, reason) {
							matchingRows++
						}
					}
					if matchingRows != 1 || strings.Count(output, "agent_config_destination") != wantPathReasons {
						t.Fatalf("%v: wrong verbose resource fields:\n%s", view.args, output)
					}
				}
				if strings.Contains(output, originalPath) || strings.Contains(output, revisedPath) {
					t.Fatalf("%v disclosed a destination:\n%s", view.args, output)
				}
			}
		})
	}
}

func runLockReasonCLI(t *testing.T, args ...string) []byte {
	t.Helper()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exit := testkit.RunCLI(args, &stdout, &stderr); exit != 0 || stderr.Len() != 0 {
		t.Fatalf("RunCLI(%v) exit=%d stdout=%q stderr=%q", args, exit, stdout.String(), stderr.String())
	}
	return stdout.Bytes()
}
