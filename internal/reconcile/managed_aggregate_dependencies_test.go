package reconcile

import (
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/outputtest"
)

func TestKeyMoveRequiresTwoBlockedEndpoints(t *testing.T) {
	id, _ := entity.New(entity.KindAgentConfig, "prefs")
	path, _ := output.NewKeyPath("theme")
	unit, _ := output.NewKeyFootprint(path)
	codec, _ := aggregate.AgentConfigCodecForSyntax("toml")
	subject, err := topologyprojection.AgentConfigKeySubject(id, target.TargetCodex, target.ScopeProject, path)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := func(file string, recorded bool, kind AggregateDecisionKind) AggregateDecision {
		t.Helper()
		root := outputtest.Parse(t, ".codex/"+file)
		contract, err := aggregate.NewAgentConfigProjectionContract(target.TargetCodex, target.ScopeProject, root, unit, codec)
		if err != nil {
			t.Fatal(err)
		}
		delta := AggregateSubjectDecisionInput{Subject: subject, Contract: contract, Kind: kind, Reason: ReasonDestinationConflict, MutatesHost: kind == AggregateCreate}
		if recorded {
			previous, err := aggregate.NewManagedContribution(contract, "1")
			if err != nil {
				t.Fatal(err)
			}
			delta.Previous = &previous
		}
		decision, err := NewAggregateDecision(AggregateDecisionInput{
			Kind: AggregateBlocked, Reason: ReasonDestinationConflict, DocumentAddress: contract.Address().Document(), CodecContractID: codec,
			Projections: []AggregateProjectionDecisionInput{{Contract: contract, Kind: kind, Reason: ReasonDestinationConflict, Subjects: []AggregateSubjectDecisionInput{delta}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return decision
	}

	old := endpoint("a.toml", true, AggregateBlocked)
	next := endpoint("b.toml", false, AggregateBlocked)
	other := endpoint("c.toml", false, AggregateBlocked)
	write := endpoint("b.toml", false, AggregateCreate)
	dependency := DelegateDependency{Kind: DelegateDependencyProjection, Subject: subject}
	dependent := DelegateAction{dependencies: []DelegateDependency{dependency}}
	for _, rows := range [][]AggregateDecision{{old, next}, {next, old}} {
		if err := validateDelegateDependencies(ContextInspect, nil, rows, []DelegateAction{dependent}); err == nil {
			t.Fatal("blocked move left a dependency clear")
		}
		blocked := dependent
		blocked.risks = []DelegateRisk{{Code: DelegateRiskPreconditionBlocked, Severity: DelegateRiskBlock, Subject: delegateDependencyRiskSubject(dependency)}}
		if err := validateDelegateDependencies(ContextInspect, nil, rows, []DelegateAction{blocked}); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		context OperationContext
		rows    []AggregateDecision
		allowed bool
	}{
		{ContextInspect, []AggregateDecision{old, next}, true},
		{ContextApply, []AggregateDecision{old, next}, false},
		{ContextDryRun, []AggregateDecision{old, next}, false},
		{ContextInspect, []AggregateDecision{next, other}, false},
		{ContextInspect, []AggregateDecision{old, next, other}, false},
		{ContextInspect, []AggregateDecision{old, write}, false},
		{ContextInspect, []AggregateDecision{write, other}, false},
	} {
		_, err := NewResult(ResultInput{Context: tc.context, Aggregates: tc.rows})
		if (err == nil) != tc.allowed {
			t.Fatalf("%s (%d endpoints): want allowed=%t, got %v", tc.context, len(tc.rows), tc.allowed, err)
		}
	}
}

func TestAggregateBlockedSubjectsPreserveDocumentAndSubjectBoundaries(t *testing.T) {
	tests := []struct {
		name         string
		documentKind AggregateDecisionKind
		subjectKind  AggregateDecisionKind
		want         []string
	}{
		{name: "clear", documentKind: AggregateNoOp, subjectKind: AggregateNoOp},
		{name: "subject only", documentKind: AggregateNoOp, subjectKind: AggregateBlocked, want: []string{"alpha"}},
		{name: "whole document", documentKind: AggregateBlocked, subjectKind: AggregateNoOp, want: []string{"alpha", "zeta"}},
		{name: "both", documentKind: AggregateBlocked, subjectKind: AggregateBlocked, want: []string{"alpha", "zeta"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := aggregateDecisionInputForServer(t, "zeta")
			sibling := aggregateDecisionInputForServer(t, "alpha")
			sibling.Projections[0].Subjects[0].Kind = test.subjectKind
			input.Projections = append(input.Projections, sibling.Projections...)
			input.Kind = test.documentKind
			decision, err := NewAggregateDecision(input)
			if err != nil {
				t.Fatal(err)
			}

			blocked := decision.BlockedSubjects()
			keys := make([]string, 0, len(blocked))
			for _, subject := range blocked {
				keys = append(keys, subject.Key())
			}
			if !slices.Equal(keys, test.want) {
				t.Fatalf("blocked subjects = %v, want %v", keys, test.want)
			}

			if len(blocked) != 0 {
				blocked[0] = topology.SubjectID{}
				if decision.BlockedSubjects()[0].Key() != test.want[0] {
					t.Fatal("blocked subject accessor exposed mutable model storage")
				}
			}
		})
	}
}
