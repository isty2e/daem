package readiness

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/desired/skill"
	desiredtest "github.com/isty2e/daem/internal/desired/testfixture"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/lock"
	lockbuild "github.com/isty2e/daem/internal/realization/lock/build"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/lock/snapshottest"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/sourcetest"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/ownershiptest"
)

func testInstallations(env desired.Environment, before durable.Snapshot, input reconcileprojection.ManagedPathInput) ([]reconcile.ManagedPathDecision, error) {
	expected, err := managedPathExpectations(env, input.Locked)
	if err != nil {
		return nil, err
	}
	input.Expectations, input.States = expected, before.ManagedPaths()
	bound, err := input.Bind(setting.ModePlan{})
	if err != nil {
		return nil, err
	}
	return planInstallations(assessmentPlanInput{
		environment: env, currentState: before, locked: lock.File{Locked: input.Locked},
		selectedTargets: input.SelectedTargets, selectedProjections: input.SelectedProjections,
		operationContext: input.Context, expectations: expected, installations: bound,
	}, nil)
}

func TestSharedInstructionRelease(t *testing.T) {
	consumers := []target.Target{target.TargetCodex, target.TargetPi}
	shared := managedPathState(t, entity.KindInstructions, "guide", "instructions.project.agents",
		consumers, target.ScopeProject, mustAvailabilityDestination(t, "AGENTS.md"),
		realization.PathProjectionFile, realization.PathPermissionsExecutableClass)
	other := managedPathState(t, entity.KindInstructions, "guide", "instructions.project.claude",
		[]target.Target{target.TargetClaudeCode}, target.ScopeProject, mustAvailabilityDestination(t, "CLAUDE.md"),
		realization.PathProjectionFile, realization.PathPermissionsExecutableClass)
	kept, err := durable.NewSnapshot(durable.SnapshotInput{NativeDocumentCommit: 17, ManagedPaths: []durable.ManagedPathState{other}})
	if err != nil {
		t.Fatal(err)
	}
	before, err := kept.WithManagedPaths([]durable.ManagedPathState{shared, other})
	if err != nil {
		t.Fatal(err)
	}
	codexExcluded := pathReleaseSpec(t, shared, target.TargetCodex)
	notes := sourcetest.Local(t, "notes.md", source.LocalSourceModeVendor)
	for _, test := range []struct {
		name     string
		spec     desired.Spec
		selected []target.Target
		desired  []target.Target
		blocked  bool
	}{
		{name: "all recorded uses excluded", spec: pathReleaseSpec(t, shared, consumers...), selected: consumers},
		{name: "only excluded recipe retained", spec: codexExcluded, selected: consumers, desired: consumers[:1]},
		{name: "new consumer outside selection", spec: codexExcluded, selected: consumers, desired: []target.Target{target.TargetOpenCode}, blocked: true},
		{name: "unselected omitted Pi", spec: codexExcluded, selected: consumers[:1], desired: consumers[:1], blocked: true},
		{name: "unselected excluded Codex", spec: codexExcluded, selected: consumers[1:], desired: consumers[:1], blocked: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			active := test.spec
			if test.desired != nil {
				active.Instructions = []instructions.Instructions{desiredtest.Instructions(t, instructions.Spec{
					Name: "guide", Source: notes, Scope: target.ScopeProject, Targets: test.desired,
				})}
			}
			env := desiredtest.Environment(t, active)
			input := releaseInput(t, before, test.selected)
			plan, err := planPathReleaseForTest(t, env, input)
			if test.blocked {
				if err == nil || len(plan.Retiring) != 0 {
					t.Fatalf("split a shared output: %#v, %v", plan, err)
				}
				return
			}
			if err != nil || len(plan.Retiring) != 1 || !plan.After.Equal(kept) || plan.Outputs != nil {
				t.Fatalf("release must retain the other placement and commit count: %#v, %v", plan, err)
			}

			input.Before = plan.After
			retry, err := planPathReleaseForTest(t, env, input)
			if err != nil || len(retry.Retiring) != 0 || !retry.After.Equal(kept) {
				t.Fatalf("repeated release changed the result: %#v, %v", retry, err)
			}
		})
	}

	env := desiredtest.Environment(t, pathReleaseSpec(t, shared, consumers...))
	input := releaseInput(t, before, consumers)
	if paths, err := testInstallations(env, before, reconcileprojection.ManagedPathInput{SelectedTargets: input.SelectedTargets}); err == nil || len(paths) != 0 {
		t.Fatalf("pending handoff reached ordinary planning: %v, %v", paths, err)
	}
	seen := recordedEvidence(t, shared, true)
	inventory, err := planOutputInventory(outputInventoryPlanInput{
		currentState: before, managedInputs: managedPathPlanningInputs{states: before.ManagedPaths()}, environment: env, selectedTargets: input.SelectedTargets,
		managedEvidence: seen, settings: ownershiptest.UnclaimedPaths(seen...),
	})
	if err != nil || !inventory.CurrentState.Equal(before) || len(inventory.ManagedPaths) != 1 || !inventory.ManagedPaths[0].IsBlocked() {
		t.Fatalf("inventory must retain the recorded path without planning its removal: %v, %v", inventory.ManagedPaths, err)
	}

	input.SelectedProjections, err = reconcile.NewExcludedProjections([]topology.SubjectID{shared.Subject()})
	if err != nil {
		t.Fatal(err)
	}
	deferred, err := planPathReleaseForTest(t, env, input)
	if err != nil || len(deferred.Retiring) != 0 || !deferred.After.Equal(before) {
		t.Fatalf("deferred placement lost its old management: %#v, %v", deferred, err)
	}
}

