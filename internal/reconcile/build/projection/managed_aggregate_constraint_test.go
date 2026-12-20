package projection

import (
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/reconcile/build/setting"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	"github.com/isty2e/daem/test/outputtest"
)

func TestAggregateSubjectConstraintBlocksAnOtherwiseWritableProjection(t *testing.T) {
	input := aggregateConstraintTestInput(t)
	subject := input.Expected[0].SubjectID()
	constraint, err := setting.NewConstraint(
		subject,
		reconcile.ReasonOwnershipConflict,
		"another owner controls the projection",
	)
	if err != nil {
		t.Fatalf("setting.NewConstraint returned error: %v", err)
	}
	input.Constraints = []setting.Constraint{constraint}

	decisions, err := buildAggregateDecisionsForTest(input)
	if err != nil {
		t.Fatalf("BuildAggregateDecisions returned error: %v", err)
	}
	decision := onlyAggregateDecision(t, decisions)
	if !decision.IsBlocked() ||
		decision.Reason() != reconcile.ReasonOwnershipConflict ||
		decision.MutatesHost() {
		t.Fatalf(
			"decision = %q/%q mutates=%t, want blocked ownership conflict",
			decision.Kind(),
			decision.Reason(),
			decision.MutatesHost(),
		)
	}
}

func TestAggregateSubjectConstraintPreservesNonLockCauseWithinProjection(t *testing.T) {
	guard := aggregateHookContract(t, "guard", "echo guard")
	audit := aggregateHookContract(t, "audit", "echo audit")
	items := aggregateItems(t, guard, audit)
	constraint, err := setting.NewConstraint(
		guard.SubjectID(),
		reconcile.ReasonOwnershipObservationMissing,
		"ownership was not observed",
	)
	if err != nil {
		t.Fatal(err)
	}

	decisions, err := buildAggregateDecisionsForTest(AggregateInput{
		Locked:          aggregateLockedSection(t, guard, audit),
		Expected:        []lock.LockedSubjectContract{guard, audit},
		Desired:         items,
		Evidence:        []observe.AggregateEvidence{aggregateEvidence(t, items[0].Contribution().Contract(), aggregate.AbsentDocument())},
		Constraints:     []setting.Constraint{constraint},
		SelectedTargets: planSelectedTargets(t, target.TargetCodex),
	})
	if err != nil {
		t.Fatal(err)
	}
	result := mustReconciliationResult(t, nil, decisions)
	views := aggregateSubjectDecisionsBySubject(t, result.Decisions())
	for _, subject := range []topology.SubjectID{guard.SubjectID(), audit.SubjectID()} {
		if got := views[subject]; got.Reason() != reconcile.ReasonOwnershipObservationMissing {
			t.Fatalf("subject %q reason = %q, want missing ownership observation", subject, got.Reason())
		}
	}
	if result.HasLockReadinessErrors() {
		t.Fatal("non-lock constraint within one projection requested a lock rebuild")
	}
}

func TestAggregateSubjectConstraintDoesNotBecomeLockBlockerOnObservationFailure(t *testing.T) {
	context7 := aggregateMCPContract(t, "context7", "npx", []string{"-y", "@upstash/context7-mcp"})
	filesystem := aggregateMCPContract(t, "filesystem", "npx", []string{"-y", "@modelcontextprotocol/server-filesystem", "."})
	items := aggregateItems(t, context7, filesystem)
	constraint, err := setting.NewConstraint(
		context7.SubjectID(),
		reconcile.ReasonDestinationConflict,
		"destination is occupied",
	)
	if err != nil {
		t.Fatal(err)
	}
	failure := aggregateConstraintObservationFailure(
		t,
		aggregateContractsFromItems(items),
		aggregate.ExistingDocument([]byte(`{"mcpServers":null}`)),
	)

	decisions, err := buildAggregateDecisionsForTest(AggregateInput{
		Locked:              aggregateLockedSection(t, context7, filesystem),
		Expected:            []lock.LockedSubjectContract{context7, filesystem},
		Desired:             items,
		ObservationFailures: []observe.AggregateObservationFailure{failure},
		Constraints:         []setting.Constraint{constraint},
		SelectedTargets:     planSelectedTargets(t, target.TargetCodex),
	})
	if err != nil {
		t.Fatal(err)
	}
	result := mustReconciliationResult(t, nil, decisions)
	views := aggregateSubjectDecisionsBySubject(t, result.Decisions())
	if got := views[context7.SubjectID()]; got.Reason() != reconcile.ReasonDestinationConflict {
		t.Fatalf("constrained subject reason = %q, want destination conflict", got.Reason())
	}
	if got := views[filesystem.SubjectID()]; got.Reason() != reconcile.ReasonInvalidDesiredState {
		t.Fatalf("unconstrained sibling reason = %q, want invalid desired state", got.Reason())
	}
	if result.HasLockReadinessErrors() {
		t.Fatal("destination constraint plus observation failure requested a lock rebuild")
	}
	decision := onlyAggregateDecision(t, decisions)
	if decision.MutatesHost() || decision.MutatesState() {
		t.Fatal("blocked aggregate decision mutates host or state")
	}
}

