package reconcile

import "fmt"

// ActionKind identifies the operation needed to reconcile one output.
type ActionKind string

const (
	ActionKindCreate ActionKind = "create"
	ActionKindUpdate ActionKind = "update"
	ActionKindDelete ActionKind = "delete"
	ActionKindRecord ActionKind = "record"
	ActionKindNoOp   ActionKind = "noop"
	ActionKindError  ActionKind = "error"
)

// ActionReason explains why an action was produced.
type ActionReason string

const (
	ReasonMissingOutput               ActionReason = "missing_output"
	ReasonContentChanged              ActionReason = "content_changed"
	ReasonDriftedOutput               ActionReason = "drifted_output"
	ReasonHookAssetInUse              ActionReason = "hook_asset_in_use"
	ReasonWrongOutputKind             ActionReason = "wrong_output_kind"
	ReasonRemovedFromManifest         ActionReason = "removed_from_manifest"
	ReasonAlreadyCurrent              ActionReason = "already_current"
	ReasonStateStale                  ActionReason = "state_stale"
	ReasonFileModeChanged             ActionReason = "file_mode_changed"
	ReasonMissingLock                 ActionReason = "missing_lock"
	ReasonStaleLock                   ActionReason = "stale_lock"
	ReasonUnexpectedLockSubject       ActionReason = "unexpected_lock_subject"
	ReasonAggregateLockBlocked        ActionReason = "aggregate_lock_blocked"
	ReasonAggregateSiblingBlocked     ActionReason = "aggregate_sibling_blocked"
	ReasonMissingLiveObservation      ActionReason = "missing_live_observation"
	ReasonEffectiveStateConflict      ActionReason = "effective_state_conflict"
	ReasonEffectiveStateUnobserved    ActionReason = "effective_state_unobserved"
	ReasonProviderVersionUnobserved   ActionReason = "provider_version_unobserved"
	ReasonProviderVersionIncompatible ActionReason = "provider_version_incompatible"
	ReasonProviderCodecMismatch       ActionReason = "provider_codec_mismatch"
	ReasonHostPrerequisiteUnqualified ActionReason = "host_prerequisite_unqualified"
	ReasonUnmanagedOutputExists       ActionReason = "unmanaged_output_exists"
	ReasonManagedExisting             ActionReason = "managed_existing"
	ReasonDestinationConflict         ActionReason = "destination_conflict"
	ReasonInvalidDesiredState         ActionReason = "invalid_desired_output"
	ReasonOwnershipObservationMissing ActionReason = "ownership_observation_missing"
	ReasonOwnershipClaimMissing       ActionReason = "ownership_claim_missing"
	ReasonOwnershipConflict           ActionReason = "ownership_conflict"
	ReasonOwnershipReserved           ActionReason = "ownership_reserved"
	ReasonOwnershipStateConflict      ActionReason = "ownership_state_conflict"
)

func validateActionReason(reason ActionReason) error {
	switch reason {
	case ReasonMissingOutput,
		ReasonContentChanged,
		ReasonDriftedOutput,
		ReasonHookAssetInUse,
		ReasonWrongOutputKind,
		ReasonRemovedFromManifest,
		ReasonAlreadyCurrent,
		ReasonStateStale,
		ReasonFileModeChanged,
		ReasonMissingLock,
		ReasonStaleLock,
		ReasonUnexpectedLockSubject,
		ReasonAggregateLockBlocked,
		ReasonAggregateSiblingBlocked,
		ReasonMissingLiveObservation,
		ReasonEffectiveStateConflict,
		ReasonEffectiveStateUnobserved,
		ReasonProviderVersionUnobserved,
		ReasonProviderVersionIncompatible,
		ReasonProviderCodecMismatch,
		ReasonHostPrerequisiteUnqualified,
		ReasonUnmanagedOutputExists,
		ReasonManagedExisting,
		ReasonDestinationConflict,
		ReasonInvalidDesiredState,
		ReasonOwnershipObservationMissing,
		ReasonOwnershipClaimMissing,
		ReasonOwnershipConflict,
		ReasonOwnershipReserved,
		ReasonOwnershipStateConflict:
		return nil
	default:
		return fmt.Errorf("action reason %q is unsupported", reason)
	}
}
