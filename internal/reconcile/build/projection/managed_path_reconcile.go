package projection

import (
	"fmt"
	"os"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func reconcileUnmanagedPath(
	input reconcile.ManagedPathDecisionInput,
	current observe.ManagedPathEvidence,
	manageUnmanagedMatches bool,
	excluded []target.Target,
) managedPathDecision {
	if !current.Exists() {
		return newManagedPathCreate(input, reconcile.ReasonMissingOutput)
	}
	if len(input.MoveSources) != 0 {
		return newManagedPathBlocked(input, reconcile.ReasonUnmanagedOutputExists, "a move requires a vacant destination; --manage-existing cannot adopt it")
	}
	if current.Matches(input.DesiredHash) {
		if len(excluded) != 0 {
			input.RequiresExplicitAdoption = true
			return newManagedPathBlocked(input, reconcile.ReasonUnmanagedOutputExists, fmt.Sprintf(
				"excluded targets %v can install at %q; this path requires explicit adoption, not --manage-existing",
				excluded, input.Destination,
			))
		}
		if manageUnmanagedMatches {
			return newManagedPathRecord(input, reconcile.ReasonManagedExisting, "")
		}
	}
	return newManagedPathBlocked(input, reconcile.ReasonUnmanagedOutputExists, "destination exists but is not recorded as managed")
}

func reconcileManagedPathDesired(
	input reconcile.ManagedPathDecisionInput,
	current observe.ManagedPathEvidence,
	state durable.ManagedPathState,
	evidence map[managedPathEvidenceKey]observe.ManagedPathEvidence,
) managedPathDecision {
	if state.Scope() != input.Scope || state.Destination() != input.Destination {
		previousEvidence, observed := evidence[managedPathEvidenceKey{
			subject:     state.Subject(),
			destination: state.Destination(),
		}]
		if !observed {
			return newManagedPathBlocked(input, reconcile.ReasonMissingLiveObservation, "fresh evidence for the previous managed destination is required")
		}
		if kind := previousEvidence.WrongKind(); kind != "" {
			return newManagedPathBlocked(input, reconcile.ReasonWrongOutputKind, "unexpected "+kind+" at previous destination; contents not inspected")
		}
		retirePrevious := !previousEvidence.Exists() && (aggregate.IsAgentConfigDocumentSubject(input.Subject) || state.IsHookAsset())
		if !retirePrevious && !state.RetainsInstallation() && !previousEvidence.MatchesBaseline(state.ContentHash()) {
			return newManagedPathBlocked(input, reconcile.ReasonDriftedOutput, baselineMismatch(state))
		}
		if current.Exists() {
			return newManagedPathBlocked(input, reconcile.ReasonUnmanagedOutputExists, "replacement destination already exists")
		}
		if retirePrevious {
			input.RetiresAbsentPrevious = true
			return newManagedPathReplace(input, reconcile.ReasonContentChanged, "previous managed destination is absent")
		}
		input.PreviousObservation = previousEvidence
		if state.RetainsInstallation() {
			return newManagedPathReplace(input, reconcile.ReasonContentChanged, "leave previous script in place for released hooks")
		}
		return newManagedPathReplace(input, reconcile.ReasonContentChanged, "managed destination changed")
	}

	if kind := current.WrongKind(); kind != "" {
		return newManagedPathBlocked(input, reconcile.ReasonWrongOutputKind, "unexpected "+kind+" at destination; contents not inspected")
	}
	if !current.Exists() {
		return newManagedPathCreate(input, reconcile.ReasonMissingOutput)
	}
	if input.PlacementMode != realization.PathProjectionCopy {
		return newManagedPathReplace(
			input,
			reconcile.ReasonContentChanged,
			"current path kind cannot satisfy the desired placement mode",
		)
	}
	matchesBaseline := current.MatchesBaseline(state.ContentHash())
	matchesDesired := current.Matches(input.DesiredHash)
	if current.VerifiedMembers(state.ContentHash()).Known() {
		input.PreviousObservation = current
		// An extra can already contain the bytes of a newly shipped file.
		// Compare releases so that its previous permissions are not adopted.
		matchesDesired = current.InstalledBaseline(state.ContentHash()) == input.DesiredHash
	}
	id, _ := topologyprojection.EntityID(input.Subject)
	membershipChange := !state.IsHookAsset() && !sameManagedPathConsumers(state.ConsumerTargets(), input.ConsumerTargets)
	requiresBaseline := len(input.MoveSources) != 0 || membershipChange && realization.HasDirectPathUses(id)
	if !matchesBaseline && (!matchesDesired || requiresBaseline) {
		return newManagedPathBlocked(input, reconcile.ReasonDriftedOutput, baselineMismatch(state))
	}
	if !matchesDesired {
		return newManagedPathReplace(input, reconcile.ReasonContentChanged, "")
	}
	if !matchesBaseline ||
		state.PermissionPolicy() != input.PermissionPolicy ||
		(state.PermissionPolicy() == realization.PathPermissionsExact && state.FileMode() != input.DesiredFileMode) ||
		membershipChange {
		return newManagedPathRecord(input, reconcile.ReasonStateStale, "")
	}
	if current.VerifiedMembers(state.ContentHash()).Known() {
		// A no-op depends on the shipped contents, not the presence of unrelated entries.
		input.LiveHash = input.DesiredHash
		input.PreviousObservation = observe.ManagedPathEvidence{}
	}
	return newManagedPathNoOp(input, reconcile.ReasonAlreadyCurrent)
}

func managedFilePublishMode(executable bool) os.FileMode {
	if executable {
		return 0o700
	}
	return 0o600
}

func managedFileDesiredMode(
	policy realization.PathPermissionPolicy,
	realizationMode os.FileMode,
	executable bool,
) os.FileMode {
	if policy == realization.PathPermissionsExact {
		return realizationMode
	}
	return managedFilePublishMode(executable)
}
