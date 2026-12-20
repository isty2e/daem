package mcp

import (
	"fmt"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/topology"
)

type projectionBinding struct {
	subject      topology.SubjectID
	contribution aggregate.ManagedContribution
	adopted      bool
}

func (binding projectionBinding) observe(input aggregateProjectionObservation, recorded aggregate.ProjectionAddress, shadowing ShadowState) (AggregateProjectionObservation, error) {
	subject, contribution := binding.subject, binding.contribution
	if input.observed == (input.failureReason != "" || input.readUnavailable) ||
		(input.readUnavailable && input.failureReason != "") {
		return AggregateProjectionObservation{}, fmt.Errorf("MCP aggregate observation requires exactly one success or failure fact")
	}
	if input.observed && !input.state.Contract().Equal(contribution.Contract()) {
		return AggregateProjectionObservation{}, fmt.Errorf("MCP aggregate projection evidence differs from its locked contract")
	}
	contentPath, err := contribution.LegacyContentPath()
	if err != nil {
		return AggregateProjectionObservation{}, err
	}
	ownership := ownershipObservation(binding.ownership(recorded, input.observed && input.state.Present()))
	observation := AggregateProjectionObservation{
		Subject:   subject,
		Ownership: ownership,
		Shadowing: shadowObservation(shadowing),
	}
	observation.Projection = projectionObservationFromAggregate(input, contribution, contentPath, ownership)
	return observation, nil
}

func projectionObservationFromAggregate(
	input aggregateProjectionObservation,
	contribution aggregate.ManagedContribution,
	contentPath string,
	ownership OwnershipObservation,
) ProjectionObservation {
	observation := ProjectionObservation{
		State:       ProjectionMissing,
		ConfigPath:  contribution.AggregateRoot(),
		ContentPath: contentPath,
	}
	if input.unsupportedAlternateConfig {
		observation.State = ProjectionUnsupported
		observation.Reason = ReasonUnsupportedAlternateConfig
		return observation
	}
	if input.readUnavailable {
		observation.State = ProjectionUnsupported
		observation.Reason = ReasonConfigUnavailable
		return observation
	}
	if input.failureReason != "" {
		observation.State = ProjectionUnsupported
		observation.Reason = reasonFromCodecFailure(input.failureReason)
		switch input.failureReason {
		case aggregate.CodecFailureDocumentMalformed, aggregate.CodecFailureDuplicateKey:
			observation.State = ProjectionMalformed
			if observation.Reason == ReasonNone {
				observation.Reason = ReasonConfigMalformed
			}
		default:
			if observation.Reason == ReasonNone {
				observation.Reason = ReasonProjectionEquivalenceUndefined
			}
		}
		return observation
	}
	observation.Present = input.state.Present()
	if !observation.Present {
		return observation
	}
	observation.Equivalent =
		input.state.DeclaredProjection() == contribution.CanonicalContribution()
	if ownership.State == OwnershipUnmanagedSameName {
		observation.State = ProjectionUnmanagedSameName
		observation.Reason = ReasonRoutePreexistingUnowned
		return observation
	}
	if observation.Equivalent {
		observation.State = ProjectionProjected
		return observation
	}
	observation.State = ProjectionDrifted
	return observation
}

func reasonFromCodecFailure(reason aggregate.CodecFailureReason) ReasonCode {
	switch reason {
	case aggregate.CodecFailureDocumentMalformed, aggregate.CodecFailureDuplicateKey:
		return ReasonConfigMalformed
	case aggregate.CodecFailureUnsupportedTransport:
		return ReasonUnsupportedTransport
	case aggregate.CodecFailureUnsupportedManagedField:
		return ReasonUnsupportedManagedField
	case aggregate.CodecFailureSecretLiteralForbidden:
		return ReasonSecretLiteralForbidden
	case aggregate.CodecFailureCanonicalInvalid:
		return ReasonStaleAdapterContract
	default:
		return ReasonProjectionEquivalenceUndefined
	}
}

func ownershipObservation(state OwnershipState) OwnershipObservation {
	switch state {
	case OwnershipManaged, OwnershipAdopted, OwnershipUnmanagedSameName, OwnershipUnknown:
	default:
		state = OwnershipUnknown
	}
	observation := OwnershipObservation{State: state}
	switch state {
	case OwnershipUnmanagedSameName:
		observation.Reason = ReasonRoutePreexistingUnowned
	case OwnershipUnknown:
		observation.Reason = ReasonOwnershipStateUnobserved
	}
	return observation
}

func shadowObservation(state ShadowState) ShadowObservation {
	switch state {
	case ShadowUnshadowed, ShadowShadowedByLocal, ShadowLowerPrecedenceUserConflict, ShadowCarrierCollision, ShadowUnknown, ShadowObserverUnsupported:
	default:
		state = ShadowUnknown
	}
	observation := ShadowObservation{State: state}
	switch state {
	case ShadowShadowedByLocal, ShadowLowerPrecedenceUserConflict, ShadowCarrierCollision:
		observation.Reason = ReasonConfigShadowed
	case ShadowUnknown:
		observation.Reason = ReasonEffectiveStateUnobserved
	case ShadowObserverUnsupported:
		observation.Reason = ReasonEffectiveObserverUnsupported
	}
	return observation
}