func TestSkillReleaseUsesInstalledDestination(t *testing.T) {
	consumers := []target.Target{target.TargetAntigravityCLI, target.TargetCodex}
	state := managedPathState(t, entity.KindSkill, "oracle", "skill.project.agents", consumers,
		target.ScopeProject, mustAvailabilityDestination(t, ".agents/skills/old"),
		realization.PathProjectionDirectory, realization.PathPermissionsNone)
	before, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{state}})
	if err != nil {
		t.Fatal(err)
	}
	sourceDir := sourcetest.Local(t, "skills/oracle", source.LocalSourceModeVendor)

	// OpenCode can also install at this root. Without a recipe, the ID
	// alone cannot tell us whether the old directory is still in use.
	other := pathReleaseSpec(t, state, target.TargetOpenCode)
	assertPathHeld(t, before, other, consumers)
	other.Skills = []skill.Skill{desiredtest.Skill(t, skill.Spec{
		Name: "oracle", InstallName: "old", Targets: []target.Target{target.TargetOpenCode}, Scope: target.ScopeProject,
		Source: sourceDir, InstallMode: skill.InstallModeCopy,
	})}
	assertOrdinaryRemoval(t, before, other, consumers)
	spec := pathReleaseSpec(t, state, target.TargetCodex)
	spec.Skills = []skill.Skill{desiredtest.Skill(t, skill.Spec{
		Name: "oracle", InstallName: "new", Targets: consumers[:1], Scope: target.ScopeProject,
		Source: sourceDir, InstallMode: skill.InstallModeCopy,
	})}
	assertPathHeld(t, before, spec, consumers)

	spec.Skills = []skill.Skill{desiredtest.Skill(t, skill.Spec{
		Name: "replacement", InstallName: "old", Targets: consumers[:1], Scope: target.ScopeProject,
		Source: sourceDir, InstallMode: skill.InstallModeCopy,
	})}
	if plan, err := planPathReleaseForTest(t, desiredtest.Environment(t, spec), releaseInput(t, before, consumers)); err == nil || len(plan.Retiring) != 0 {
		t.Fatalf("different resource at a held address: %#v, %v", plan, err)
	}

	pending := pathReleaseSpec(t, state, target.TargetCodex)
	pending.SkillSets = []skill.SkillSet{desiredtest.SkillSet(t, skill.SkillSetSpec{
		Source:  sourcetest.Local(t, "skills", source.LocalSourceModeVendor),
		Include: []skill.Selector{desiredtest.Selector(t, "glob:*")}, Targets: consumers,
		Scope: target.ScopeProject, InstallMode: skill.InstallModeCopy,
	})}
	if plan, err := planPathReleaseForTest(t, desiredtest.Environment(t, pending), releaseInput(t, before, consumers)); err == nil || len(plan.Retiring) != 0 {
		t.Fatalf("missing expansion cannot rule out a surviving user: %#v, %v", plan, err)
	}
}

