package hostmutation

import (
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/outputtest"
)

func TestManagedPathSchedulePreservesPhaseAndJournalOrdinals(t *testing.T) {
	previous := managedPublicationState(t, "old", []byte("old"))
	recorded := managedPublicationState(t, "recorded", []byte("recorded"))
	removed := managedPublicationState(t, "removed", []byte("removed"))
	replaced := managedPublicationState(t, "replaced", []byte("before"))
	effects := []effectpreparation.ManagedPathEffect{
		managedPublicationEffect(t, reconcile.ManagedPathReplace, "new", &previous, []byte("new")),
		managedPublicationEffect(t, reconcile.ManagedPathRecord, "recorded", &recorded, []byte("recorded")),
		managedPublicationEffect(t, reconcile.ManagedPathRemove, "removed", &removed, nil),
		managedPublicationEffect(t, reconcile.ManagedPathCreate, "created", nil, []byte("created")),
		managedPublicationEffect(t, reconcile.ManagedPathReplace, "replaced", &replaced, []byte("after")),
	}
	schedule, err := PlanManagedPaths(effects)
	if err != nil {
		t.Fatal(err)
	}
	mutations := schedule.JournalMutations()
	if len(mutations) != 6 {
		t.Fatalf("got %d journal entries, want 6", len(mutations))
	}
	effects[0] = effects[3]
	for _, test := range []struct {
		phase              ManagedPathPhase
		effects, mutations []int
		destinations       []string
	}{
		{ManagedPathPublishPhase, []int{0, 1, 3, 4}, []int{0, 2, 4, 5}, []string{"new", "recorded", "created", "replaced"}},
		{ManagedPathRetirePhase, []int{0, 2}, []int{1, 3}, []string{"old", "removed"}},
	} {
		operations := slices.Collect(schedule.Operations(test.phase))
		if len(operations) != len(test.effects) {
			t.Fatalf("phase %d has %d steps, want %d", test.phase, len(operations), len(test.effects))
		}
		for i, step := range operations {
			want := outputtest.Parse(t, test.destinations[i])
			if step.effectIndex != test.effects[i] || step.mutationIndex != test.mutations[i] ||
				step.Destination() != want || mutations[step.mutationIndex].Destination() != want ||
				step.mutatesHost() != (want.String() != "recorded") || step.relocation != (step.effectIndex == 0) {
				t.Fatalf("phase %d step %d does not match journal entry %d at %q", test.phase, i, test.mutations[i], want)
			}
		}
	}
}

func managedPublicationSubject(t *testing.T, name string) topology.SubjectID {
	t.Helper()
	owner, err := entity.New(entity.KindInstructions, name)
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.Subject(owner, "instructions.project.agents")
	if err != nil {
		t.Fatal(err)
	}
	return subject
}

func managedPublicationState(t *testing.T, destination string, content []byte) durable.ManagedPathState {
	t.Helper()
	state, err := durable.NewManagedPathState(
		managedPublicationSubject(t, destination), []target.Target{target.TargetCodex}, target.ScopeProject,
		outputtest.Parse(t, destination), artifact.HashFileContentWithExecutable(content, false),
		realization.PathProjectionFile, realization.PathPermissionsExact, 0o600,
	)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func managedPublicationEffect(t *testing.T, kind reconcile.ManagedPathDecisionKind, destination string, previous *durable.ManagedPathState, content []byte) effectpreparation.ManagedPathEffect {
	t.Helper()
	subject := managedPublicationSubject(t, destination)
	input := reconcile.ManagedPathDecisionInput{
		Kind: kind, Subject: subject, ConsumerTargets: []target.Target{target.TargetCodex}, Scope: target.ScopeProject,
		Destination: outputtest.Parse(t, destination), DesiredHash: artifact.HashFileContentWithExecutable(content, false),
		ContentKind: realization.PathProjectionFile, PermissionPolicy: realization.PathPermissionsExact,
		DesiredFileMode: 0o600, Previous: previous,
	}
	if previous != nil {
		input.Subject = previous.Subject()
		if input.Destination == previous.Destination() {
			input.LiveHash, input.LiveFileMode = previous.ContentHash(), previous.FileMode()
		}
	}
	switch kind {
	case reconcile.ManagedPathCreate:
		input.Reason = reconcile.ReasonMissingOutput
	case reconcile.ManagedPathReplace:
		input.Reason = reconcile.ReasonContentChanged
	case reconcile.ManagedPathRecord:
		input.Reason = reconcile.ReasonStateStale
	case reconcile.ManagedPathRemove:
		input.Reason = reconcile.ReasonRemovedFromManifest
		input.DesiredHash, input.DesiredFileMode, input.ConsumerTargets = "", 0, nil
	}
	decision, err := reconcile.NewManagedPathDecision(input)
	if err != nil {
		t.Fatal(err)
	}
	effects, err := effectpreparation.ManagedPathEffects([]reconcile.ManagedPathDecision{decision})
	if err != nil || len(effects) != 1 {
		t.Fatalf("managed publication effect admission: count=%d error=%v", len(effects), err)
	}
	return effects[0]
}
