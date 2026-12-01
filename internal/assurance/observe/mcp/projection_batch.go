package mcp

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/hostsurface/catalog"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// LockedProjectionBatchInput contains fresh generic aggregate evidence and the
// locked MCP projections it covers.
type LockedProjectionBatchInput struct {
	Contracts     []lock.LockedSubjectContract
	CurrentState  durable.Snapshot
	Evidence      []observe.AggregateEvidence
	Failures      []observe.AggregateObservationFailure
	Preconditions []observe.AggregatePreconditionEvidence
	Shadowing     map[topology.SubjectID]ShadowState
	Providers     map[topology.SubjectID]ProviderPrerequisiteObservation
	Hosts         map[topology.SubjectID]HostPrerequisiteObservation
}

// LockedProjectionObservation correlates one locked MCP projection with
// current passive evidence and separately classified attempt history.
type LockedProjectionObservation struct {
	current                AggregateProjectionObservation
	provider               ProviderPrerequisiteObservation
	host                   HostPrerequisiteObservation
	lastDelegateAttempt    LastDelegateAttemptObservation
	target                 target.Target
	scope                  target.Scope
	configPath             output.Destination
	contentPath            aggregate.ContentPath
	adapterContractVersion aggregate.CodecContractID
}

// ClassifyLockedProjections derives typed MCP observations without performing
// I/O or granting mutation authority.
func ClassifyLockedProjections(input LockedProjectionBatchInput) ([]LockedProjectionObservation, error) {
	if len(input.Contracts) == 0 {
		return nil, nil
	}
	subjects := make(map[topology.SubjectID]struct{}, len(input.Contracts))
	for _, contract := range input.Contracts {
		subject := contract.SubjectID()
		if _, duplicate := subjects[subject]; duplicate {
			return nil, fmt.Errorf("duplicate locked MCP projection subject %q", subject)
		}
		subjects[subject] = struct{}{}
	}
	observed, err := newAggregateObservationIndex(input.Evidence, input.Failures, input.Preconditions)
	if err != nil {
		return nil, err
	}
	result := make([]LockedProjectionObservation, 0, len(input.Contracts))
	for _, contract := range input.Contracts {
		subject := contract.SubjectID()
		view, ok := catalog.Product().LookupMCPBySubject(subject)
		if !ok {
			return nil, fmt.Errorf("subject %q is not an MCP projection", subject)
		}
		realization, ok := contract.Realization()
		if !ok {
			return nil, fmt.Errorf("MCP projection subject %q is missing a realization", subject.Key())
		}
		contribution, ok := realization.ManagedAggregateContribution()
		if !ok {
			return nil, fmt.Errorf("MCP projection subject %q is not a managed aggregate contribution", subject.Key())
		}
		projection, err := observed.projection(contribution.Contract())
		if err != nil {
			return nil, fmt.Errorf("MCP projection %q config evidence: %w", subject.Key(), err)
		}
		ownership, err := projectionOwnership(
			contract,
			contribution,
			input.CurrentState,
			projection.observed && projection.state.Present(),
		)
		if err != nil {
			return nil, fmt.Errorf("MCP projection %q ownership evidence: %w", subject.Key(), err)
		}
		lastDelegateInput, err := lastDelegateAttempt(contract, contribution, input.CurrentState)
		if err != nil {
			return nil, fmt.Errorf("MCP projection %q delegate attempt evidence: %w", subject.Key(), err)
		}
		lastDelegateObservation, err := LastDelegateAttemptObservationFromInput(lastDelegateInput)
		if err != nil {
			return nil, fmt.Errorf("MCP projection %q delegate attempt classification: %w", subject.Key(), err)
		}
		shadowing, err := shadowingForSubject(input.Shadowing, subject, view, contribution.CodecContractID())
		if err != nil {
			return nil, fmt.Errorf("MCP projection %q effective evidence: %w", subject.Key(), err)
		}
		current, err := ObserveAggregateProjection(AggregateProjectionObservationInput{
			Contract:                   contract,
			Projection:                 projection.state,
			Observed:                   projection.observed,
			FailureReason:              projection.failureReason,
			ReadUnavailable:            projection.readUnavailable,
			UnsupportedAlternateConfig: projection.unsupportedAlternateConfig,
			Ownership:                  ownership,
			Shadowing:                  shadowing,
		})
		if err != nil {
			return nil, err
		}
		provider, err := providerForContract(contract, input.Providers)
		if err != nil {
			return nil, fmt.Errorf("MCP projection %q provider evidence: %w", subject.Key(), err)
		}
		host, err := hostForContract(contract, input.Hosts)
		if err != nil {
			return nil, fmt.Errorf("MCP projection %q host prerequisite evidence: %w", subject.Key(), err)
		}
		contentPath, err := contribution.Address().LegacyContentPath()
		if err != nil {
			return nil, err
		}
		result = append(result, LockedProjectionObservation{
			current:                current,
			provider:               provider,
			host:                   host,
			lastDelegateAttempt:    lastDelegateObservation,
			target:                 contribution.Target(),
			scope:                  contribution.Scope(),
			configPath:             contribution.AggregateRoot(),
			contentPath:            contentPath,
			adapterContractVersion: contribution.CodecContractID(),
		})
	}
	return result, nil
}