func instructionSnapshot(t *testing.T, consumers ...target.Target) durable.Snapshot {
	t.Helper()
	state := managedPathState(t, entity.KindInstructions, "guide", "instructions.project.agents",
		consumers, target.ScopeProject, mustAvailabilityDestination(t, "AGENTS.md"),
		realization.PathProjectionFile, realization.PathPermissionsExecutableClass)
	before, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{state}})
	if err != nil {
		t.Fatal(err)
	}
	return before
}

func recordedEvidence(t *testing.T, state durable.ManagedPathState, exists bool) []observe.ManagedPathEvidence {
	t.Helper()
	var hash artifact.ContentHash
	if exists {
		hash = state.ContentHash()
	}
	current, err := observe.NewManagedPathEvidence(state.Subject(), state.Destination(), exists, hash, 0)
	if err != nil {
		t.Fatal(err)
	}
	return []observe.ManagedPathEvidence{current}
}

func assertPathHeld(t *testing.T, before durable.Snapshot, spec desired.Spec, selected []target.Target) {
	t.Helper()
	env := desiredtest.Environment(t, spec)
	input := releaseInput(t, before, selected)
	plan, err := planPathReleaseForTest(t, env, input)
	if err != nil || len(plan.Retiring) != 0 || !plan.After.Equal(before) || plan.Outputs != nil {
		t.Fatalf("hold must retain management: %#v, %v", plan, err)
	}
	current := recordedEvidence(t, before.ManagedPaths()[0], true)
	paths, err := testInstallations(env, before, reconcileprojection.ManagedPathInput{
		Evidence: current, Settings: ownershiptest.UnclaimedPaths(current...), SelectedTargets: input.SelectedTargets,
	})
	if err != nil || len(paths) == 0 {
		t.Fatalf("expected a blocked path: %v, %v", paths, err)
	}
	for _, path := range paths {
		if !path.IsBlocked() || path.Reason() != reconcile.ReasonDestinationConflict {
			t.Fatalf("expected a hold, got %s: %s (%s)", path.Kind(), path.Reason(), path.Detail())
		}
	}
}

func assertOrdinaryRemoval(t *testing.T, before durable.Snapshot, spec desired.Spec, selected []target.Target) {
	t.Helper()
	current := recordedEvidence(t, before.ManagedPaths()[0], true)
	paths, err := testInstallations(desiredtest.Environment(t, spec), before, reconcileprojection.ManagedPathInput{
		Evidence: current, Settings: ownershiptest.UnclaimedPaths(current...),
		SelectedTargets: releaseInput(t, before, selected).SelectedTargets,
	})
	if err != nil || len(paths) != 1 || paths[0].Kind() != reconcile.ManagedPathRemove {
		t.Fatalf("unrelated exclusion blocked ordinary removal: %v, %v", paths, err)
	}
}

