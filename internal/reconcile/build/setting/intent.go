package setting

import (
	"fmt"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
)

// Edits keeps the observed projections and the ancestor retirements of one
// batch together. A blocked ancestor prevents settlement of the entire edit.
type Edits struct {
	live     map[aggregate.ProjectionAddress]aggregate.ProjectionState
	retiring map[output.KeyPath]struct{}
	replace  bool
}

func (batch Batch) Edits(before aggregate.Snapshot, replace bool) Edits {
	edits := Edits{live: make(map[aggregate.ProjectionAddress]aggregate.ProjectionState), replace: replace}
	for _, state := range before.States() {
		edits.live[state.Contract().Address()] = state
	}
	if _, native := aggregate.AgentConfigSyntaxForCodec(batch.Decision.CodecContractID()); !native {
		return edits
	}
	edits.retiring = make(map[output.KeyPath]struct{})
	for _, group := range batch.Groups {
		if len(group.Desired) == 0 && len(group.Previous) != 0 && len(group.Blocked) == 0 {
			edits.retiring[group.Contract.Address().KeyPath()] = struct{}{}
		}
	}
	return edits
}

// Propose determines the operation before asking the encoder to reconcile
// individual handlers or compare two interpretations of a retained entry.
func (edits Edits) Propose(group Group) (Projection, aggregate.ProjectionIntent, error) {
	current := edits.live[group.Contract.Address()]
	desired, err := Contributions(group.Desired)
	if err != nil {
		return Projection{}, aggregate.ProjectionIntent{}, err
	}
	projection := group.InitialProjection(desired, current)
	if projection.Kind == reconcile.AggregateBlocked {
		return projection, aggregate.ProjectionIntent{}, nil
	}

	if ancestor, obstructed := current.BlockedBy(); obstructed {
		if _, retiring := edits.retiring[ancestor]; !retiring {
			reason := reconcile.ReasonUnmanagedOutputExists
			if len(group.Previous) != 0 {
				reason = reconcile.ReasonDriftedOutput
			}
			detail := fmt.Sprintf("native key is obstructed by occupied ancestor %q", ancestor)
			return Block(projection, reason, detail), aggregate.ProjectionIntent{}, nil
		}
	}
	if _, upgrade := projection.AlternateView(); upgrade {
		return projection, aggregate.ProjectionIntent{}, nil
	}
	if len(group.Previous) != 0 && !edits.replace {
		_, native := aggregate.AgentConfigSyntaxForCodec(group.Contract.CodecContractID())
		retire := len(group.Relocating) == 0 && desired == nil && (current.Absent() || current.EmptyHookContainer())
		if !current.Present() && (!native || desired != nil) && !retire {
			return Block(projection, reconcile.ReasonMissingOutput, "managed aggregate projection is missing"), aggregate.ProjectionIntent{}, nil
		}
		if retire {
			projection.AbsentSubjects = make(map[topology.SubjectID]struct{})
			for _, row := range group.Previous {
				projection.AbsentSubjects[row.Subject()] = struct{}{}
			}
			if !native {
				intent, err := aggregate.NewAbsentProjectionRetirement(current)
				return projection, intent, err
			}
		}
	}
	intent, err := aggregate.NewProjectionIntent(current, desired)
	return projection, intent, err
}

// AlternateView requests the other interpretation for an in-place upgrade.
func (p Projection) AlternateView() (aggregate.ProjectionContract, bool) {
	if len(p.Previous) != 1 || p.Desired == nil {
		return aggregate.ProjectionContract{}, false
	}
	previous, desired := p.Previous[0].Contribution().Contract(), p.Desired.Contract()
	if !aggregate.IsPiMCPUpgrade(previous, desired) {
		return aggregate.ProjectionContract{}, false
	}
	if p.Contract.Equal(previous) {
		return desired, true
	}
	return previous, true
}

// RetainEquivalent admits a State-only upgrade of the same subject. Neither
// interpretation may stand in for the other.
func (p Projection) RetainEquivalent(view aggregate.ProjectionState, failure string) (Projection, aggregate.ProjectionIntent, error) {
	other, upgrade := p.AlternateView()
	if !upgrade || failure == "" && !other.Equal(view.Contract()) {
		return Projection{}, aggregate.ProjectionIntent{}, fmt.Errorf("unexpected alternate projection")
	}
	previous := p.Previous[0]
	desired := p.Desired.Contributions()
	if len(desired) != 1 || desired[0].SubjectID() != previous.Subject() {
		return Projection{}, aggregate.ProjectionIntent{}, fmt.Errorf("Pi MCP upgrade must retain the managed subject")
	}
	if failure != "" {
		return Block(p, reconcile.ReasonDriftedOutput, "cannot verify this entry in both Pi MCP formats; restore its previous value: "+failure), aggregate.ProjectionIntent{}, nil
	}
	prior, next := previous.Contribution(), desired[0].Contribution()
	old, current := view, p.Before
	if p.Contract.Equal(prior.Contract()) {
		old, current = current, old
	}
	if !old.Present() || old.CanonicalProjection() != prior.CanonicalContribution() {
		return Block(p, reconcile.ReasonDriftedOutput, "existing Pi MCP entry differs from the prior management record; restore the previously managed entry before upgrading"), aggregate.ProjectionIntent{}, nil
	}
	if !current.Present() || current.DeclaredProjection() != next.CanonicalContribution() {
		return Block(p, reconcile.ReasonInvalidDesiredState, "keep the previous Pi MCP command, args and environment references; update them separately after the management upgrade"), aggregate.ProjectionIntent{}, nil
	}
	intent, err := aggregate.NewPiMCPRetention(p.Before)
	return p, intent, err
}

// HandlerRemainder identifies an exact subset of previous handlers that could
// explain the live container. Its canonical value must still match the image.
func (group Group) HandlerRemainder(previous aggregate.ContributionSet, observed aggregate.ContributionOccupancySet) (*aggregate.ContributionSet, map[topology.SubjectID]struct{}, error) {
	retained := make(map[topology.SubjectID]struct{})
	for _, item := range group.Desired {
		retained[item.SubjectID()] = struct{}{}
	}
	var present []aggregate.SubjectContribution
	absent := make(map[topology.SubjectID]struct{})
	for _, item := range previous.Contributions() {
		subject := item.SubjectID()
		occupancy, _ := observed.State(subject)
		switch occupancy {
		case aggregate.ContributionPresent:
			present = append(present, item)
		case aggregate.ContributionAbsent:
			_, stillDesired := retained[subject]
			_, moving := group.Relocating[subject]
			if stillDesired || moving {
				return nil, nil, nil
			}
			absent[subject] = struct{}{}
		default:
			return nil, nil, nil
		}
	}
	if len(absent) == 0 || len(present) == 0 {
		return nil, nil, nil
	}
	remainder, err := Contributions(present)
	return remainder, absent, err
}
