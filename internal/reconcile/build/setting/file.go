package setting

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/reconcile/build/installation"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

type FileOrigin uint8

const (
	DeclaredFile FileOrigin = iota + 1
	LockedFileOnly
	RecordedFileOnly
)

// File is one selected whole-file request. The source and both live sites
// are bound before assessment, even when the request is part of a conversion.
type File struct {
	Origin             FileOrigin
	Installation       installation.Copy
	Inventory          bool
	Collision          bool
	PreviousUnselected bool
	ProtectInstalled   control.Finding
	Membership, Source control.Finding
	Exclusion          control.Finding
}

// Files omits only an incorporated transition or a covered inventory site.
// Every other selected file gets one checked outcome.
func (c Control) Files(files []File) ([]reconcile.ManagedPathDecisionInput, error) {
	decisions := make([]reconcile.ManagedPathDecisionInput, 0, len(files))
	for _, file := range files {
		request := file.Installation
		facts := request.Facts
		if !aggregate.IsAgentConfigDocumentSubject(facts.Subject) {
			return nil, fmt.Errorf("configuration file requires a document subject")
		}
		if !file.Inventory && c.Incorporated(facts.Subject) {
			continue
		}
		decision, err := c.assessFile(file)
		if err != nil {
			return nil, err
		}
		finding := c.fileControl(decision, file.Inventory, decision.Kind != reconcile.ManagedPathNoOp)
		if finding.Covered && file.Inventory && file.Origin == DeclaredFile && facts.Previous == nil && file.Membership.Reason == "" && !file.Collision && file.Exclusion.Reason == "" {
			continue
		}
		if finding.Overrides(decision.Reason) {
			decision = installation.Decide(decision, reconcile.ManagedPathBlocked, finding.Reason, finding.Detail)
		}
		decisions = append(decisions, decision)
	}
	return decisions, nil
}

func (c Control) assessFile(file File) (reconcile.ManagedPathDecisionInput, error) {
	request := file.Installation
	facts := request.Facts
	blocked := func(reason reconcile.ActionReason, detail string) (reconcile.ManagedPathDecisionInput, error) {
		return installation.Decide(facts, reconcile.ManagedPathBlocked, reason, detail), nil
	}
	switch file.Origin {
	case LockedFileOnly:
		return blocked(reconcile.ReasonUnexpectedLockSubject, "locked managed path projection is not declared by the manifest")
	case RecordedFileOnly:
		if request.Replace {
			return reconcile.ManagedPathDecisionInput{}, fmt.Errorf("selected replacement cannot retire or move the recorded placement %q", facts.Destination)
		}
		departure := c.departures[facts.Subject]
		if departure.block.Reason != "" {
			return blocked(departure.block.Reason, departure.block.Detail)
		}
		if file.Collision {
			return blocked(reconcile.ReasonDestinationConflict, "managed destination is claimed by another projection subject")
		}
		if file.Exclusion.Reason != "" {
			return blocked(file.Exclusion.Reason, file.Exclusion.Detail)
		}
		withdrawal := installation.Withdrawal{Facts: facts, Current: request.Current, Disposition: installation.Remove, RetireAbsent: departure.retirement, Hold: file.ProtectInstalled}
		return withdrawal.Assess(), nil
	case DeclaredFile:
		if file.Exclusion.Reason != "" {
			return blocked(file.Exclusion.Reason, file.Exclusion.Detail)
		}
		if file.Collision {
			return blocked(reconcile.ReasonDestinationConflict, "managed destination is owned by another projection subject")
		}
		if file.PreviousUnselected {
			return blocked(reconcile.ReasonOwnershipStateConflict, "moving this output also requires its recorded placement")
		}
		if file.Membership.Reason != "" {
			return blocked(file.Membership.Reason, file.Membership.Detail)
		}
		if file.Source.Reason != "" {
			return blocked(file.Source.Reason, file.Source.Detail)
		}
		if change := c.changes[facts.Subject]; change != nil && !file.Inventory {
			adoption := change.adoption
			if adoption == nil {
				if change.block.Reason == "" {
					return reconcile.ManagedPathDecisionInput{}, fmt.Errorf("missing ownership decision for %q", facts.Subject)
				}
				return blocked(change.block.Reason, change.block.Detail)
			}
			if request.Replace || facts.Previous != nil || adoption.Destination != facts.Destination || adoption.Scope != facts.Scope ||
				!slices.Equal(adoption.ConsumerTargets, facts.ConsumerTargets) || adoption.DesiredHash != facts.DesiredHash ||
				adoption.DesiredFileMode != facts.DesiredFileMode || adoption.LiveHash != request.Current.ContentHash() ||
				adoption.LiveFileMode != request.Current.FileMode() || adoption.PermissionPolicy != facts.PermissionPolicy {
				return reconcile.ManagedPathDecisionInput{}, fmt.Errorf("whole adoption disagrees with observed file or source")
			}
			return *adoption, nil
		}
		request.RetireAbsentPrevious = true
		return request.Assess(), nil
	default:
		return reconcile.ManagedPathDecisionInput{}, fmt.Errorf("missing configuration file origin")
	}
}

func (c Control) fileControl(input reconcile.ManagedPathDecisionInput, inventory, transition bool) Finding {
	check := func(subject topology.SubjectID, scope target.Scope, destination output.Destination, consumers []target.Target) Finding {
		if len(consumers) != 1 {
			return Finding{Reason: reconcile.ReasonOwnershipObservationMissing, Detail: "configuration file requires one target"}
		}
		document, err := aggregate.NewDocumentAddress(consumers[0], scope, destination)
		if err != nil {
			return Finding{Reason: reconcile.ReasonOwnershipObservationMissing, Detail: err.Error()}
		}
		if inventory {
			return c.Inspect(subject, document, output.WholePathFootprint())
		}
		return c.Plan(subject, document, output.WholePathFootprint(), transition)
	}

	if previous := input.Previous; previous != nil {
		finding := check(previous.Subject(), previous.Scope(), previous.Destination(), previous.ConsumerTargets())
		if finding.Reason != "" || previous.Scope() == input.Scope && previous.Destination() == input.Destination &&
			(len(input.ConsumerTargets) == 0 || slices.Equal(previous.ConsumerTargets(), input.ConsumerTargets)) {
			return finding
		}
	}
	return check(input.Subject, input.Scope, input.Destination, input.ConsumerTargets)
}