func TestInstructionLastUse(t *testing.T) {
	const codex, pi = target.TargetCodex, target.TargetPi
	both := []target.Target{codex, pi}
	shared := instructionSnapshot(t, both...)
	codexOnly := instructionSnapshot(t, codex)
	spec := pathReleaseSpec(t, shared.ManagedPaths()[0], pi)
	for _, selected := range [][]target.Target{both, {pi}, {codex}} {
		assertPathHeld(t, shared, spec, selected)
	}
	assertPathHeld(t, codexOnly, spec, both)

	env := desiredtest.Environment(t, spec)
	for _, present := range []bool{true, false} {
		current := recordedEvidence(t, codexOnly.ManagedPaths()[0], present)
		inventory, err := planOutputInventory(outputInventoryPlanInput{
			currentState: codexOnly, managedInputs: managedPathPlanningInputs{states: codexOnly.ManagedPaths()},
			environment: env, selectedTargets: releaseInput(t, codexOnly, both).SelectedTargets,
			managedEvidence: current, settings: ownershiptest.UnclaimedPaths(current...),
		})
		want := reconcile.ManagedPathRetireAbsent
		if present {
			want = reconcile.ManagedPathBlocked
		}
		if err != nil || len(inventory.ManagedPaths) != 1 || inventory.ManagedPaths[0].Kind() != want {
			t.Fatalf("inventory with presence %t: %v, %v", present, inventory.ManagedPaths, err)
		}
	}

	recipe := instructions.Spec{
		Name: "guide", Source: sourcetest.Local(t, "notes.md", source.LocalSourceModeVendor),
		Scope: target.ScopeProject, Targets: []target.Target{pi},
	}
	spec.Instructions = []instructions.Instructions{desiredtest.Instructions(t, recipe)}
	env = desiredtest.Environment(t, spec)
	for _, selected := range [][]target.Target{both, {pi}, {codex}} {
		plan, err := planPathReleaseForTest(t, env, releaseInput(t, codexOnly, selected))
		if len(selected) == 2 {
			if err != nil || len(plan.Retiring) != 1 || len(plan.After.ManagedPaths()) != 0 {
				t.Fatalf("exact recipe with no prior Pi record: %#v, %v", plan, err)
			}
		} else if err == nil || len(plan.Retiring) != 0 {
			t.Fatalf("release needs the recorded departure and covering exclusion: %#v, %v", plan, err)
		}
	}
}

func TestInstructionLastUseAfterChangeOfAddress(t *testing.T) {
	const codex, pi, agy = target.TargetCodex, target.TargetPi, target.TargetAntigravityCLI
	gemini, err := instructions.NewRendering("GEMINI.md", instructions.RenderModeCopy)
	if err != nil {
		t.Fatal(err)
	}
	recipe := instructions.Spec{
		Name: "guide", Source: sourcetest.Local(t, "notes.md", source.LocalSourceModeVendor),
		Scope: target.ScopeProject, Targets: []target.Target{agy},
		Renderings: map[target.Target]instructions.Rendering{agy: gemini},
	}
	mixed := instructionSnapshot(t, agy, codex)
	spec := pathReleaseSpec(t, mixed.ManagedPaths()[0], agy)
	spec.Instructions = []instructions.Instructions{desiredtest.Instructions(t, recipe)}
	assertPathHeld(t, mixed, spec, []target.Target{agy, codex})

	sole := instructionSnapshot(t, agy)
	plan, err := planPathReleaseForTest(t, desiredtest.Environment(t, spec), releaseInput(t, sole, []target.Target{agy}))
	if err != nil || len(plan.Retiring) != 1 || len(plan.After.ManagedPaths()) != 0 {
		t.Fatalf("sole excluded use should release the old address: %#v, %v", plan, err)
	}

	// The new recipe does not cover an old file where this target never joined.
	assertOrdinaryRemoval(t, instructionSnapshot(t, codex), spec, []target.Target{codex, agy})

	spec.Unmanaged = pathReleaseSpec(t, sole.ManagedPaths()[0], pi).Unmanaged
	assertPathHeld(t, sole, spec, []target.Target{agy, pi})
	partial := releaseInput(t, sole, []target.Target{agy})
	arrival := projectionSubject(t, entity.KindInstructions, "guide", "instructions.project.gemini")
	for _, subject := range []topology.SubjectID{arrival, sole.ManagedPaths()[0].Subject()} {
		partial.SelectedProjections, err = reconcile.NewSelectedProjections([]topology.SubjectID{subject})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := planPathReleaseForTest(t, desiredtest.Environment(t, spec), partial); err == nil {
			t.Fatalf("accepted a move with only %q selected", subject)
		}
	}
}