func hostForContract(contract lock.LockedSubjectContract, hosts map[topology.SubjectID]HostPrerequisiteObservation) (HostPrerequisiteObservation, error) {
	projection, present, err := contract.ManagedAggregateContribution()
	if err != nil || !present {
		return HostPrerequisiteObservation{}, fmt.Errorf("host prerequisite requires an admitted aggregate projection")
	}
	native := projection.Contribution().CodecContractID() == aggregate.MCPCodecPiNativeStdio
	host, observed := hosts[contract.SubjectID()]
	if native {
		if !observed || (host.State() != HostQualified && host.State() != HostUnqualified) {
			return HostPrerequisiteObservation{}, fmt.Errorf("Native projection requires current host qualification evidence")
		}
		return host, nil
	}
	if observed {
		return HostPrerequisiteObservation{}, fmt.Errorf("non-Native projection carries unexpected host qualification evidence")
	}
	return NewHostPrerequisiteObservation(HostPrerequisiteObservationInput{State: HostNotApplicable})
}

func providerForContract(
	contract lock.LockedSubjectContract,
	providers map[topology.SubjectID]ProviderPrerequisiteObservation,
) (ProviderPrerequisiteObservation, error) {
	subject := contract.SubjectID()
	_, mediated := contract.MCPProviderContribution()
	provider, present := providers[subject]
	switch {
	case mediated && !present:
		return ProviderPrerequisiteObservation{}, fmt.Errorf(
			"provider-mediated projection has no current provider evidence",
		)
	case !mediated && present:
		return ProviderPrerequisiteObservation{}, fmt.Errorf(
			"direct-host projection carries unexpected provider evidence",
		)
	case present:
		if provider.State() == ProviderNotApplicable {
			return ProviderPrerequisiteObservation{}, fmt.Errorf(
				"provider-mediated projection cannot be not_applicable",
			)
		}
		return provider, nil
	default:
		return NewProviderPrerequisiteObservation(ProviderPrerequisiteObservationInput{
			State: ProviderNotApplicable,
		})
	}
}

func shadowingForSubject(
	shadowing map[topology.SubjectID]ShadowState,
	subject topology.SubjectID,
	view catalog.SurfaceView,
	codec aggregate.CodecContractID,
) (ShadowState, error) {
	if !view.SupportsObservation(catalog.ObservationEffectiveConfiguration) || codec == aggregate.MCPCodecPiSharedStdio {
		if _, present := shadowing[subject]; present {
			return "", fmt.Errorf("unsupported effective observer carries observation evidence")
		}
		return ShadowObserverUnsupported, nil
	}
	if state, present := shadowing[subject]; present {
		if state == ShadowObserverUnsupported {
			return "", fmt.Errorf("supported effective observer cannot carry an unsupported outcome")
		}
		return state, nil
	}
	return ShadowUnknown, nil
}

func (observation LockedProjectionObservation) Subject() topology.SubjectID {
	return observation.current.Subject
}

func (observation LockedProjectionObservation) Target() target.Target {
	return observation.target
}

func (observation LockedProjectionObservation) Scope() target.Scope {
	return observation.scope
}

func (observation LockedProjectionObservation) ConfigPath() output.Destination {
	return observation.configPath
}

func (observation LockedProjectionObservation) ContentPath() aggregate.ContentPath {
	return observation.contentPath
}

func (observation LockedProjectionObservation) AdapterContractVersion() aggregate.CodecContractID {
	return observation.adapterContractVersion
}

func (observation LockedProjectionObservation) Current() AggregateProjectionObservation {
	return observation.current
}

func (observation LockedProjectionObservation) Provider() ProviderPrerequisiteObservation {
	return observation.provider
}

func (observation LockedProjectionObservation) Host() HostPrerequisiteObservation {
	return observation.host
}

func (observation LockedProjectionObservation) LastDelegateAttempt() LastDelegateAttemptObservation {
	return observation.lastDelegateAttempt
}
