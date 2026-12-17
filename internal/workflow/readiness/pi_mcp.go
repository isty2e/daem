package readiness

import (
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	mcphost "github.com/isty2e/daem/internal/assurance/observe/mcp/effective/host"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
)

func (input assessmentPlanInput) selectsPiMCP(subject topology.SubjectID, contribution aggregate.ManagedContribution) bool {
	return input.selection.Includes(target.TargetPi) && input.selectedProjections.Includes(subject) && topologymcp.IsProjectionFor(target.TargetPi, contribution.Scope(), subject)
}

func validatePiMCPDestinations(workDir string, resolver liveobserve.DestinationResolver, input assessmentPlanInput) error {
	checked := make(map[aggregate.DocumentAddress]bool)
	validate := func(subject topology.SubjectID, contribution aggregate.ManagedContribution) error {
		document := contribution.Address().Document()
		if checked[document] || !input.selectsPiMCP(subject, contribution) {
			return nil
		}
		selectedPath, err := resolver(document.AggregateRoot())
		if err != nil {
			return err
		}
		checked[document] = true
		return mcphost.ValidatePiMCPDestination(document.Scope(), workDir, selectedPath)
	}
	for _, desired := range input.aggregateInputs.desired {
		if err := validate(desired.SubjectID(), desired.Contribution()); err != nil {
			return err
		}
	}
	for _, state := range input.aggregateInputs.states {
		if err := validate(state.Subject(), state.Contribution()); err != nil {
			return err
		}
	}
	return nil
}
