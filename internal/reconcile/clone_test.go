package reconcile

import (
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/outputtest"
)

func mustPathDecision(t *testing.T, input ManagedPathDecisionInput) ManagedPathDecision {
	t.Helper()
	decision, err := NewManagedPathDecision(input)
	if err != nil {
		t.Fatal(err)
	}
	return decision
}

func TestResultCloneIsIndependentFromOuterSliceMutation(t *testing.T) {
	subject, err := topology.NewSubjectID(topology.SubjectProjection, "test.plan", "one")
	if err != nil {
		t.Fatal(err)
	}
	decision := mustPathDecision(t, ManagedPathDecisionInput{
		Kind: ManagedPathNoOp, Reason: ReasonAlreadyCurrent,
		Subject:         subject,
		ConsumerTargets: []target.Target{target.TargetCodex},
		Scope:           target.ScopeProject,
		Destination:     outputtest.Parse(t, "AGENTS.md"),
	})
	input := []ManagedPathDecision{decision}
	original := mustReconciliationResult(t, input, nil)
	input[0] = ManagedPathDecision{}

	cloned := original.Clone()
	clonedPaths := cloned.ManagedPaths()
	clonedPaths[0] = ManagedPathDecision{}

	originalPaths := original.ManagedPaths()
	if len(originalPaths) != 1 || originalPaths[0].Kind() != ManagedPathNoOp ||
		len(original.Aggregates()) != 0 {
		t.Fatal("constructor input or returned accessor mutated the source plan")
	}
}

func TestNewResultRejectsMissingAndDuplicateManagedPathVariants(t *testing.T) {
	if _, err := NewResult(ResultInput{Context: ContextInspect, ManagedPaths: []ManagedPathDecision{{}}}); err == nil {
		t.Fatal("NewResult accepted a managed path decision without a variant")
	}

	subject, err := topology.NewSubjectID(topology.SubjectProjection, "test.plan", "duplicate")
	if err != nil {
		t.Fatal(err)
	}
	decision := mustPathDecision(t, ManagedPathDecisionInput{
		Kind: ManagedPathNoOp, Reason: ReasonAlreadyCurrent,
		Subject:         subject,
		ConsumerTargets: []target.Target{target.TargetCodex},
		Scope:           target.ScopeProject,
		Destination:     outputtest.Parse(t, "AGENTS.md"),
	})
	if _, err := NewResult(ResultInput{Context: ContextInspect, ManagedPaths: []ManagedPathDecision{decision, decision}}); err == nil {
		t.Fatal("NewResult accepted duplicate managed path decisions")
	}
}

func TestManagedPathDecisionRejectsInvalidIdentity(t *testing.T) {
	projection, err := topology.NewSubjectID(topology.SubjectProjection, "test.plan", "valid")
	if err != nil {
		t.Fatal(err)
	}
	resource, err := topology.NewSubjectID(topology.SubjectResource, "test.plan", "wrong-kind")
	if err != nil {
		t.Fatal(err)
	}
	base := ManagedPathDecisionInput{
		Kind: ManagedPathNoOp, Reason: ReasonAlreadyCurrent, Subject: projection,
		ConsumerTargets: []target.Target{target.TargetCodex}, Scope: target.ScopeProject,
		Destination: outputtest.Parse(t, "AGENTS.md"),
	}
	mustPathDecision(t, base)
	for name, change := range map[string]func(*ManagedPathDecisionInput){
		"resource":                            func(in *ManagedPathDecisionInput) { in.Subject = resource },
		"unknown scope":                       func(in *ManagedPathDecisionInput) { in.Scope = "workspace" },
		"project destination in global scope": func(in *ManagedPathDecisionInput) { in.Scope = target.ScopeGlobal },
		"global destination in project scope": func(in *ManagedPathDecisionInput) { in.Destination = outputtest.Parse(t, "~/AGENTS.md") },
		"no destination":                      func(in *ManagedPathDecisionInput) { in.Destination = output.Destination{} },
		"no owner":                            func(in *ManagedPathDecisionInput) { in.ConsumerTargets = nil },
		"duplicate consumer": func(in *ManagedPathDecisionInput) {
			in.ConsumerTargets = []target.Target{target.TargetCodex, target.TargetCodex}
		},
	} {
		in := base
		change(&in)
		if _, err := NewManagedPathDecision(in); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestNewResultAcceptsRemovalWithOnlyPreviousConsumerAuthority(t *testing.T) {
	entityID, err := entity.New(entity.KindInstructions, "removed")
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.Subject(entityID, "instructions.project.agents")
	if err != nil {
		t.Fatal(err)
	}
	previous, err := durable.NewManagedPathState(
		subject,
		[]target.Target{target.TargetCodex},
		target.ScopeProject,
		outputtest.Parse(t, "AGENTS.md"),
		artifact.HashFileContent([]byte("previous")),
		realization.PathProjectionFile,
		realization.PathPermissionsExact,
		0o600,
	)
	if err != nil {
		t.Fatal(err)
	}
	decision := mustPathDecision(t, ManagedPathDecisionInput{
		Kind: ManagedPathRemove, Reason: ReasonRemovedFromManifest,
		Subject:     subject,
		Scope:       target.ScopeProject,
		Destination: outputtest.Parse(t, "AGENTS.md"),
		Previous:    &previous,
	})
	if _, err := NewResult(ResultInput{Context: ContextInspect, ManagedPaths: []ManagedPathDecision{decision}}); err != nil {
		t.Fatalf("NewResult rejected previous-state-backed removal: %v", err)
	}
}
