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
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/desired/skill"
	desiredtest "github.com/isty2e/daem/internal/desired/testfixture"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/keypath"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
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

	// With just one exclusion the omitted sibling would be removed.
	one, err := desired.NewUnmanagedSet(selection.Units()[:1])
	if err != nil {
		t.Fatal(err)
	}
	if err := runPathRelease(t, paths, one, nil); err == nil {
		t.Fatal("accepted a release mixed with an ordinary removal")
	}
	if err := recoverygate.RequireClear(ctx, paths); err != nil {
		t.Fatal(err)
	}
	assertApplyFileContent(t, installed, "ordinary instructions\n")
	assertApplyFileContent(t, global, "ordinary instructions\n")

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
	writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n")
	if _, err := workflowlock.RunLock(ctx, workflowlock.LockInput{ManifestPath: paths.ManifestPath}); err != nil {
		t.Fatal(err)
	}
	return paths, selection
}

// Until manifest admission, supply the normalized exclusion at the boundary
// between loading the contracted lock and planning the selected apply.
func runPathRelease(t *testing.T, paths daempaths.Paths, selection desired.UnmanagedSet, filesystem mutationfs.Store) error {
	t.Helper()
	ctx := t.Context()
	barrier, err := recoverygate.NewEffectAuthority(ctx, paths)
	if err != nil {
		t.Fatal(err)
	}
	revisions, err := captureDeclarationRevisions(ctx, paths.ManifestPath, paths.LockfilePath)
	if err != nil {
		t.Fatal(err)
	}
	root, captureErr := captureProjectRootAuthorityBeforeLoad(paths)
	input := CommandInput{ManifestPath: paths.ManifestPath}
	loaded, result, err := loadCommandInputsAtPaths(ctx, input, paths, &barrier, nil)
	if err != nil {
		t.Fatal(err)
	}
	loaded.RuntimeEnvironment = desiredtest.Environment(t, desired.Spec{
		Targets: loaded.RuntimeEnvironment.Targets(), Defaults: desiredtest.Defaults(t, target.ScopeProject, skill.InstallModeCopy), Unmanaged: selection,
	})
	planned, err := planLoadedReadiness(ctx, commandPlan{context: loaded, result: result, barrier: barrier}, input, reconcile.ContextApply, previewReadiness)
	defer closeCommandPlan(&planned)
	if err != nil {
		return err
	}
	if len(planned.result.PathReleases) != len(selection.Units()) {
		t.Fatalf("unexpected release selection: %v", planned.result.PathReleases)
	}
	if err := retainProjectRootAuthority(&planned, root, captureErr); err != nil {
		t.Fatal(err)
	}
	authority, err := buildApplyAuthorityEvidence(ctx, planned)
	if err != nil {
		t.Fatal(err)
	}
	store, err := mutation.NewStore(paths.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	leases, err := store.Acquire(ctx, authority.domains...)
	if err != nil {
		t.Fatal(err)
	}
	defer leases.Release()
	_, err = newApplyExecutionGuard(revisions, true).executePathRelease(ctx, planned, filesystem, leases, authority.documentWriteRequests)
	return err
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
