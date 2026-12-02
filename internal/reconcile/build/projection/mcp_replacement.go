package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// BuildMCPReplacementDecisions admits a selected server's installed bindings,
// never an unowned entry, a backend transition, or a companion command.
// Expected and Desired cover the selection; States and Locked remain complete.
func BuildMCPReplacementDecisions(input AggregateInput, selection topologyprojection.MCPReplacementSelection) ([]reconcile.AggregateDecision, error) {
	if err := selection.Validate(); err != nil {
		return nil, err
	}
	if len(input.Expected) == 0 || len(input.Expected) != len(input.Desired) {
		return nil, fmt.Errorf("replacement requires the declared MCP bindings")
	}
	targets := selectedTargetSet(input.SelectedTargets)
	selected := make(map[topology.SubjectID]aggregate.ProjectionContract, len(input.Expected))
	for _, contract := range input.Expected {
		item, ok, err := contract.ManagedAggregateContribution()
		if err != nil {
			return nil, err
		}
		c := item.Contribution()
		id, nameOK := topologymcp.ServerID(contract.SubjectID())
		if !ok || !nameOK || id != selection.Declaration().Name() || contract.EntityID() != selection.Declaration() || !targets.Includes(c.Target()) || !topologymcp.IsProjectionFor(c.Target(), c.Scope(), contract.SubjectID()) || c.Contract().Cardinality() != aggregate.ContributionExclusive {
			return nil, fmt.Errorf("replacement contains an entry outside its selected MCP declaration")
		}
		if _, duplicate := selected[contract.SubjectID()]; duplicate {
			return nil, fmt.Errorf("duplicate selected MCP binding")
		}
		selected[contract.SubjectID()] = c.Contract()
	}
	for _, item := range input.Desired {
		if c, ok := selected[item.SubjectID()]; !ok || !c.Equal(item.Contribution().Contract()) {
			return nil, fmt.Errorf("replacement desired binding differs from its declared MCP placement")
		}
	}
	var states []durable.ManagedAggregateState
	for _, state := range input.States {
		prior := state.Contribution()
		if c, ok := selected[state.Subject()]; ok {
			if !c.Equal(prior.Contract()) {
				return nil, fmt.Errorf("MCP replacement cannot move a recorded binding or change its backend")
			}
			states = append(states, state)
			continue
		}
		if name, ok := topologymcp.ServerID(state.Subject()); ok && name == selection.Declaration().Name() && targets.Includes(prior.Target()) {
			return nil, fmt.Errorf("MCP replacement cannot retire a recorded binding")
		}
		for _, c := range selected {
			a, b := c.Address(), prior.Address()
			if a.Document().Scope() == b.Document().Scope() && a.Document().AggregateRoot() == b.Document().AggregateRoot() && a.Footprint().Overlaps(b.Footprint()) {
				return nil, fmt.Errorf("selected MCP entry overlaps another recorded subject")
			}
		}
	}
	if len(states) != len(selected) {
		return nil, fmt.Errorf("MCP replacement requires an installed binding at each selected address")
	}
	var locked []lock.LockedSubjectContract
	for _, c := range input.Locked.Subjects() {
		if c.EntityID() == selection.Declaration() {
			locked = append(locked, c)
		}
	}
	section, err := lock.NewLockedSection(locked, nil)
	if err != nil {
		return nil, err
	}
	input.Locked, input.States = section, states
	return buildAggregateDecisions(input, selection)
}
