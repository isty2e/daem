package apply

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	lockbuild "github.com/isty2e/daem/internal/realization/lock/build"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func TestSkillReleaseAfterRegrouping(t *testing.T) {
	ctx := t.Context()
	paths := documentProtectionCommandFixture(t, false)
	origin := filepath.Join(paths.ManifestRoot, "skills")
	installed := filepath.Join(os.Getenv("HOME"), ".agents", "skills")
	const alpha = "---\nname: alpha\ndescription: Alpha\n---\n"
	const beta = "---\nname: beta\ndescription: Beta\n---\n"
	writeApplyFile(t, filepath.Join(origin, "alpha", "SKILL.md"), alpha)
	writeApplyFile(t, filepath.Join(origin, "beta", "SKILL.md"), beta)

	const header = "version=1\ntargets=['codex']\n"
	const shared = "scope='global'\nportable=false\nsource={path=%q,mode='vendor'}\n"
	include := header + fmt.Sprintf("[[skill_group]]\ninclude=['glob:*']\n"+shared, origin)
	names := header + fmt.Sprintf("[[skill_group]]\nnames=['beta','alpha']\n"+shared, origin)
	direct := header + fmt.Sprintf("[[skill]]\nname='alpha'\n"+shared, filepath.Join(origin, "alpha")) +
		fmt.Sprintf("[[skill]]\nname='beta'\n"+shared, filepath.Join(origin, "beta"))

	input := CommandInput{ManifestPath: paths.ManifestPath}
	writeApplyFile(t, paths.ManifestPath, include)
	relockPaths(t, paths)
	applyPaths(t, input)

	before := loadApplyStatefile(t, paths.StatefilePath)
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	claims := func() ownership.Registry {
		t.Helper()
		registry, err := store.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return registry
	}
	original := claims()
	if len(before.ManagedPaths()) != 2 || len(original.Claims()) != 2 {
		t.Fatal("both installations must be managed and claimed")
	}

	extra := filepath.Join(installed, "alpha", "local")
	writeApplyFile(t, extra, "mine\n")
	if result := applyPaths(t, input); result.ActionCount != 0 {
		t.Fatal("an extra file changed the managed skill")
	}

	release := excludeCodexPath(t, entity.KindSkill, "alpha", target.ScopeGlobal)
	checkRelease := func() {
		t.Helper()
		contractPaths(t, paths, release)
		preview, err := PlanDryRun(ctx, pathReleaseInput(t, paths, release))
		if err != nil {
			t.Fatal(err)
		}
		kept := preview.Reconciliation.ManagedPaths()
		if len(preview.PathReleases) != 1 || len(kept) != 1 || !kept[0].IsNoOp() {
			t.Fatalf("want one release and one unchanged skill, got %d releases and %v", len(preview.PathReleases), kept)
		}
		id, _ := topologyprojection.EntityID(preview.PathReleases[0].Subject())
		sibling, _ := topologyprojection.EntityID(kept[0].Subject())
		if id.Name() != "alpha" || sibling.Name() != "beta" {
			t.Fatalf("releasing %v, keeping %v", id, sibling)
		}
	}

	writeApplyFile(t, paths.ManifestPath, names)
	checkRelease()

	// A names lock has no selector expansion. After relocking, the
	// inactive match proves membership but cannot authorize installation.
	writeApplyFile(t, paths.ManifestPath, include)
	requirePathLockRefusal(t, pathReleaseInput(t, paths, release))
	checkRelease()
	requirePathLockRefusal(t, input)

	writeApplyFile(t, paths.ManifestPath, direct)
	checkRelease()

	if !before.Equal(loadApplyStatefile(t, paths.StatefilePath)) || !original.Equal(claims()) {
		t.Fatal("regrouping or preview changed ownership before apply")
	}
	if err := runPathRelease(t, paths, release, nil); err != nil {
		t.Fatal(err)
	}

	after := loadApplyStatefile(t, paths.StatefilePath)
	managed := after.ManagedPaths()
	remaining := claims()
	retained := remaining.Claims()
	if len(managed) != 1 || len(retained) != 1 || filepath.Base(retained[0].Address().Path()) != "beta" {
		t.Fatal("expected only beta to remain managed and claimed")
	}
	if prior, ok := original.Exact(retained[0].Address()); !ok || !prior.Equal(retained[0]) {
		t.Fatal("release changed the sibling claim")
	}
	id, _ := topologyprojection.EntityID(managed[0].Subject())
	if id.Name() != "beta" || !slices.ContainsFunc(before.ManagedPaths(), managed[0].Equal) {
		t.Fatal("release changed the sibling baseline")
	}

	assertApplyFileContent(t, filepath.Join(installed, "alpha", "SKILL.md"), alpha)
	assertApplyFileContent(t, filepath.Join(installed, "beta", "SKILL.md"), beta)
	assertApplyFileContent(t, extra, "mine\n")

	relockPaths(t, paths)
	input.ManageUnmanagedMatches = true
	requireUnownedConflict(t, input, "alpha")
	if !after.Equal(loadApplyStatefile(t, paths.StatefilePath)) || !claims().Equal(remaining) {
		t.Fatal("adopted a tree with an extra file")
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	applyPaths(t, input)
	if !before.Equal(loadApplyStatefile(t, paths.StatefilePath)) || !original.Equal(claims()) {
		t.Fatal("exact re-adoption did not restore both installations")
	}
}

func TestSkillRemovalRecheckedAfterRelease(t *testing.T) {
	ctx := t.Context()
	paths := documentProtectionCommandFixture(t, false)
	root := filepath.Join(paths.ManifestRoot, "skills")
	installed := filepath.Join(paths.ManifestRoot, ".agents", "skills")
	const alpha = "---\nname: alpha\ndescription: Alpha\n---\n"
	const beta = "---\nname: beta\ndescription: Beta\n---\n"
	writeApplyFile(t, filepath.Join(root, "alpha", "SKILL.md"), alpha)
	writeApplyFile(t, filepath.Join(root, "beta", "SKILL.md"), beta)
	writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n[[skill_group]]\nsource={path='skills',mode='vendor'}\ninclude=['glob:*']\n")
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})

	// The group has no active members after locking beta's departure
	// and excluding alpha. Only deletion needs a listing.
	remove := func(name string) {
		t.Helper()
		if err := os.RemoveAll(name); err != nil {
			t.Fatal(err)
		}
	}
	remove(filepath.Join(root, "beta"))
	release := excludeCodexPath(t, entity.KindSkill, "alpha", target.ScopeProject)
	contractPaths(t, paths, release)
	input := pathReleaseInput(t, paths, release)
	input.ConflictPolicy = IgnoreConflicts
	plan, err := PlanWrite(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	store := releaseInterruption{recoveryDir: paths.RecoveryDir, afterSettlement: func() error {
		writeApplyFile(t, filepath.Join(root, "beta", "SKILL.md"), beta)
		return nil
	}}
	result, err := ExecuteWithOptions(ctx, plan, ExecuteOptions{NativeFilesystem: &store})
	if err == nil || !result.PathReleaseProgress.Retired() || result.RemainderAttempted || len(result.PathReleases) != 1 {
		t.Fatalf("expected only alpha's release to settle: %+v, %v", result.PathReleaseProgress, err)
	}
	assertApplyFileContent(t, filepath.Join(installed, "alpha", "SKILL.md"), alpha)
	assertApplyFileContent(t, filepath.Join(installed, "beta", "SKILL.md"), beta)
	kept := loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()
	if len(kept) != 1 || kept[0].Destination().String() != ".agents/skills/beta" {
		t.Fatal("beta must remain managed")
	}

	remove(root)
	requirePathLockRefusal(t, input)
	assertApplyFileContent(t, filepath.Join(installed, "beta", "SKILL.md"), beta)

	writeApplyFile(t, filepath.Join(root, "independent", "invalid"), "not a skill")
	applyPaths(t, input)
	if _, err := os.Stat(filepath.Join(installed, "beta")); !os.IsNotExist(err) {
		t.Fatalf("confirmed departure did not remove beta: %v", err)
	}
	assertApplyFileContent(t, filepath.Join(installed, "alpha", "SKILL.md"), alpha)
}