func instructionPlan(t *testing.T, spec desired.Spec, hash artifact.ContentHash) (desired.Environment, reconcileprojection.ManagedPathInput) {
	t.Helper()
	env := desiredtest.Environment(t, spec)
	spec.Unmanaged = desired.UnmanagedSet{}
	original := desiredtest.Environment(t, spec)
	expected, err := lockrefine.ExpectedManagedPaths(original, lock.LockedSection{})
	if err != nil {
		t.Fatal(err)
	}
	fileUse, err := lock.NewExactFileUse(target.ScopeProject, false)
	if err != nil {
		t.Fatal(err)
	}
	supply := snapshottest.ExactSupplyContract(t, snapshottest.ExactSupplyInput{
		Kind: entity.KindInstructions, Name: "guide", SourceID: "local:notes.md?mode=vendor", ArtifactKind: artifact.ArtifactKindFile,
		ContentHash: hash, ExactFileUse: &fileUse,
	})
	prior := snapshottest.File(t, append(expected, supply)...)
	contracted, err := lockbuild.ContractPathLock(original, prior, env.Unmanaged())
	if err != nil {
		t.Fatal(err)
	}
	observed, err := observe.NewExactSupplyObservation(supply.SubjectID(), false)
	if err != nil {
		t.Fatal(err)
	}
	return env, reconcileprojection.ManagedPathInput{Locked: contracted.Locked, SupplyObservations: []observe.ExactSupplyObservation{observed}}
}

func TestSharedInstructionOrdinaryAdoption(t *testing.T) {
	const codex, pi, agy = target.TargetCodex, target.TargetPi, target.TargetAntigravityCLI
	placement := instructionSnapshot(t, codex).ManagedPaths()[0]
	selected, err := reconcile.NewSelectedProjections([]topology.SubjectID{placement.Subject()})
	if err != nil {
		t.Fatal(err)
	}
	gemini, err := instructions.NewRendering("GEMINI.md", instructions.RenderModeCopy)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name       string
		excluded   target.Target
		targets    []target.Target
		renderings map[target.Target]instructions.Rendering
		present    bool
		want       reconcile.ManagedPathDecisionKind
	}{
		{name: "shared match", excluded: pi, targets: []target.Target{codex, pi}, present: true, want: reconcile.ManagedPathBlocked},
		{name: "shared vacancy", excluded: pi, targets: []target.Target{codex, pi}, want: reconcile.ManagedPathCreate},
		{name: "possible shared match", excluded: agy, targets: []target.Target{codex}, present: true, want: reconcile.ManagedPathBlocked},
		{
			name: "excluded elsewhere", excluded: agy, targets: []target.Target{codex, agy},
			renderings: map[target.Target]instructions.Rendering{agy: gemini}, present: true, want: reconcile.ManagedPathRecord,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			spec := pathReleaseSpec(t, placement, test.excluded)
			spec.Instructions = []instructions.Instructions{desiredtest.Instructions(t, instructions.Spec{
				Name: "guide", Source: sourcetest.Local(t, "notes.md", source.LocalSourceModeVendor),
				Scope: target.ScopeProject, Targets: test.targets, Renderings: test.renderings,
			})}
			env, input := instructionPlan(t, spec, placement.ContentHash())
			input.SelectedProjections = selected
			input.SelectedTargets = releaseInput(t, durable.Snapshot{}, []target.Target{codex}).SelectedTargets
			input.Evidence = recordedEvidence(t, placement, test.present)
			input.Settings = ownershiptest.UnclaimedPaths(input.Evidence...)
			input.ManageUnmanagedMatches = true

			paths, err := testInstallations(env, durable.Snapshot{}, input)
			if err != nil || len(paths) != 1 {
				t.Fatalf("want one path, got %d, %v", len(paths), err)
			}
			path := paths[0]
			if path.Kind() != test.want || !slices.Equal(path.ConsumerTargets(), []target.Target{codex}) {
				t.Fatalf("want %s for Codex alone, got %s for %v (%s)", test.want, path.Kind(), path.ConsumerTargets(), path.Reason())
			}
			if path.RequiresExplicitAdoption() != path.IsBlocked() {
				t.Fatalf("wrong adoption requirement for %s: %+v", path.Kind(), path.Uses())
			}
			if path.IsBlocked() && path.Reason() != reconcile.ReasonUnmanagedOutputExists {
				t.Fatalf("want unmanaged conflict, got %s", path.Reason())
			}
		})
	}
}

