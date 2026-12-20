package mcp

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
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
	Managed       []durable.ManagedAggregateState
	Attempts      []durableattempt.DelegateAttempt
	Evidence      []observe.AggregateEvidence
	Failures      []observe.AggregateObservationFailure
	Preconditions []observe.AggregatePreconditionEvidence
	RetainedPiMCP map[aggregate.ProjectionAddress]aggregate.ProjectionContract
	Codecs        aggregate.CodecCatalog
}

// LockedProjectionObservation correlates one locked MCP projection with
// current passive evidence and separately classified attempt history.
type LockedProjectionObservation struct {
	current                AggregateProjectionObservation
	lastDelegateAttempt    LastDelegateAttemptObservation
	target                 target.Target
	scope                  target.Scope
	configPath             output.Destination
	contentPath            aggregate.ContentPath
	adapterContractVersion aggregate.CodecContractID
}

func lockedMCPProjection(contract lock.LockedSubjectContract) (projectionBinding, error) {
	subject := contract.SubjectID()
	if _, ok := catalog.Product().LookupMCPBySubject(subject); !ok {
		return projectionBinding{}, fmt.Errorf("subject %q is not an MCP projection", subject)
	}
	item, present, err := contract.ManagedAggregateContribution()
	if err != nil {
		return projectionBinding{}, err
	}
	if !present {
		return projectionBinding{}, fmt.Errorf("MCP projection subject %q is missing a managed aggregate realization", subject.Key())
	}
	return projectionBinding{subject: subject, contribution: item.Contribution(), adopted: contract.Ownership() == lock.OwnershipAdopted}, nil
}

// ClassifyLockedProjections joins each locked entry to its observed view,
// recorded address and attempt history before classifying it.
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
	managed := make(map[topology.SubjectID]aggregate.ProjectionAddress, len(input.Managed))
	for _, state := range input.Managed {
		if _, duplicate := managed[state.Subject()]; duplicate {
			return nil, fmt.Errorf("duplicate recorded projection for %q", state.Subject())
		}
		managed[state.Subject()] = state.Contribution().Address()
	}
	result := make([]LockedProjectionObservation, 0, len(input.Contracts))
	for _, contract := range input.Contracts {
		binding, err := lockedMCPProjection(contract)
		if err != nil {
			return nil, err
		}
		subject, contribution := binding.subject, binding.contribution
		var lastDelegateInput LastDelegateAttemptInput
		if plan, ok := contract.DelegatePlan(); ok {
			lastDelegateInput = binding.lastAttempt(input.Attempts, plan.IdentityKey())
		}

		projection, err := observed.lockedProjection(contribution.Contract(), input.RetainedPiMCP, input.Codecs)
		if err != nil {
			return nil, fmt.Errorf("MCP projection %q config evidence: %w", subject.Key(), err)
		}
		lastDelegateObservation, err := LastDelegateAttemptObservationFromInput(lastDelegateInput)
		if err != nil {
			return nil, fmt.Errorf("MCP projection %q delegate attempt classification: %w", subject.Key(), err)
		}
		current, err := binding.observe(projection, managed[subject], ShadowObserverUnsupported)
		if err != nil {
			return nil, err
		}
		contentPath, err := contribution.Address().LegacyContentPath()
		if err != nil {
			return nil, err
		}
		result = append(result, LockedProjectionObservation{
			current:                current,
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

func (observation LockedProjectionObservation) LastDelegateAttempt() LastDelegateAttemptObservation {
	return observation.lastDelegateAttempt
}
