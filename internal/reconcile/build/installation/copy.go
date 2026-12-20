package installation

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
)

// Decide preserves the assessed inputs for the final, checked path decision.
func Decide(input reconcile.ManagedPathDecisionInput, kind reconcile.ManagedPathDecisionKind, reason reconcile.ActionReason, detail string) reconcile.ManagedPathDecisionInput {
	input.Kind, input.Reason, input.Detail = kind, reason, detail
	if kind == reconcile.ManagedPathBlocked {
		input.RetiresAbsentPrevious = false
	}
	return input
}

type MembershipChange uint8

const (
	Unchanged MembershipChange = iota
	RecordMembership
	VerifyBaseline
)

// Copy compares one requested installation with its current and previous sites.
// Missing evidence is distinct from an observed vacancy.
type Copy struct {
	Facts                 reconcile.ManagedPathDecisionInput
	Current, PreviousSite observe.ManagedPathEvidence
	Excluded              []target.Target
	ManageExisting        bool
	Replace               bool
	RetireAbsentPrevious  bool
	Membership            MembershipChange
}

// AtSite binds the comparison to one observed installation. Inventory uses
// the recorded installed hash rather than inferring a release from the lock.
func (copy *Copy) AtSite(verified observe.ExactSupplyObservation, inventory bool) {
	facts, current := &copy.Facts, copy.Current
	lockedHash := facts.DesiredHash
	if inventory {
		if facts.Previous != nil && facts.Previous.ContentHash().IsInstalled() {
			facts.DesiredHash = facts.Previous.ContentHash()
		}
	} else {
		if hash := verified.InstalledHash(); hash != "" {
			facts.DesiredHash = hash
		}
		facts.DesiredMembers = verified.TreeMembers()
	}
	facts.LiveHash = current.ContentHash()
	if facts.DesiredHash.IsInstalled() {
		facts.LiveHash = current.InstalledHash()
	} else if current.Matches(facts.DesiredHash) {
		facts.LiveHash = facts.DesiredHash
	}
	if !inventory {
		copy.Current = current.WithVerifiedSource(lockedHash, facts.DesiredHash)
	}
	if facts.ContentKind == realization.PathProjectionFile {
		facts.LiveFileMode = current.FileMode()
	}
}

func (copy Copy) Assess() reconcile.ManagedPathDecisionInput {
	facts, current := copy.Facts, copy.Current
	if current.Subject().IsZero() {
		return Decide(facts, reconcile.ManagedPathBlocked, reconcile.ReasonMissingLiveObservation, "fresh path evidence is required")
	}
	state := facts.Previous
	if copy.Replace {
		switch {
		case state == nil || state.Subject() != facts.Subject || state.Scope() != facts.Scope || state.Destination() != facts.Destination:
			return Decide(facts, reconcile.ManagedPathBlocked, reconcile.ReasonOwnershipStateConflict, "replacement requires an owned file at the same recorded placement")
		case facts.ContentKind != realization.PathProjectionFile || state.ContentKind() != facts.ContentKind || facts.PlacementMode != realization.PathProjectionCopy:
			return Decide(facts, reconcile.ManagedPathBlocked, reconcile.ReasonWrongOutputKind, "selected placement does not admit whole-file replacement")
		}
	}
	if state == nil {
		return unmanaged(facts, current, copy.ManageExisting, copy.Excluded)
	}
	decision := copy.managed(facts, current, *state)
	if copy.Replace && decision.Kind == reconcile.ManagedPathBlocked && decision.Reason == reconcile.ReasonDriftedOutput && current.Exists() && current.WrongKind() == "" && facts.LiveHash != "" {
		return Decide(facts, reconcile.ManagedPathReplace, reconcile.ReasonContentChanged, "replace the observed contents of this managed file")
	}
	return decision
}

func unmanaged(
	input reconcile.ManagedPathDecisionInput,
	current observe.ManagedPathEvidence,
	manageUnmanagedMatches bool,
	excluded []target.Target,
) reconcile.ManagedPathDecisionInput {
	if !current.Exists() {
		return Decide(input, reconcile.ManagedPathCreate, reconcile.ReasonMissingOutput, "")
	}
	if len(input.MoveSources) != 0 {
		return Decide(input, reconcile.ManagedPathBlocked, reconcile.ReasonUnmanagedOutputExists, "a move requires a vacant destination; --manage-existing cannot adopt it")
	}
	if current.Matches(input.DesiredHash) {
		if len(excluded) != 0 {
			input.RequiresExplicitAdoption = true
			return Decide(input, reconcile.ManagedPathBlocked, reconcile.ReasonUnmanagedOutputExists, fmt.Sprintf(
				"excluded targets %v can install at %q; this path requires explicit adoption, not --manage-existing",
				excluded, input.Destination,
			))
		}
		if manageUnmanagedMatches {
			return Decide(input, reconcile.ManagedPathRecord, reconcile.ReasonManagedExisting, "")
		}
	}
	return Decide(input, reconcile.ManagedPathBlocked, reconcile.ReasonUnmanagedOutputExists, "destination exists but is not recorded as managed")
}

