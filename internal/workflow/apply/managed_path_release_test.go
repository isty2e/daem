package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/desired/skill"
	desiredtest "github.com/isty2e/daem/internal/desired/testfixture"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/keypath"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/lock"

	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/sourcetest"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
	"github.com/isty2e/daem/internal/workflow/readiness"
	workflowrecover "github.com/isty2e/daem/internal/workflow/recover"
)

func TestUnmanagedNameWithoutPlacementSelectsNoOtherWork(t *testing.T) {
	id, err := entity.New(entity.KindSkill, "lint")
	if err != nil {
		t.Fatal(err)
	}
	unit, err := desired.NewManagementUnit(id, target.ScopeProject, target.TargetCodex, keypath.KeyPath{})
	if err != nil {
		t.Fatal(err)
	}
	selection, err := desired.NewUnmanagedSet([]desired.ManagementUnit{unit})
	if err != nil {
		t.Fatal(err)
	}
	environment := desiredtest.Environment(t, desired.Spec{
		Targets: []target.Target{target.TargetCodex}, Defaults: desiredtest.Defaults(t, target.ScopeProject, skill.InstallModeCopy), Unmanaged: selection,
	})
	available, err := readiness.FromManifestLockAndState(environment, lock.File{}, durable.EmptySnapshot(), nil)
	if err != nil {
		t.Fatal(err)
	}
	targets, err := targetselection.ForAvailableTargets(available, []string{"codex"})
	if err != nil {
		t.Fatal(err)
	}
	request, err := ParseNamedSelection([]string{"skill/lint"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := request.resolve(lock.LockedSection{}, targets, durable.EmptySnapshot(), environment)
	if err != nil || !selected.Restricted() || len(selected.Subjects()) != 0 {
		t.Fatalf("repeated selection should authorize no outputs: %v, %v", selected, err)
	}
}

func TestNamedReleaseIncludesExcludedRecipeAtAnotherConsumersPath(t *testing.T) {
	paths, _ := installReleasePaths(t)
	physical, err := statefile.LoadPhysical(t.Context(), paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	before := physical.Snapshot()
	recipe := desiredtest.Instructions(t, instructions.Spec{
		Name: "project", Source: sourcetest.Local(t, "instructions.md", source.LocalSourceModeVendor),
		Scope: target.ScopeProject, Targets: []target.Target{target.TargetPi},
	})
	pi, err := desired.NewManagementUnit(recipe.ID(), recipe.Scope(), target.TargetPi, keypath.KeyPath{})
	if err != nil {
		t.Fatal(err)
	}
	excluded, err := desired.NewUnmanagedSet([]desired.ManagementUnit{pi})
	if err != nil {
		t.Fatal(err)
	}
	env := desiredtest.Environment(t, desired.Spec{
		Targets: []target.Target{target.TargetCodex, target.TargetPi}, Defaults: desiredtest.Defaults(t, target.ScopeProject, skill.InstallModeCopy),
		Instructions: []instructions.Instructions{recipe}, Unmanaged: excluded,
	})
	request, err := ParseNamedSelection([]string{"instruction/project"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, filter := range [][]string{nil, {"pi"}, {"codex"}} {
		targets, err := targetselection.ForAvailableTargets(env.Targets(), filter)
		if err != nil {
			t.Fatal(err)
		}
		selected, err := request.resolve(lock.LockedSection{}, targets, before, env)
		if err != nil || len(selected.Subjects()) != 1 {
			t.Fatalf("selection %v skipped the shared placement: %v, %v", filter, selected, err)
		}
		for _, state := range before.ManagedPaths() {
			if selected.Includes(state.Subject()) != (state.Scope() == target.ScopeProject) {
				t.Fatalf("selection %v picked the wrong placement: %v", filter, selected)
			}
		}
	}
}

func TestManagedPathReleaseUnderLeases(t *testing.T) {
	paths, selection := installReleasePaths(t)
	ctx := t.Context()
	installed := filepath.Join(paths.ManifestRoot, "AGENTS.md")
	global := filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md")

	writeApplyFile(t, installed, "edited outside daem\n")
	if err := os.Remove(global); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", global); err != nil {
		t.Fatal(err)
	}
	requirePaths := func(count, claims int) {
		t.Helper()
		state, err := statefile.LoadPhysical(ctx, paths.StatefilePath)
		if err != nil || len(state.Snapshot().ManagedPaths()) != count {
			t.Fatalf("want %d managed paths, got %d: %v", count, len(state.Snapshot().ManagedPaths()), err)
		}
		store, err := ownershipstore.New(paths.OwnershipRegistryPath)
		if err != nil {
			t.Fatal(err)
		}
		registry, err := store.Load(ctx)
		if err != nil || len(registry.Claims()) != claims {
			t.Fatalf("unexpected global claims: %v, %v", registry.Claims(), err)
		}
		assertApplyFileContent(t, installed, "edited outside daem\n")
		if dest, err := os.Readlink(global); err != nil || dest != "missing" {
			t.Fatalf("installed symlink changed: %q, %v", dest, err)
		}
	}

	// Exact recovery must keep a valid noncanonical encoding.
	original, err := os.ReadFile(paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	original = append([]byte(" \n"), original...)
	if err := os.WriteFile(paths.StatefilePath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	requirePaths(2, 1)
	interrupted := errors.New("stop after journal publication")
	if err := runPathRelease(t, paths, selection, failPublishedRelease{cause: interrupted}); !errors.Is(err, interrupted) {
		t.Fatalf("journal publication: %v", err)
	}
	requirePaths(2, 1)
	if _, err := PlanWrite(ctx, CommandInput{ManifestPath: paths.ManifestPath}); !errors.Is(err, journal.ErrInterruptedApply) {
		t.Fatalf("writer did not leave a recoverable interruption: %v", err)
	}
	if err := os.Remove(paths.StatefilePath); err != nil {
		t.Fatal(err)
	}
	recovery, err := workflowrecover.Plan(ctx, workflowrecover.PlanInput{ManifestPath: paths.ManifestPath})
	if err != nil {
		t.Fatal(err)
	}
	defer recovery.Close()
	if _, err := workflowrecover.Execute(ctx, recovery, workflowrecover.ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}
	assertApplyFileContent(t, paths.StatefilePath, string(original))
	requirePaths(2, 1)

	if err := runPathRelease(t, paths, selection, nil); err != nil {
		t.Fatal(err)
	}
	requirePaths(0, 0)
	if err := recoverygate.RequireClear(ctx, paths); err != nil {
		t.Fatal(err)
	}
}

func installReleasePaths(t *testing.T) (daempaths.Paths, desired.UnmanagedSet) {
	t.Helper()
	ctx := t.Context()
	paths := documentProtectionCommandFixture(t, false)
	source := filepath.Join(paths.ManifestRoot, "instructions.md")
	writeApplyFile(t, paths.ManifestPath, fmt.Sprintf("version=1\ntargets=['codex']\n[instructions.project]\nsource='./instructions.md'\n[instructions.global]\nsource=%q\n", source))
	if _, err := workflowlock.RunLock(ctx, workflowlock.LockInput{ManifestPath: paths.ManifestPath}); err != nil {
		t.Fatal(err)
	}
	selection := installDeclaredInstructions(t, paths)
	writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n")
	if _, err := workflowlock.RunLock(ctx, workflowlock.LockInput{ManifestPath: paths.ManifestPath}); err != nil {
		t.Fatal(err)
	}
	return paths, selection
}

func installDeclaredInstructions(t *testing.T, paths daempaths.Paths) desired.UnmanagedSet {
	t.Helper()
	ctx := t.Context()
	prepared, err := PlanWrite(ctx, CommandInput{ManifestPath: paths.ManifestPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteWithOptions(ctx, prepared, ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}

	state, err := statefile.LoadPhysical(ctx, paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	var units []desired.ManagementUnit
	for _, path := range state.Snapshot().ManagedPaths() {
		id, _ := topologyprojection.EntityID(path.Subject())
		unit, err := desired.NewManagementUnit(id, path.Scope(), target.TargetCodex, keypath.KeyPath{})
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, unit)
	}
	selection, err := desired.NewUnmanagedSet(units)
	if err != nil {
		t.Fatal(err)
	}
	return selection
}

// Until the manifest reader opens, supply the normalized exclusions on
// each load. All qualification, leases and execution use the normal path.
func pathReleaseInput(t *testing.T, paths daempaths.Paths, selection desired.UnmanagedSet) CommandInput {
	t.Helper()
	input := CommandInput{ManifestPath: paths.ManifestPath}
	input.loadSelected = func(ctx context.Context, paths daempaths.Paths) (desired.Environment, daempaths.Paths, error) {
		env, paths, err := declarationmanifest.LoadSelected(ctx, paths)
		if err != nil {
			return env, paths, err
		}
		env, err = desired.New(desired.Spec{
			Targets: env.Targets(), Defaults: desiredtest.Defaults(t, target.ScopeProject, skill.InstallModeCopy), Unmanaged: selection,
			Instructions: env.Instructions(), Skills: env.Skills(), SkillSets: env.SkillSets(),
			Hooks: env.Hooks(), HookAssets: env.HookAssets(),
			AgentConfigs: env.AgentConfigs(), MCPServers: env.MCPServers(), Extensions: env.Extensions(),
		})
		return env, paths, err
	}
	return input
}

func runPathRelease(t *testing.T, paths daempaths.Paths, selection desired.UnmanagedSet, filesystem mutationfs.Store) error {
	t.Helper()
	prepared, err := PlanWrite(t.Context(), pathReleaseInput(t, paths, selection))
	if err != nil {
		return err
	}
	result, err := ExecuteWithOptions(t.Context(), prepared, ExecuteOptions{NativeFilesystem: filesystem})
	if err == nil && (len(result.PathReleases) != len(selection.Units()) || !result.PathReleaseProgress.Retired()) {
		t.Fatalf("unexpected release result: %+v, %+v", result.PathReleases, result.PathReleaseProgress)
	}
	return err
}

func releaseProjectInput(t *testing.T, paths daempaths.Paths, selection desired.UnmanagedSet) CommandInput {
	t.Helper()
	for _, unit := range selection.Units() {
		if unit.Scope() != target.ScopeProject {
			continue
		}
		project, err := desired.NewUnmanagedSet([]desired.ManagementUnit{unit})
		if err != nil {
			t.Fatal(err)
		}
		return pathReleaseInput(t, paths, project)
	}
	t.Fatal("missing project installation")
	return CommandInput{}
}

func TestManagedPathReleaseWithOrdinaryRemoval(t *testing.T) {
	paths, selection := installReleasePaths(t)
	ctx := t.Context()
	input := releaseProjectInput(t, paths, selection)
	project := filepath.Join(paths.ManifestRoot, "AGENTS.md")
	global := filepath.Join(os.Getenv("CODEX_HOME"), "AGENTS.md")
	before, err := os.ReadFile(paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, global, "edited outside daem\n")
	if plan, err := PlanWrite(ctx, input); err == nil {
		plan.Close()
		t.Fatal("strict apply accepted a conflicting removal")
	}
	assertApplyFileContent(t, paths.StatefilePath, string(before))
	assertApplyFileContent(t, global, "edited outside daem\n")
	if err := recoverygate.RequireClear(ctx, paths); err != nil {
		t.Fatal(err)
	}

	writeApplyFile(t, global, "ordinary instructions\n")
	plan, err := PlanWrite(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteWithOptions(ctx, plan, ExecuteOptions{})
	if err != nil || !result.RemainderAttempted || result.ActionCount != 2 || len(result.PathReleases) != 1 || !result.PathReleaseProgress.Retired() {
		t.Fatalf("mixed apply: %v, %d actions, %v", err, result.ActionCount, result.PathReleaseProgress)
	}
	assertApplyFileContent(t, project, "ordinary instructions\n")
	if _, err := os.Lstat(global); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ordinary removal: %v", err)
	}
}

type failPublishedRelease struct {
	storagecommit.Adapter
	cause error
}

func (store failPublishedRelease) PrepareRootedTree(ctx context.Context, capability rootedpath.CommitCapability, populate func(mutationfs.RootedTreeWriter) error) (mutationfs.PreparedRootedTree, error) {
	tree, err := store.Adapter.PrepareRootedTree(ctx, capability, populate)
	if err != nil {
		return nil, err
	}
	return interruptedReleaseTree{tree, store.cause}, nil
}

type interruptedReleaseTree struct {
	mutationfs.PreparedRootedTree
	cause error
}

func (tree interruptedReleaseTree) CommitWithOutcome(ctx context.Context) (mutationfs.CommitOutcome, error) {
	outcome, err := tree.PreparedRootedTree.CommitWithOutcome(ctx)
	if err != nil {
		return outcome, err
	}
	return outcome, tree.cause
}
