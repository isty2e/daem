package projection

import (
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/codec"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func TestSelectedMCPRepairChangesOnlyAnInstalledNamedEntry(t *testing.T) {
	locked := aggregateMCPContract(t, "tools", "declared", nil)
	peer := aggregateMCPContract(t, "peer", "peer-local", nil)
	live := aggregateMCPContract(t, "tools", "host-edited", nil)
	sel, err := topologyprojection.SelectMCPBindings(locked.EntityID())
	if err != nil {
		t.Fatal(err)
	}
	c := aggregateItems(t, locked)[0].Contribution().Contract()
	current := aggregateDocumentForSelections(t, aggregateItems(t, peer, live))
	input := AggregateInput{
		Locked: aggregateLockedSection(t, locked, peer), Expected: []lock.LockedSubjectContract{locked}, Desired: aggregateItems(t, locked),
		States: aggregateStates(t, aggregateItems(t, locked, peer)...), Evidence: []observe.AggregateEvidence{aggregateEvidence(t, c, current)},
		Codecs: aggregatecodec.Catalog(), SelectedTargets: planSelectedTargets(t, target.TargetCodex),
	}
	build := func(in AggregateInput) reconcile.AggregateDecision {
		t.Helper()
		decisions, err := BuildMCPReplacementDecisions(in, sel)
		if err != nil {
			t.Fatal(err)
		}
		return onlyAggregateDecision(t, decisions)
	}
	d := build(input)
	if d.Kind() != reconcile.AggregateReplace || len(d.Subjects()) != 1 {
		t.Fatalf("expected one entry to replace: %+v", d)
	}
	rendered := string(d.Rendered().Document().Content())
	if strings.Contains(rendered, "host-edited") || !strings.Contains(rendered, "declared") || !strings.Contains(rendered, "peer-local") {
		t.Fatalf("repair crossed the selected binding: %s", rendered)
	}

	block, err := NewAggregateSubjectConstraint(locked.SubjectID(), reconcile.ReasonHostPrerequisiteUnqualified, "host does not qualify")
	if err != nil {
		t.Fatal(err)
	}
	input.Constraints = []AggregateSubjectConstraint{block}
	if got := build(input); got.Kind() != reconcile.AggregateBlocked || got.Reason() != reconcile.ReasonHostPrerequisiteUnqualified {
		t.Fatalf("publication prerequisite bypassed: %v %v", got.Kind(), got.Reason())
	}
	input.Constraints = nil
	input.States = aggregateStates(t, aggregateItems(t, peer)...)
	input.ManageUnmanagedMatches = true
	if _, err := BuildMCPReplacementDecisions(input, sel); err == nil {
		t.Fatal("unclaimed binding was admitted for replacement")
	}

	input.States = aggregateStates(t, aggregateItems(t, locked)...)
	input.Evidence = []observe.AggregateEvidence{aggregateEvidence(t, c, aggregate.AbsentDocument())}
	if d := build(input); d.Kind() != reconcile.AggregateCreate {
		t.Fatalf("proved missing recorded binding: %s", d.Kind())
	}
}
