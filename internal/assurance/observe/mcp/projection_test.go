package mcp

import (
	"testing"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/snapshottest"
	"github.com/isty2e/daem/internal/supply/artifact"
)

func TestObserveAggregateProjectionClassifiesCurrentPassiveAxes(t *testing.T) {
	contract := claudeMCPRecord(t)
	projected := projectionStateForContract(t, contract, true, lockedCanonicalContribution(t, contract))

	binding, err := lockedMCPProjection(contract)
	if err != nil {
		t.Fatal(err)
	}
	observation, err := binding.observe(aggregateProjectionObservation{
		state:    projected,
		observed: true,
	}, binding.contribution.Address(), ShadowCarrierCollision)
	if err != nil {
		t.Fatalf("classify MCP projection: %v", err)
	}
	if observation.Subject != contract.SubjectID() ||
		observation.Projection.State != ProjectionProjected ||
		observation.Ownership.State != OwnershipManaged ||
		observation.Shadowing.State != ShadowCarrierCollision ||
		observation.Shadowing.Reason != ReasonConfigShadowed {
		t.Fatalf("observation = %#v, want projected managed collision", observation)
	}
}

func TestAdoptionRequiresTheRecordedEntry(t *testing.T) {
	contract := claudeMCPRecord(t)
	binding, err := lockedMCPProjection(contract)
	if err != nil {
		t.Fatal(err)
	}
	binding.adopted = true
	view := aggregateProjectionObservation{
		observed: true, state: projectionStateForContract(t, contract, true, lockedCanonicalContribution(t, contract)),
	}
	other, err := lockedMCPProjection(openCodeMCPRecord(t))
	if err != nil {
		t.Fatal(err)
	}
	current, err := binding.observe(view, binding.contribution.Address(), ShadowObserverUnsupported)
	if err != nil || current.Ownership.State != OwnershipAdopted {
		t.Fatalf("matching entry: %+v, %v", current, err)
	}
	moved, err := binding.observe(view, other.contribution.Address(), ShadowObserverUnsupported)
	if err != nil || moved.Ownership.State != OwnershipUnmanagedSameName || moved.Projection.State != ProjectionUnmanagedSameName {
		t.Fatalf("different recorded address: %+v, %v", moved, err)
	}
}

func TestObserveAggregateProjectionClassifiesMissingDriftOwnershipAndFailure(t *testing.T) {
	contract := antigravityMCPRecord(t)
	binding, err := lockedMCPProjection(contract)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name          string
		input         aggregateProjectionObservation
		recorded      aggregate.ProjectionAddress
		wantState     ProjectionState
		wantReason    ReasonCode
		wantOwnership OwnershipState
	}{
		{
			name: "missing",
			input: aggregateProjectionObservation{
				state:    projectionStateForContract(t, contract, false, ""),
				observed: true,
			},
			wantState:     ProjectionMissing,
			wantOwnership: OwnershipUnknown,
		},
		{
			name: "drifted",
			input: aggregateProjectionObservation{
				state:    projectionStateForContract(t, contract, true, `{"different":true}`),
				observed: true,
			},
			recorded:      binding.contribution.Address(),
			wantState:     ProjectionDrifted,
			wantOwnership: OwnershipManaged,
		},
		{
			name: "same name unmanaged takes precedence",
			input: aggregateProjectionObservation{
				state:    projectionStateForContract(t, contract, true, `{"different":true}`),
				observed: true,
			},
			wantState:     ProjectionUnmanagedSameName,
			wantReason:    ReasonRoutePreexistingUnowned,
			wantOwnership: OwnershipUnmanagedSameName,
		},
		{
			name: "malformed observation failure",
			input: aggregateProjectionObservation{
				failureReason: aggregate.CodecFailureDocumentMalformed,
			},
			wantState:     ProjectionMalformed,
			wantReason:    ReasonConfigMalformed,
			wantOwnership: OwnershipUnknown,
		},
		{
			name: "unsupported transport failure",
			input: aggregateProjectionObservation{
				failureReason: aggregate.CodecFailureUnsupportedTransport,
			},
			wantState:     ProjectionUnsupported,
			wantReason:    ReasonUnsupportedTransport,
			wantOwnership: OwnershipUnknown,
		},
		{
			name: "unsupported managed field failure",
			input: aggregateProjectionObservation{
				failureReason: aggregate.CodecFailureUnsupportedManagedField,
			},
			wantState:     ProjectionUnsupported,
			wantReason:    ReasonUnsupportedManagedField,
			wantOwnership: OwnershipUnknown,
		},
		{
			name: "secret literal failure",
			input: aggregateProjectionObservation{
				failureReason: aggregate.CodecFailureSecretLiteralForbidden,
			},
			wantState:     ProjectionUnsupported,
			wantReason:    ReasonSecretLiteralForbidden,
			wantOwnership: OwnershipUnknown,
		},
		{
			name: "unsupported alternate config",
			input: aggregateProjectionObservation{
				state:                      projectionStateForContract(t, contract, true, lockedCanonicalContribution(t, contract)),
				observed:                   true,
				unsupportedAlternateConfig: true,
			},
			recorded:      binding.contribution.Address(),
			wantState:     ProjectionUnsupported,
			wantReason:    ReasonUnsupportedAlternateConfig,
			wantOwnership: OwnershipManaged,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			observation, err := binding.observe(test.input, test.recorded, ShadowObserverUnsupported)
			if err != nil {
				t.Fatalf("classify MCP projection: %v", err)
			}
			if observation.Projection.State != test.wantState ||
				observation.Projection.Reason != test.wantReason ||
				observation.Ownership.State != test.wantOwnership {
				t.Fatalf(
					"observation = projection %#v ownership %#v, want %q/%q and %q",
					observation.Projection,
					observation.Ownership,
					test.wantState,
					test.wantReason,
					test.wantOwnership,
				)
			}
		})
	}
}