func (copy Copy) managed(
	input reconcile.ManagedPathDecisionInput,
	current observe.ManagedPathEvidence,
	state durable.ManagedPathState,
) reconcile.ManagedPathDecisionInput {
	if state.Scope() != input.Scope || state.Destination() != input.Destination {
		previousEvidence := copy.PreviousSite
		if previousEvidence.Subject().IsZero() {
			return Decide(input, reconcile.ManagedPathBlocked, reconcile.ReasonMissingLiveObservation, "fresh evidence for the previous managed destination is required")
		}
		if kind := previousEvidence.WrongKind(); kind != "" {
			return Decide(input, reconcile.ManagedPathBlocked, reconcile.ReasonWrongOutputKind, "unexpected "+kind+" at previous destination; contents not inspected")
		}
		retirePrevious := !previousEvidence.Exists() && copy.RetireAbsentPrevious
		if !retirePrevious && !state.RetainsInstallation() && !previousEvidence.MatchesBaseline(state.ContentHash()) {
			return Decide(input, reconcile.ManagedPathBlocked, reconcile.ReasonDriftedOutput, baselineMismatch(state))
		}
		if current.Exists() {
			return Decide(input, reconcile.ManagedPathBlocked, reconcile.ReasonUnmanagedOutputExists, "replacement destination already exists")
		}
		if retirePrevious {
			input.RetiresAbsentPrevious = true
			return Decide(input, reconcile.ManagedPathReplace, reconcile.ReasonContentChanged, "previous managed destination is absent")
		}
		input.PreviousObservation = previousEvidence
		if state.RetainsInstallation() {
			return Decide(input, reconcile.ManagedPathReplace, reconcile.ReasonContentChanged, "leave previous script in place for released hooks")
		}
		return Decide(input, reconcile.ManagedPathReplace, reconcile.ReasonContentChanged, "managed destination changed")
	}

	if kind := current.WrongKind(); kind != "" {
		return Decide(input, reconcile.ManagedPathBlocked, reconcile.ReasonWrongOutputKind, "unexpected "+kind+" at destination; contents not inspected")
	}
	if !current.Exists() {
		return Decide(input, reconcile.ManagedPathCreate, reconcile.ReasonMissingOutput, "")
	}
	if input.PlacementMode != realization.PathProjectionCopy {
		return Decide(
			input, reconcile.ManagedPathReplace,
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
	membershipChange := copy.Membership != Unchanged
	requiresBaseline := len(input.MoveSources) != 0 || copy.Membership == VerifyBaseline
	if !matchesBaseline && (!matchesDesired || requiresBaseline) {
		return Decide(input, reconcile.ManagedPathBlocked, reconcile.ReasonDriftedOutput, baselineMismatch(state))
	}
	if !matchesDesired {
		return Decide(input, reconcile.ManagedPathReplace, reconcile.ReasonContentChanged, "")
	}
	if !matchesBaseline ||
		state.PermissionPolicy() != input.PermissionPolicy ||
		(state.PermissionPolicy() == realization.PathPermissionsExact && state.FileMode() != input.DesiredFileMode) ||
		membershipChange {
		return Decide(input, reconcile.ManagedPathRecord, reconcile.ReasonStateStale, "")
	}
	if current.VerifiedMembers(state.ContentHash()).Known() {
		// A no-op depends on the shipped contents, not the presence of unrelated entries.
		input.LiveHash = input.DesiredHash
		input.PreviousObservation = observe.ManagedPathEvidence{}
	}
	return Decide(input, reconcile.ManagedPathNoOp, reconcile.ReasonAlreadyCurrent, "")
}

// RecordedSite retains the observed baseline evidence even when the
// withdrawal ends up blocked or leaves consumers at this address.
func RecordedSite(state durable.ManagedPathState, current observe.ManagedPathEvidence, consumers []target.Target) reconcile.ManagedPathDecisionInput {
	subject := state.Subject()
	facts := reconcile.ManagedPathDecisionInput{
		Subject: subject, ConsumerTargets: consumers, Scope: state.Scope(),
		Destination: state.Destination(), DesiredHash: state.ContentHash(),
		DesiredMembers: state.TreeMembers(), ContentKind: state.ContentKind(),
		PermissionPolicy: state.PermissionPolicy(), DesiredFileMode: state.FileMode(),
		Previous: &state,
	}
	facts.LiveHash = current.ContentHash()
	if current.MatchesBaseline(state.ContentHash()) {
		facts.LiveHash = state.ContentHash()
		facts.PreviousObservation = current
		if realization.IsInstalledContentSubject(subject) && current.InstalledHash() != "" {
			facts.LiveHash = current.InstalledHash()
			if !state.ContentHash().IsInstalled() {
				facts.DesiredHash = current.InstalledBaseline(state.ContentHash())
				facts.DesiredMembers = current.VerifiedMembers(state.ContentHash())
			}
		}
	}
	if facts.ContentKind == realization.PathProjectionFile {
		facts.LiveFileMode = current.FileMode()
	}

	return facts
}

type Disposition uint8

const (
	Remove Disposition = iota + 1
	Keep
	UpdateMembership
	Handoff
)

// Withdrawal compares a recorded installation with the observed site.
// A hold prevents deletion, not retirement of an already absent installation.
type Withdrawal struct {
	Facts        reconcile.ManagedPathDecisionInput
	Current      observe.ManagedPathEvidence
	RetireAbsent reconcile.ActionReason
	Hold         control.Finding
	Disposition  Disposition
}

func (w Withdrawal) Assess() reconcile.ManagedPathDecisionInput {
	facts, current := w.Facts, w.Current
	state := facts.Previous
	switch {
	case state == nil:
		return Decide(facts, reconcile.ManagedPathBlocked, reconcile.ReasonOwnershipStateConflict, "withdrawal requires a recorded installation")
	case current.Subject().IsZero():
		return Decide(facts, reconcile.ManagedPathBlocked, reconcile.ReasonMissingLiveObservation, "fresh path evidence is required for managed removal")
	case current.WrongKind() != "":
		return Decide(facts, reconcile.ManagedPathBlocked, reconcile.ReasonWrongOutputKind, "unexpected "+current.WrongKind()+" at destination; contents not inspected")
	case !current.Exists() && w.RetireAbsent != "" && (w.Disposition == Remove || w.Disposition == Handoff):
		facts.ConsumerTargets = nil
		facts.DesiredHash, facts.DesiredFileMode = "", 0
		facts.DesiredMembers = artifact.TreeMembers{}
		return Decide(facts, reconcile.ManagedPathRetireAbsent, w.RetireAbsent, "")
	case !current.Exists():
		return Decide(facts, reconcile.ManagedPathBlocked, reconcile.ReasonMissingOutput, "managed output is missing")
	case w.Hold.Reason != "":
		return Decide(facts, reconcile.ManagedPathBlocked, w.Hold.Reason, w.Hold.Detail)
	case w.Disposition == Handoff:
		facts.PreviousObservation = current
		if current.InstalledHash() != "" {
			facts.LiveHash = current.InstalledHash()
		}
		return Decide(facts, reconcile.ManagedPathHandoff, reconcile.ReasonRemovedFromManifest, "leave installed script for released hooks")
	case !current.MatchesBaseline(state.ContentHash()):
		return Decide(facts, reconcile.ManagedPathBlocked, reconcile.ReasonDriftedOutput, baselineMismatch(*state))
	case w.Disposition == Keep:
		return Decide(facts, reconcile.ManagedPathNoOp, reconcile.ReasonAlreadyCurrent, "")
	case w.Disposition == UpdateMembership:
		return Decide(facts, reconcile.ManagedPathRecord, reconcile.ReasonStateStale, "selected consumer removed from shared ownership")
	case w.Disposition == Remove:
		return Decide(facts, reconcile.ManagedPathRemove, reconcile.ReasonRemovedFromManifest, "")
	default:
		return Decide(facts, reconcile.ManagedPathBlocked, reconcile.ReasonOwnershipStateConflict, "missing disposition for the recorded installation")
	}
}

func baselineMismatch(state durable.ManagedPathState) string {
	if state.ContentKind() == realization.PathProjectionDirectory && !state.ContentHash().IsInstalled() {
		return fmt.Sprintf("cannot verify the previous skill tree against legacy baseline %s; run daem migrate metadata --baseline-tree <original-directory> --dry-run", state.ContentHash())
	}
	if state.ContentKind() == realization.PathProjectionDirectory && !state.TreeMembers().Known() {
		return "cannot verify the previous skill contents from the recorded digest; run daem migrate metadata --baseline-tree <original-directory> --dry-run"
	}
	return "managed output content differs from statefile baseline"
}