func TestSharedInstructionStaysManaged(t *testing.T) {
	consumers := []target.Target{target.TargetCodex, target.TargetPi}
	before := instructionSnapshot(t, consumers...)
	state := before.ManagedPaths()[0]
	spec := pathReleaseSpec(t, state, target.TargetPi)
	spec.Instructions = []instructions.Instructions{desiredtest.Instructions(t, instructions.Spec{
		Name: "guide", Source: sourcetest.Local(t, "notes.md", source.LocalSourceModeVendor),
		Scope: target.ScopeProject, Targets: consumers,
	})}
	env, base := instructionPlan(t, spec, artifact.HashFileContent([]byte("new")))
	step := func(current durable.Snapshot, selected []target.Target, want reconcile.ManagedPathDecisionKind, recorded []target.Target) durable.Snapshot {
		t.Helper()
		input := base
		input.Evidence = recordedEvidence(t, current.ManagedPaths()[0], true)
		input.Settings = ownershiptest.UnclaimedPaths(input.Evidence...)
		input.SelectedTargets = releaseInput(t, current, selected).SelectedTargets
		paths, err := testInstallations(env, current, input)
		if err != nil || len(paths) != 1 || paths[0].Kind() != want || !slices.Equal(paths[0].ConsumerTargets(), recorded) {
			t.Fatalf("selection %v: want %s for %v, got %v, %v", selected, want, recorded, paths, err)
		}
		effects, err := effectpreparation.ManagedPathEffects(paths)
		if err != nil {
			t.Fatal(err)
		}
		next, err := effectpreparation.AfterManagedPaths(current, effects)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}

	codex, pi := consumers[:1], consumers[1:]
	together := step(before, consumers, reconcile.ManagedPathReplace, codex)
	updated := step(before, codex, reconcile.ManagedPathReplace, consumers)
	departed := step(before, pi, reconcile.ManagedPathRecord, codex)
	if !step(updated, pi, reconcile.ManagedPathRecord, codex).Equal(together) ||
		!step(departed, codex, reconcile.ManagedPathReplace, codex).Equal(together) ||
		!step(together, consumers, reconcile.ManagedPathNoOp, codex).Equal(together) {
		t.Fatal("the order of an in-place update and Pi's departure changed the final management record")
	}
}

