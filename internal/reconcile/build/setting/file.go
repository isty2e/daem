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
	Membership, Source control.Finding
}

// Files settles ownership changes before ordinary key planning. Supply the
// selected files and mode plan from the same declarations and target scope.
// Inventory and explicit replacement have no mode changes.
func (c Control) Files(files []File, plan ModePlan) (Control, []reconcile.ManagedPathDecisionInput, error) {
	c, err := c.resolveModes(plan)
	if err != nil {
		return Control{}, nil, err
	}
	decisions := make([]reconcile.ManagedPathDecisionInput, 0, len(files))
	for _, file := range files {
		facts := file.Installation.Facts
		if !aggregate.IsAgentConfigDocumentSubject(facts.Subject) {
			return Control{}, nil, fmt.Errorf("configuration file requires a document subject")
		}
		if !file.Inventory && c.Incorporated(facts.Subject) {
			continue
		}
		decision, err := c.assessFile(file)
		if err != nil {
			return Control{}, nil, err
		}
		finding := c.fileControl(decision, file.Inventory)
		if finding.Covered && file.Inventory && file.Origin == DeclaredFile && facts.Previous == nil && file.Membership.Reason == "" && !file.Collision {
			continue
		}
		if finding.Overrides(decision.Reason) {
			decision = installation.Decide(decision, reconcile.ManagedPathBlocked, finding.Reason, finding.Detail)
		}
		if change := c.changes[facts.Subject]; change != nil && change.widening && change.block.Reason == "" {
			switch decision.Kind {
			case reconcile.ManagedPathBlocked:
				change.block = Finding{Reason: decision.Reason, Detail: decision.Detail}
			case reconcile.ManagedPathRecord:
			default:
				return Control{}, nil, fmt.Errorf("whole adoption can only record existing content")
			}
		}
		decisions = append(decisions, decision)
	}
	return c, decisions, nil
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
		withdrawal := installation.Withdrawal{Facts: facts, Current: request.Current, Disposition: installation.Remove, RetireAbsent: departure.retirement}
		return withdrawal.Assess(), nil
	case DeclaredFile:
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
			if change.block.Reason != "" {
				return blocked(change.block.Reason, change.block.Detail)
			}
			if request.Replace || facts.Previous != nil || request.Current.Subject().IsZero() {
				return reconcile.ManagedPathDecisionInput{}, fmt.Errorf("whole adoption requires an observed file without prior whole ownership")
			}
			if !request.Current.Exists() {
				return blocked(reconcile.ReasonDriftedOutput, "native whole adoption requires an existing document; it cannot create a replacement")
			}
		}
		request.RetireAbsentPrevious = true
		return request.Assess(), nil
	default:
		return reconcile.ManagedPathDecisionInput{}, fmt.Errorf("missing configuration file origin")
	}
}

func (c Control) fileControl(input reconcile.ManagedPathDecisionInput, inventory bool) Finding {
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
		return c.Plan(subject, document, output.WholePathFootprint(), input.Kind != reconcile.ManagedPathNoOp)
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