func TestInstructionAdoptionReleaseAndReentry(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	const header = "version=1\ntargets=['codex']\n"
	const recipe = header + "[instructions.project]\nsource='./instructions.md'\n"
	installed := filepath.Join(paths.ManifestRoot, "AGENTS.md")
	writeApplyFile(t, installed, "ordinary instructions\n")
	original, err := os.Stat(installed)
	if err != nil {
		t.Fatal(err)
	}

	input := CommandInput{ManifestPath: paths.ManifestPath, ManageUnmanagedMatches: true}
	adopted := applyPaths(t, input).Reconciliation.ManagedPaths()
	if len(adopted) != 1 || adopted[0].Kind() != reconcile.ManagedPathRecord {
		t.Fatal("expected to register the existing instruction in place")
	}
	selection := excludeCodexPath(t, entity.KindInstructions, "project", target.ScopeProject)
	contractPaths(t, paths, selection)
	if err := runPathRelease(t, paths, selection, nil); err != nil {
		t.Fatal(err)
	}

	input.ManageUnmanagedMatches = false
	writeApplyFile(t, paths.ManifestPath, header)
	relockPaths(t, paths)
	if result := applyPaths(t, input); result.ActionCount != 0 {
		t.Fatal("omission after release scheduled more work")
	}
	if kept, err := os.Stat(installed); err != nil || !os.SameFile(original, kept) {
		t.Fatalf("adoption, release or omission replaced the file: %v", err)
	}
	assertApplyFileContent(t, installed, "ordinary instructions\n")

	writeApplyFile(t, paths.ManifestPath, recipe)
	relockPaths(t, paths)
	requireUnownedConflict(t, input, "project")
	writeApplyFile(t, installed, "edited\n")
	input.ManageUnmanagedMatches = true
	requireUnownedConflict(t, input, "project")
	assertApplyFileContent(t, installed, "edited\n")
	if len(loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()) != 0 {
		t.Fatal("refused re-entry left a managed path")
	}

	if err := os.Remove(installed); err != nil {
		t.Fatal(err)
	}
	input.ManageUnmanagedMatches = false
	applyPaths(t, input)
	assertApplyFileContent(t, installed, "ordinary instructions\n")
	if len(loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()) != 1 {
		t.Fatal("missing file was not managed after creation")
	}
}