func TestGlobalPathReleaseRequiresExactOwnManagement(t *testing.T) {
	root := t.TempDir()
	authority := func(name string) stateauthority.Authority {
		owner, err := stateauthority.New(pathtest.Exact(filepath.Join(root, name)), filepath.Join(root, "daem.toml"))
		if err != nil {
			t.Fatal(err)
		}
		return owner
	}
	owner, other := authority("state.json"), authority("other.json")
	consumers := []target.Target{target.TargetCodex}
	state := managedPathState(t, entity.KindSkill, "oracle", "skill.global.agents", consumers,
		target.ScopeGlobal, mustAvailabilityDestination(t, "~/.agents/skills/oracle"),
		realization.PathProjectionDirectory, realization.PathPermissionsNone)
	before, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{state}})
	if err != nil {
		t.Fatal(err)
	}
	env := desiredtest.Environment(t, pathReleaseSpec(t, state, target.TargetCodex))
	input := releaseInput(t, before, consumers)

	address, err := ownership.NewManagedAddress(pathtest.Exact(filepath.Join(root, "skills", "oracle")), output.WholePathFootprint())
	if err != nil {
		t.Fatal(err)
	}
	claim, err := ownership.NewActiveClaim(address, owner)
	if err != nil {
		t.Fatal(err)
	}
	value, err := ownership.PresentClaim(claim)
	if err != nil {
		t.Fatal(err)
	}
	observation, err := observe.NewExactOwnershipObservation(state.Destination(), output.WholePathFootprint(), address, value)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		owner        stateauthority.Authority
		observations []observe.OwnershipObservation
		homeFailure  string
	}{
		{owner, nil, ""},
		{other, []observe.OwnershipObservation{observation}, ""},
		{owner, []observe.OwnershipObservation{observation}, "unconfirmed root"},
	} {
		unqualified := input
		settings := ownershiptest.Paths(test.owner, test.observations)
		if test.homeFailure != "" {
			settings.Physical.Facts.BlockPlacement(state.Destination(), test.homeFailure)
		}
		unqualified.Control = settings.Physical
		plan, err := planPathReleaseForTest(t, env, unqualified)
		if err == nil || len(plan.Retiring) != 0 || plan.Outputs != nil {
			t.Fatalf("unqualified release: %#v, %v", plan, err)
		}

		paths, err := testInstallations(env, before, reconcileprojection.ManagedPathInput{
			Context: reconcile.ContextInspect, SelectedTargets: input.SelectedTargets, Settings: settings,
		})
		if err != nil || len(paths) != 1 || !paths[0].Reason().IsOwnershipBlock() {
			t.Fatalf("inspection should show the held path: %+v, %v", paths, err)
		}
	}

	input.Control = ownershiptest.Paths(owner, []observe.OwnershipObservation{observation}).Physical
	plan, err := planPathReleaseForTest(t, env, input)
	if err != nil || plan.Outputs == nil || len(plan.After.ManagedPaths()) != 0 {
		t.Fatalf("qualified release: %#v, %v", plan, err)
	}
	if claims := plan.Outputs.UnboundClaims(); len(claims) != 1 || !claims[0].Equal(claim) {
		t.Fatalf("release claims = %v, want only the recorded active claim", claims)
	}
}

func pathReleaseSpec(t *testing.T, state durable.ManagedPathState, consumers ...target.Target) desired.Spec {
	t.Helper()
	id, _ := topologyprojection.EntityID(state.Subject())
	var units []desired.ManagementUnit
	for _, consumer := range consumers {
		unit, err := desired.NewManagementUnit(id, state.Scope(), consumer, keypath.KeyPath{})
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, unit)
	}
	set, err := desired.NewUnmanagedSet(units)
	if err != nil {
		t.Fatal(err)
	}
	return desired.Spec{
		Targets: target.SupportedTargets(), Defaults: desiredtest.Defaults(t, target.ScopeProject, skill.InstallModeCopy), Unmanaged: set,
	}
}

type releaseFixture struct {
	reconcileprojection.ManagedPathReleaseInput
	Before durable.Snapshot
}

func releaseInput(t *testing.T, before durable.Snapshot, targets []target.Target) releaseFixture {
	t.Helper()
	selected, err := reconcile.NewSelectedTargets(targets)
	if err != nil {
		t.Fatal(err)
	}
	return releaseFixture{Before: before, ManagedPathReleaseInput: reconcileprojection.ManagedPathReleaseInput{SelectedTargets: selected}}
}

func planPathReleaseForTest(t *testing.T, env desired.Environment, input releaseFixture) (PathRelease, error) {
	t.Helper()
	expected, err := managedPathExpectations(env, lock.LockedSection{})
	if err != nil {
		t.Fatal(err)
	}
	input.Paths = input.Before.ManagedPaths()
	plan, err := planPathRelease(env, lock.LockedSection{}, input.ManagedPathReleaseInput, expected)
	if err != nil {
		return PathRelease{}, err
	}
	release := PathRelease{ManagedPathRelease: plan}
	if err := release.project(input.Before, nil); err != nil {
		return PathRelease{}, err
	}
	return release, nil
}
