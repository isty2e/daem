package readiness

import (
	"path/filepath"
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
	"github.com/isty2e/daem/internal/keypath"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/sourcetest"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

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
	spec := pathReleaseSpec(t, shared, target.TargetCodex)
	notes := sourcetest.Local(t, "notes.md", source.LocalSourceModeVendor)
	for _, test := range []struct {
		name     string
		selected []target.Target
		desired  []target.Target
		blocked  bool
	}{
		{name: "skipped removal of Pi", selected: consumers},
		{name: "only inactive recipe retained", selected: consumers, desired: consumers[:1]},
		{name: "Pi still managed", selected: consumers, desired: consumers, blocked: true},
		{name: "new consumer outside selection", selected: consumers, desired: []target.Target{target.TargetOpenCode}, blocked: true},
		{name: "unselected omitted Pi", selected: consumers[:1], blocked: true},
		{name: "unselected unmanaged Codex", selected: consumers[1:], blocked: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			active := spec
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

	env := desiredtest.Environment(t, spec)
	input := releaseInput(t, before, consumers)
	if paths, _, err := buildProjectionDecisions(projectionPlanningInput{
		currentState: before, managedPathStates: before.ManagedPaths(), environment: env, selectedTargets: input.SelectedTargets,
	}); err == nil || len(paths) != 0 {
		t.Fatalf("pending handoff reached ordinary planning: %v, %v", paths, err)
	}
	if _, err := planOutputInventory(outputInventoryPlanInput{
		currentState: before, managedInputs: managedPathPlanningInputs{states: before.ManagedPaths()}, environment: env, selectedTargets: input.SelectedTargets,
	}); err == nil {
		t.Fatal("inventory treated a pending handoff as ordinary retirement")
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
	input := releaseInput(t, before, consumers)
	spec := pathReleaseSpec(t, state, target.TargetCodex)
	for _, test := range []struct {
		name, install string
		blocked       bool
	}{
		{"oracle", "new", false},
		{"replacement", "old", true},
	} {
		spec.Skills = []skill.Skill{desiredtest.Skill(t, skill.Spec{
			Name: test.name, InstallName: test.install, Targets: consumers[:1], Scope: target.ScopeProject,
			Source: sourcetest.Local(t, "skills/oracle", source.LocalSourceModeVendor), InstallMode: skill.InstallModeCopy,
		})}
		plan, err := planPathReleaseForTest(t, desiredtest.Environment(t, spec), input)
		if (err != nil) != test.blocked || !test.blocked && len(plan.Retiring) != 1 {
			t.Fatalf("%s at %s: %#v, %v", test.name, test.install, plan, err)
		}
	}

	pending := pathReleaseSpec(t, state, target.TargetCodex)
	pending.SkillSets = []skill.SkillSet{desiredtest.SkillSet(t, skill.SkillSetSpec{
		Source:  sourcetest.Local(t, "skills", source.LocalSourceModeVendor),
		Include: []skill.Selector{desiredtest.Selector(t, "glob:*")}, Targets: consumers,
		Scope: target.ScopeProject, InstallMode: skill.InstallModeCopy,
	})}
	if plan, err := planPathReleaseForTest(t, desiredtest.Environment(t, pending), input); err == nil || len(plan.Retiring) != 0 {
		t.Fatalf("missing expansion cannot rule out a surviving user: %#v, %v", plan, err)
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
	input.Owner = owner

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
	}{
		{owner, nil},
		{other, []observe.OwnershipObservation{observation}},
		{owner, []observe.OwnershipObservation{observation.WithPlacementFailure("unconfirmed root")}},
	} {
		unqualified := input
		unqualified.Owner, unqualified.Ownership = test.owner, test.observations
		plan, err := planPathReleaseForTest(t, env, unqualified)
		if err == nil || len(plan.Retiring) != 0 || plan.Outputs != nil {
			t.Fatalf("unqualified release: %#v, %v", plan, err)
		}
	}

	input.Ownership = []observe.OwnershipObservation{observation}
	plan, err := planPathReleaseForTest(t, env, input)
	if err != nil || plan.Outputs == nil || len(plan.After.ManagedPaths()) != 0 {
		t.Fatalf("qualified release: %#v, %v", plan, err)
	}
	if claims := plan.Outputs.UnboundClaims(); len(claims) != 1 || !claims[0].Equal(claim) {
		t.Fatalf("release claims = %v, want only the recorded active claim", claims)
	}
}

func pathReleaseSpec(t *testing.T, state durable.ManagedPathState, consumer target.Target) desired.Spec {
	t.Helper()
	id, _ := topologyprojection.EntityID(state.Subject())
	unit, err := desired.NewManagementUnit(id, state.Scope(), consumer, keypath.KeyPath{})
	if err != nil {
		t.Fatal(err)
	}
	set, err := desired.NewUnmanagedSet([]desired.ManagementUnit{unit})
	if err != nil {
		t.Fatal(err)
	}
	return desired.Spec{
		Targets: target.SupportedTargets(), Defaults: desiredtest.Defaults(t, target.ScopeProject, skill.InstallModeCopy), Unmanaged: set,
	}
}

func releaseInput(t *testing.T, before durable.Snapshot, targets []target.Target) reconcileprojection.ManagedPathReleaseInput {
	t.Helper()
	selected, err := reconcile.NewSelectedTargets(targets)
	if err != nil {
		t.Fatal(err)
	}
	return reconcileprojection.ManagedPathReleaseInput{Before: before, SelectedTargets: selected}
}

func planPathReleaseForTest(t *testing.T, env desired.Environment, input reconcileprojection.ManagedPathReleaseInput) (reconcileprojection.ManagedPathRelease, error) {
	t.Helper()
	expected, err := managedPathExpectations(env, lock.LockedSection{})
	if err != nil {
		t.Fatal(err)
	}
	return planPathRelease(env, lock.LockedSection{}, input, expected)
}
