package mcp

import (
	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

func (binding projectionBinding) ownership(recorded aggregate.ProjectionAddress, present bool) OwnershipState {
	if recorded == binding.contribution.Address() {
		if binding.adopted {
			return OwnershipAdopted
		}
		return OwnershipManaged
	}
	if present {
		return OwnershipUnmanagedSameName
	}
	return OwnershipUnknown
}

func (binding projectionBinding) lastAttempt(attempts []durableattempt.DelegateAttempt, planIdentity string) LastDelegateAttemptInput {
	recordedAttempt, ok := findDelegateAttemptRecord(attempts, binding.subject, binding.contribution.Target(), binding.contribution.Scope())
	if !ok {
		return LastDelegateAttemptInput{}
	}
	if !recordedAttempt.MatchesPlanIdentity(planIdentity) {
		return LastDelegateAttemptInput{Observed: true}
	}
	return LastDelegateAttemptInput{
		Observed: true, MatchesPlanIdentity: true,
		Status: delegateAttemptState(recordedAttempt.Status()),
		Reason: delegateAttemptReason(recordedAttempt.Reason()),
	}
}

func findDelegateAttemptRecord(
	records []durableattempt.DelegateAttempt,
	subject topology.SubjectID,
	selectedTarget target.Target,
	selectedScope target.Scope,
) (durableattempt.DelegateAttempt, bool) {
	for _, item := range records {
		if item.Subject() == subject &&
			item.Target() == selectedTarget &&
			item.Scope() == selectedScope {
			return item, true
		}
	}
	return durableattempt.DelegateAttempt{}, false
}

func delegateAttemptState(status durableattempt.DelegateAttemptStatus) DelegateAttemptState {
	switch status {
	case durableattempt.DelegateStatusSucceeded:
		return DelegateAttemptSucceeded
	case durableattempt.DelegateStatusFailed:
		return DelegateAttemptFailed
	case durableattempt.DelegateStatusBlocked:
		return DelegateAttemptBlocked
	default:
		return DelegateAttemptNotObserved
	}
}

func delegateAttemptReason(reason durableattempt.DelegateAttemptReason) ReasonCode {
	switch reason {
	case durableattempt.DelegateReasonPolicyBlocked:
		return ReasonDelegatePolicyBlocked
	case durableattempt.DelegateReasonMissingEnvRef:
		return ReasonDelegateMissingEnvRef
	case durableattempt.DelegateReasonMissingRunner:
		return ReasonDelegateMissingRunner
	case durableattempt.DelegateReasonNonZeroExit:
		return ReasonDelegateNonZeroExit
	case durableattempt.DelegateReasonTimeout:
		return ReasonDelegateTimeout
	case durableattempt.DelegateReasonRunnerError:
		return ReasonDelegateRunnerError
	case durableattempt.DelegateReasonWorkDirAuthority:
		return ReasonDelegateWorkDirAuthority
	default:
		return ReasonNone
	}
}
