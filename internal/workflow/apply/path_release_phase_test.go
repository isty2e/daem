package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/statefile"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/target"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
	workflowrecover "github.com/isty2e/daem/internal/workflow/recover"
)

// Intervene at a real namespace change, not on the Nth filesystem call.
type releaseInterruption struct {
	storagecommit.Adapter
	recoveryDir     string
	loseWitness     bool
	afterSettlement func() error
}

func (store *releaseInterruption) RenameRootedEntry(ctx context.Context, capability rootedpath.CommitCapability, name string, expected mutationfs.EntryIdentity) (mutationfs.CommitOutcome, error) {
	source, err := capability.Destination().LexicalPath()
	if err != nil {
		return mutationfs.CommitOutcome{}, errors.Join(err, capability.Close())
	}
	outcome, err := store.Adapter.RenameRootedEntry(ctx, capability, name, expected)
	if err != nil {
		return outcome, err
	}
	if store.loseWitness && name == journalrecord.ReleaseCommittedName {
		unknown, err := mutationfs.NewCommitOutcome(mutationfs.CommitOutcomeIndeterminate, nil)
		return unknown, errors.Join(err, errors.New("witness reply lost"))
	}
	if filepath.Dir(source) == store.recoveryDir && store.afterSettlement != nil {
		action := store.afterSettlement
		store.afterSettlement = nil
		return outcome, action()
	}
	return outcome, nil
}