func excludeCodexPath(t *testing.T, kind entity.Kind, name string, scope target.Scope) desired.UnmanagedSet {
	t.Helper()
	id, err := entity.New(kind, name)
	if err != nil {
		t.Fatal(err)
	}
	unit, err := desired.NewManagementUnit(id, scope, target.TargetCodex, keypath.KeyPath{})
	if err != nil {
		t.Fatal(err)
	}
	selection, err := desired.NewUnmanagedSet([]desired.ManagementUnit{unit})
	if err != nil {
		t.Fatal(err)
	}
	return selection
}

func relockPaths(t *testing.T, paths daempaths.Paths) workflowlock.Result {
	t.Helper()
	result, err := workflowlock.RunLock(t.Context(), workflowlock.LockInput{ManifestPath: paths.ManifestPath})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func contractPaths(t *testing.T, paths daempaths.Paths, selection desired.UnmanagedSet) {
	t.Helper()
	full := relockPaths(t, paths)
	env, _, err := declarationmanifest.LoadSelected(t.Context(), paths)
	if err != nil {
		t.Fatal(err)
	}
	contracted, err := lockbuild.ContractPathLock(env, full.Lockfile, selection)
	if err != nil {
		t.Fatal(err)
	}
	writeApplyLockfile(t, full.LockfilePath, contracted)
}

func applyPaths(t *testing.T, input CommandInput) CommandResult {
	t.Helper()
	plan, err := PlanWrite(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func requirePathLockRefusal(t *testing.T, input CommandInput) {
	t.Helper()
	if plan, err := PlanWrite(t.Context(), input); err == nil {
		plan.Close()
		t.Fatal("accepted missing or inactive expansion as an active lock")
	}
}

func requireUnownedConflict(t *testing.T, input CommandInput, name string) {
	t.Helper()
	refused, err := PlanWrite(t.Context(), input)
	if err == nil {
		refused.Close()
		t.Fatalf("accepted an unowned output for %q", name)
	}
	for _, decision := range refused.Reconciliation.ManagedPaths() {
		id, _ := topologyprojection.EntityID(decision.Subject())
		if id.Name() == name && decision.IsBlocked() && decision.Reason() == reconcile.ReasonUnmanagedOutputExists {
			return
		}
	}
	t.Fatalf("expected an unmanaged output conflict for %q, got %v", name, err)
}