func TestObserveAggregateProjectionRejectsContradictoryOrForeignEvidence(t *testing.T) {
	contract := claudeMCPRecord(t)
	projected := projectionStateForContract(t, contract, true, lockedCanonicalContribution(t, contract))
	foreignContract := openCodeMCPRecord(t)
	foreign := projectionStateForContract(
		t,
		foreignContract,
		true,
		lockedCanonicalContribution(t, foreignContract),
	)

	binding, err := lockedMCPProjection(contract)
	if err != nil {
		t.Fatal(err)
	}
	tests := []aggregateProjectionObservation{
		{},
		{
			state:         projected,
			observed:      true,
			failureReason: aggregate.CodecFailureDocumentMalformed,
		},
		{state: foreign, observed: true},
	}
	for index, input := range tests {
		if _, err := binding.observe(input, aggregate.ProjectionAddress{}, ShadowObserverUnsupported); err == nil {
			t.Fatalf("input %d returned nil error", index)
		}
	}

	resource := snapshottest.ExactSupply(t, snapshottest.ExactSupplyInput{
		Kind:         entity.KindSkill,
		Name:         "review",
		SourceID:     "local:skills/review?mode=vendor",
		ArtifactKind: artifact.ArtifactKindDirectory,
		ContentHash:  artifact.HashFileContent([]byte("review")),
	})
	if _, err := lockedMCPProjection(resource); err == nil {
		t.Fatal("admitted a non-MCP subject")
	}
}

func projectionStateForContract(
	t *testing.T,
	contract lock.LockedSubjectContract,
	present bool,
	canonical string,
) aggregate.ProjectionState {
	t.Helper()
	item, ok, err := contract.ManagedAggregateContribution()
	if err != nil || !ok {
		t.Fatalf("ManagedAggregateContribution = %#v, %t, %v", item, ok, err)
	}
	state, err := aggregate.NewProjectionState(item.Contribution().Contract(), present, present, canonical)
	if err != nil {
		t.Fatalf("NewProjectionState returned error: %v", err)
	}
	return state
}

func lockedCanonicalContribution(
	t *testing.T,
	contract lock.LockedSubjectContract,
) string {
	t.Helper()
	item, ok, err := contract.ManagedAggregateContribution()
	if err != nil || !ok {
		t.Fatalf("ManagedAggregateContribution = %#v, %t, %v", item, ok, err)
	}
	return item.Contribution().CanonicalContribution()
}