func TestAggregateSubjectConstraintDoesNotBecomeLockBlockerOnPreconditionFailure(t *testing.T) {
	context7 := aggregateOpenCodeMCPContract(t, "context7", "npx", []string{"-y", "@upstash/context7-mcp"})
	filesystem := aggregateOpenCodeMCPContract(t, "filesystem", "npx", []string{"-y", "@modelcontextprotocol/server-filesystem", "."})
	items := aggregateItems(t, context7, filesystem)
	contracts := aggregateContractsFromItems(items)
	selection, err := aggregate.NewSelection(contracts)
	if err != nil {
		t.Fatal(err)
	}
	preconditions, admitted, err := aggregate.OperationPreconditionsForSelection(selection)
	if err != nil {
		t.Fatal(err)
	}
	if !admitted || len(preconditions) != 1 {
		t.Fatalf("operation preconditions = %#v admitted=%t, want one", preconditions, admitted)
	}
	preconditionEvidence, err := observe.NewAggregatePreconditionEvidence(
		selection.DocumentCodecKey(),
		preconditions[0],
		false,
	)
	if err != nil {
		t.Fatal(err)
	}
	constraint, err := setting.NewConstraint(
		context7.SubjectID(),
		reconcile.ReasonOwnershipConflict,
		"ownership conflicts",
	)
	if err != nil {
		t.Fatal(err)
	}

	decisions, err := buildAggregateDecisionsForTest(AggregateInput{
		Locked:               aggregateLockedSection(t, context7, filesystem),
		Expected:             []lock.LockedSubjectContract{context7, filesystem},
		Desired:              items,
		Evidence:             []observe.AggregateEvidence{aggregateEvidenceForContracts(t, contracts, aggregate.AbsentDocument())},
		PreconditionEvidence: []observe.AggregatePreconditionEvidence{preconditionEvidence},
		Constraints:          []setting.Constraint{constraint},
		SelectedTargets:      planSelectedTargets(t, target.TargetOpenCode),
	})
	if err != nil {
		t.Fatal(err)
	}
	result := mustReconciliationResult(t, nil, decisions)
	views := aggregateSubjectDecisionsBySubject(t, result.Decisions())
	if got := views[context7.SubjectID()]; got.Reason() != reconcile.ReasonOwnershipConflict {
		t.Fatalf("constrained subject reason = %q, want ownership conflict", got.Reason())
	}
	if got := views[filesystem.SubjectID()]; got.Reason() != reconcile.ReasonInvalidDesiredState {
		t.Fatalf("unconstrained sibling reason = %q, want invalid desired state", got.Reason())
	}
	if result.HasLockReadinessErrors() {
		t.Fatal("ownership constraint plus precondition failure requested a lock rebuild")
	}
	decision := onlyAggregateDecision(t, decisions)
	if decision.MutatesHost() || decision.MutatesState() {
		t.Fatal("blocked aggregate decision mutates host or state")
	}
}

func TestBlockedContributionCannotPublishADiagnosticSubset(t *testing.T) {
	withheld := aggregateMCPContract(t, "one", "npx", []string{"one"})
	ready := aggregateMCPContract(t, "two", "npx", []string{"two"})
	items := aggregateItems(t, withheld, ready)
	constraint, err := setting.NewConstraint(withheld.SubjectID(), reconcile.ReasonDestinationConflict, "reserved entry")
	if err != nil {
		t.Fatal(err)
	}
	input := AggregateInput{
		Locked: aggregateLockedSection(t, withheld, ready), Expected: []lock.LockedSubjectContract{withheld, ready}, Desired: items,
		Evidence:        []observe.AggregateEvidence{aggregateEvidenceForContracts(t, aggregateContractsFromItems(items), aggregate.AbsentDocument())},
		SelectedTargets: planSelectedTargets(t, target.TargetCodex),
	}
	full, err := buildAggregateDecisionsForTest(input)
	if err != nil {
		t.Fatal(err)
	}
	if !onlyAggregateDecision(t, full).MutatesHost() {
		t.Fatal("unconstrained document was not writable")
	}
	input.Constraints = []setting.Constraint{constraint}
	partial, err := buildAggregateDecisionsForTest(input)
	if err != nil {
		t.Fatal(err)
	}
	blocked := onlyAggregateDecision(t, partial)
	if !blocked.IsBlocked() || blocked.MutatesHost() || len(blocked.CodecPlan().Intents()) != 0 || blocked.Rendered().Document().Exists() {
		t.Fatal("rendering the ready server for diagnosis yielded a write program")
	}
	views := aggregateSubjectDecisionsBySubject(t, mustReconciliationResult(t, nil, partial).Decisions())
	if views[ready.SubjectID()].Reason() != reconcile.ReasonAggregateSiblingBlocked {
		t.Fatal("diagnostic render lost the ready sibling")
	}
}