func TestManagedPathReleaseRequiresReservation(t *testing.T) {
	paths, selection := installReleasePaths(t)
	input := releaseProjectInput(t, paths, selection)
	plan, err := PlanWrite(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	denied := errors.New("no forward capacity")
	result, err := executeWithReservation(t.Context(), plan, ExecuteOptions{}, func(_ recoverygate.EffectAuthority, structure operationplan.EffectStructure, path string) (*recoverygate.ForwardEffectAuthority, error) {
		demand, err := structure.StatefileDemand(path)
		if err != nil {
			t.Fatal(err)
		}
		if demand.BarrierValidationCalls() == 0 || demand.EnsureCalls() == 0 {
			t.Fatal("reservation omitted the release recheck or the removal")
		}
		return nil, denied
	})
	if !errors.Is(err, denied) || result.ExecutionAttempted || len(result.PathReleases) != 0 {
		t.Fatalf("release ran despite refused reservation: %+v, %v", result.PathReleaseProgress, err)
	}
	assertApplyFileContent(t, paths.StatefilePath, string(before))
	if err := recoverygate.RequireClear(t.Context(), paths); err != nil {
		t.Fatal(err)
	}
}

func TestManagedPathReleaseStopsOnUncertainWitness(t *testing.T) {
	paths, selection := installReleasePaths(t)
	ctx := t.Context()
	plan, err := PlanWrite(ctx, releaseProjectInput(t, paths, selection))
	if err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteWithOptions(ctx, plan, ExecuteOptions{NativeFilesystem: &releaseInterruption{loseWitness: true}})
	if err == nil || !result.ExecutionAttempted || result.RemainderAttempted ||
		result.PathReleaseProgress.Witness.State() != mutationfs.CommitOutcomeIndeterminate ||
		result.ActionCount != 0 || len(result.PathReleases) != 0 {
		t.Fatalf("lost witness reply: %+v, %v", result.PathReleaseProgress, err)
	}
	global := filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md")
	assertApplyFileContent(t, global, "ordinary instructions\n")
	recovery, err := workflowrecover.Plan(ctx, workflowrecover.PlanInput{ManifestPath: paths.ManifestPath})
	if err != nil {
		t.Fatal(err)
	}
	defer recovery.Close()
	if _, err := workflowrecover.Execute(ctx, recovery, workflowrecover.ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}
	assertApplyFileContent(t, global, "ordinary instructions\n")
	assertApplyFileContent(t, filepath.Join(paths.ManifestRoot, "AGENTS.md"), "ordinary instructions\n")
	requireOnlyGlobalInstruction(t, paths.StatefilePath)
}

func TestManagedPathReleaseRechecksRemoval(t *testing.T) {
	for _, tc := range []struct {
		name      string
		intervene func(string) error
		ignore    bool
		retired   bool
		kept      string
	}{
		{"settled with retirement error", func(string) error { return errors.New("retirement interrupted") }, false, false, "ordinary instructions\n"},
		{"strict drift", func(path string) error { return os.WriteFile(path, []byte("edited\n"), 0o600) }, false, true, "edited\n"},
		{"late deferral", func(path string) error { return os.WriteFile(path, []byte("edited\n"), 0o600) }, true, true, "edited\n"},
		{"redirected parent", func(path string) error {
			root := filepath.Dir(path)
			if err := os.Rename(root, root+"-old"); err != nil {
				return err
			}
			if err := os.Mkdir(root+"-new", 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(root+"-new", "AGENTS.md"), []byte("ordinary instructions\n"), 0o600); err != nil {
				return err
			}
			return os.Symlink(root+"-new", root)
		}, false, true, "ordinary instructions\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			paths, selection := installReleasePaths(t)
			input := releaseProjectInput(t, paths, selection)
			if tc.ignore {
				input.ConflictPolicy = IgnoreConflicts
			}
			plan, err := PlanWrite(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			global := filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md")
			intervened := false
			store := releaseInterruption{recoveryDir: paths.RecoveryDir, afterSettlement: func() error {
				intervened = true
				return tc.intervene(global)
			}}
			result, err := ExecuteWithOptions(ctx, plan, ExecuteOptions{NativeFilesystem: &store})
			if !intervened || (err == nil) != tc.ignore || result.PathReleaseProgress.Retired() != tc.retired ||
				!result.UncompensatedEffectsAttempted || result.RemainderAttempted || len(result.PathReleases) != 1 || result.ActionCount != 1 {
				t.Fatalf("retirement observed=%v, actions=%d, release=%+v, err=%v", intervened, result.ActionCount, result.PathReleaseProgress, err)
			}
			if tc.ignore && (len(result.DeferredOutputs) != 1 || !result.DeferredOutputs[0].Late) {
				t.Fatalf("late deferral: %+v", result.DeferredOutputs)
			}
			assertApplyFileContent(t, filepath.Join(paths.ManifestRoot, "AGENTS.md"), "ordinary instructions\n")
			assertApplyFileContent(t, global, tc.kept)
			requireOnlyGlobalInstruction(t, paths.StatefilePath)
		})
	}
}

func TestManagedPathReleaseKeepsEarlierDeferral(t *testing.T) {
	paths, selection := installReleasePaths(t)
	ctx := t.Context()
	input := releaseProjectInput(t, paths, selection)
	input.ConflictPolicy = IgnoreConflicts
	global := filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md")
	writeApplyFile(t, global, "edited\n")
	skillFile := filepath.Join(paths.ManifestRoot, "review", "SKILL.md")
	content := "---\nname: review\ndescription: Review a change\n---\nReview.\n"
	writeApplyFile(t, skillFile, content)
	writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n[[skill]]\nname='review'\nscope='project'\nsource={path='./review',mode='vendor'}\n")
	if _, err := workflowlock.RunLock(ctx, workflowlock.LockInput{ManifestPath: paths.ManifestPath}); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanWrite(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	store := releaseInterruption{recoveryDir: paths.RecoveryDir, afterSettlement: func() error {
		return os.WriteFile(global, []byte("ordinary instructions\n"), 0o600)
	}}
	result, err := ExecuteWithOptions(ctx, plan, ExecuteOptions{NativeFilesystem: &store})
	if err != nil || len(result.DeferredOutputs) != 1 || result.DeferredOutputs[0].Late || result.ActionCount != 2 {
		t.Fatalf("previously deferred removal was not preserved: %v, %v", err, result.DeferredOutputs)
	}
	assertApplyFileContent(t, global, "ordinary instructions\n")
	assertApplyFileContent(t, filepath.Join(paths.ManifestRoot, ".agents", "skills", "review", "SKILL.md"), content)
}

func TestNamedReleaseKeepsUnselectedRemoval(t *testing.T) {
	ctx := t.Context()
	paths, selection := installReleasePaths(t)
	input := releaseProjectInput(t, paths, selection)
	named, err := ParseNamedSelection([]string{"instruction/project"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	input.NamedSelection = named
	preview, err := PlanDryRun(ctx, input)
	if err != nil || preview.PreviewFingerprint == "" || len(preview.PathReleases) != 1 {
		t.Fatalf("named release preview: %v, %v", preview.PathReleases, err)
	}
	input.ExpectedFingerprint = preview.PreviewFingerprint
	plan, err := PlanWrite(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteWithOptions(ctx, plan, ExecuteOptions{})
	if err != nil || result.RemainderAttempted || result.ActionCount != 1 || len(result.PathReleases) != 1 {
		t.Fatalf("named release: %d actions, %v", result.ActionCount, err)
	}
	assertApplyFileContent(t, filepath.Join(paths.ManifestRoot, "AGENTS.md"), "ordinary instructions\n")
	assertApplyFileContent(t, filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md"), "ordinary instructions\n")
	requireOnlyGlobalInstruction(t, paths.StatefilePath)
	if stale, err := PlanWrite(ctx, input); err == nil {
		stale.Close()
		t.Fatal("reused approval after the release disappeared from the plan")
	}
}

func requireOnlyGlobalInstruction(t *testing.T, path string) {
	t.Helper()
	state, err := statefile.LoadPhysical(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if rows := state.Snapshot().ManagedPaths(); len(rows) != 1 || rows[0].Scope() != target.ScopeGlobal {
		t.Fatalf("expected only the global instruction to remain managed, got %+v", rows)
	}
}

func TestManagedPathReleaseWithAdoption(t *testing.T) {
	for _, tc := range []struct {
		name   string
		remove bool
	}{
		{"matching existing file", false},
		{"registration cannot become creation", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			paths := documentProtectionCommandFixture(t, false)
			release := installDeclaredInstructions(t, paths)
			source := filepath.Join(paths.ManifestRoot, "instructions.md")
			writeApplyFile(t, paths.ManifestPath, fmt.Sprintf("version=1\ntargets=['codex']\n[instructions.global]\nsource=%q\n", source))
			if _, err := workflowlock.RunLock(ctx, workflowlock.LockInput{ManifestPath: paths.ManifestPath}); err != nil {
				t.Fatal(err)
			}
			input := pathReleaseInput(t, paths, release)
			input.ManageUnmanagedMatches = true
			global := filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md")
			writeApplyFile(t, global, "ordinary instructions\n")
			before, err := os.Stat(global)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := PlanWrite(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			store := &releaseInterruption{recoveryDir: paths.RecoveryDir}
			if tc.remove {
				store.afterSettlement = func() error { return os.Remove(global) }
			}
			result, err := ExecuteWithOptions(ctx, plan, ExecuteOptions{NativeFilesystem: store})
			if (err != nil) != tc.remove || !result.PathReleaseProgress.Retired() || len(result.PathReleases) != 1 {
				t.Fatalf("release with adoption: %+v, %v", result.PathReleaseProgress, err)
			}
			assertApplyFileContent(t, filepath.Join(paths.ManifestRoot, "AGENTS.md"), "ordinary instructions\n")
			after, err := os.Stat(global)
			if tc.remove {
				if !errors.Is(err, os.ErrNotExist) || result.ActionCount != 1 {
					t.Fatalf("unapproved creation: %v, %d actions", err, result.ActionCount)
				}
				return
			}
			if err != nil || !os.SameFile(before, after) || result.ActionCount != 2 {
				t.Fatalf("file was not adopted in place: %v, %d actions", err, result.ActionCount)
			}
			requireOnlyGlobalInstruction(t, paths.StatefilePath)
		})
	}
}

func TestManagedPathReleaseGlobalBeforeProjectCreate(t *testing.T) {
	for _, tc := range []struct {
		name      string
		intervene func(home, registry string, original []byte) error
	}{
		{"independent creation", nil},
		{"released claim reappears", func(_ string, registry string, original []byte) error { return os.WriteFile(registry, original, 0o600) }},
		{"released parent changes", func(home, _ string, _ []byte) error {
			if err := os.Rename(home, home+"-before"); err != nil {
				return err
			}
			if err := os.Mkdir(home+"-other", 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(home+"-other", "AGENTS.md"), []byte("ordinary instructions\n"), 0o600); err != nil {
				return err
			}
			return os.Symlink(home+"-other", home)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			paths := documentProtectionCommandFixture(t, false)
			project := filepath.Join(paths.ManifestRoot, "AGENTS.md")
			home := os.Getenv("CODEX_HOME")
			source := filepath.Join(paths.ManifestRoot, "instructions.md")
			writeApplyFile(t, paths.ManifestPath, fmt.Sprintf("version=1\ntargets=['codex']\n[instructions.global]\nsource=%q\n", source))
			if _, err := workflowlock.RunLock(ctx, workflowlock.LockInput{ManifestPath: paths.ManifestPath}); err != nil {
				t.Fatal(err)
			}
			selection := installDeclaredInstructions(t, paths)
			before, err := os.ReadFile(paths.OwnershipRegistryPath)
			if err != nil {
				t.Fatal(err)
			}

			writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n[instructions.project]\nsource='./instructions.md'\n")
			if _, err := workflowlock.RunLock(ctx, workflowlock.LockInput{ManifestPath: paths.ManifestPath}); err != nil {
				t.Fatal(err)
			}
			plan, err := PlanWrite(ctx, pathReleaseInput(t, paths, selection))
			if err != nil {
				t.Fatal(err)
			}
			store := &releaseInterruption{recoveryDir: paths.RecoveryDir}
			if tc.intervene != nil {
				store.afterSettlement = func() error { return tc.intervene(home, paths.OwnershipRegistryPath, before) }
			}
			result, err := ExecuteWithOptions(ctx, plan, ExecuteOptions{NativeFilesystem: store})
			if (err != nil) != (tc.intervene != nil) || !result.PathReleaseProgress.Retired() || len(result.PathReleases) != 1 {
				t.Fatalf("global release: %d actions, %+v, %v", result.ActionCount, result.PathReleaseProgress, err)
			}
			assertApplyFileContent(t, filepath.Join(home, "AGENTS.md"), "ordinary instructions\n")
			if tc.intervene != nil {
				if _, err := os.Lstat(project); !errors.Is(err, os.ErrNotExist) || result.ActionCount != 1 {
					t.Fatalf("continued with changed authority: %d actions, %v", result.ActionCount, err)
				}
				return
			}
			assertApplyFileContent(t, project, "ordinary instructions\n")
		})
	}
}