func TestAggregateMixedBlockersUseLockCauseForUnaffectedSibling(t *testing.T) {
	constrained := aggregateMCPContract(t, "a-constrained", "npx", []string{"-y", "constrained"})
	lockOnly := aggregateMCPContract(t, "b-lock-only", "npx", []string{"-y", "lock-only"})
	unaffected := aggregateMCPContract(t, "c-unaffected", "npx", []string{"-y", "unaffected"})
	lockedOrders := [][]lock.LockedSubjectContract{
		{constrained, lockOnly, unaffected},
		{constrained, unaffected, lockOnly},
		{lockOnly, constrained, unaffected},
		{lockOnly, unaffected, constrained},
		{unaffected, constrained, lockOnly},
		{unaffected, lockOnly, constrained},
	}

	for index, lockedOrder := range lockedOrders {
		expected := []lock.LockedSubjectContract{constrained, unaffected}
		if index%2 != 0 {
			expected = []lock.LockedSubjectContract{unaffected, constrained}
		}
		desired := aggregateItems(t, expected...)
		constraint, err := setting.NewConstraint(
			constrained.SubjectID(),
			reconcile.ReasonDestinationConflict,
			"destination is occupied",
		)
		if err != nil {
			t.Fatal(err)
		}

		decisions, err := buildAggregateDecisionsForTest(AggregateInput{
			Locked:          aggregateLockedSection(t, lockedOrder...),
			Expected:        expected,
			Desired:         desired,
			Evidence:        []observe.AggregateEvidence{aggregateEvidenceForContracts(t, aggregateContractsFromItems(desired), aggregate.AbsentDocument())},
			Constraints:     []setting.Constraint{constraint},
			SelectedTargets: planSelectedTargets(t, target.TargetCodex),
		})
		if err != nil {
			t.Fatalf("permutation %d: %v", index, err)
		}
		result := mustReconciliationResult(t, nil, decisions)
		views := aggregateSubjectDecisionsBySubject(t, result.Decisions())
		if got := views[constrained.SubjectID()]; got.Reason() != reconcile.ReasonDestinationConflict {
			t.Fatalf("permutation %d constrained reason = %q", index, got.Reason())
		}
		if got := views[lockOnly.SubjectID()]; got.Reason() != reconcile.ReasonUnexpectedLockSubject {
			t.Fatalf("permutation %d lock-only reason = %q", index, got.Reason())
		}
		if got := views[unaffected.SubjectID()]; got.Reason() != reconcile.ReasonAggregateLockBlocked {
			t.Fatalf("permutation %d unaffected reason = %q, want aggregate lock blocked", index, got.Reason())
		}
		if !result.HasLockReadinessErrors() {
			t.Fatalf("permutation %d lost lock-readiness semantics", index)
		}
		decision := onlyAggregateDecision(t, decisions)
		if decision.MutatesHost() || decision.MutatesState() {
			t.Fatalf("permutation %d blocked aggregate mutates host or state", index)
		}
	}
}

func TestAggregateSubjectConstraintRejectsUnknownOrDuplicateSubjects(t *testing.T) {
	input := aggregateConstraintTestInput(t)
	subject := input.Expected[0].SubjectID()
	first, err := setting.NewConstraint(
		subject,
		reconcile.ReasonOwnershipObservationMissing,
		"ownership is unknown",
	)
	if err != nil {
		t.Fatal(err)
	}
	input.Constraints = []setting.Constraint{first, first}
	_, err = buildAggregateDecisionsForTest(input)
	if err == nil || !strings.Contains(err.Error(), "duplicate aggregate constraint") {
		t.Fatalf("duplicate constraint error = %v", err)
	}

	foreign := syntheticManagedFileSubject(t, "foreign")
	unknown, err := setting.NewConstraint(
		foreign,
		reconcile.ReasonOwnershipConflict,
		"foreign constraint",
	)
	if err != nil {
		t.Fatal(err)
	}
	input.Constraints = []setting.Constraint{unknown}
	_, err = buildAggregateDecisionsForTest(input)
	if err == nil || !strings.Contains(err.Error(), "has no selected expectation") {
		t.Fatalf("foreign constraint error = %v", err)
	}
}

func aggregateConstraintTestInput(t *testing.T) AggregateInput {
	t.Helper()
	contract := aggregateHookContract(t, "guard", "echo guard")
	desired := aggregateItems(t, contract)
	projection := desired[0].Contribution().Contract()
	return AggregateInput{
		Locked:          aggregateLockedSection(t, contract),
		Expected:        []lock.LockedSubjectContract{contract},
		Desired:         desired,
		Evidence:        []observe.AggregateEvidence{aggregateEvidence(t, projection, aggregate.AbsentDocument())},
		SelectedTargets: planSelectedTargets(t, target.TargetCodex),
	}
}

func aggregateConstraintObservationFailure(
	t *testing.T,
	contracts []aggregate.ProjectionContract,
	document aggregate.Document,
) observe.AggregateObservationFailure {
	t.Helper()
	selection, err := aggregate.NewSelection(contracts)
	if err != nil {
		t.Fatal(err)
	}
	failure, err := aggregate.NewCodecFailureFromLegacy(
		aggregate.CodecFailureSelectedShapeUnsupported,
		outputtest.LegacyContentPath(t, contracts[0].Address()),
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := observe.NewAggregateObservationFailure(
		document,
		selection,
		aggregate.DocumentFileMode,
		failure,
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
