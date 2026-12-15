package apply

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// A projection limits selection, not direction: ordinary apply would also
// create a missing value or reconcile an obsolete management record.
type settingHandoff struct {
	unit    desired.ManagementUnit
	subject topology.SubjectID
	release bool
}

func PlanSettingAdoption(ctx context.Context, manifest string, unit desired.ManagementUnit) (*PreparedWrite, error) {
	return planSettingHandoff(ctx, manifest, settingHandoff{unit: unit})
}

func PlanSettingRelease(ctx context.Context, manifest string, unit desired.ManagementUnit) (*PreparedWrite, error) {
	return planSettingHandoff(ctx, manifest, settingHandoff{unit: unit, release: true})
}

func planSettingHandoff(ctx context.Context, manifest string, handoff settingHandoff) (*PreparedWrite, error) {
	unit := handoff.unit
	var err error
	switch unit.Resource().Kind() {
	case entity.KindAgentConfig:
		if unit.Key().IsRoot() {
			return nil, fmt.Errorf("setting handoff requires one atomic configuration key")
		}
		handoff.subject, err = topologyprojection.AgentConfigKeySubject(unit.Resource(), unit.Target(), unit.Scope(), unit.Key())
	case entity.KindMCPServer:
		handoff.subject, err = topologymcp.ProjectionSubject(unit.Target(), unit.Scope(), unit.Resource().Name())
	default:
		return nil, fmt.Errorf("setting handoff requires an agent configuration key or MCP server")
	}
	if err != nil {
		return nil, err
	}
	selected, err := reconcile.NewSelectedProjections([]topology.SubjectID{handoff.subject})
	if err != nil {
		return nil, err
	}
	return PlanWrite(ctx, CommandInput{
		ManifestPath: manifest, TargetValues: []string{string(unit.Target())},
		loadSelected: declarationmanifest.LoadSettingPolicy, setting: &handoff,
		selectedProjections: selected, ManageUnmanagedMatches: !handoff.release,
	})
}

func (handoff *settingHandoff) releaseOnly() bool {
	return handoff != nil && handoff.release
}

func (handoff settingHandoff) requirePolicy(env desired.Environment, state durable.Snapshot) error {
	unit := handoff.unit
	excluded := env.Unmanaged().Resolve(unit, false) == desired.ManagementUnmanaged
	if handoff.release != excluded {
		if excluded {
			return fmt.Errorf("cannot adopt excluded setting %q", handoff.subject)
		}
		return fmt.Errorf("release requires an explicit exclusion for %q", handoff.subject)
	}
	if unit.Resource().Kind() != entity.KindAgentConfig {
		return nil
	}
	for _, config := range env.AgentConfigs() {
		if config.ID() == unit.Resource() && config.Target() == unit.Target() && config.Scope() == unit.Scope() && config.Ownership() != agentconfig.OwnershipKeys {
			return fmt.Errorf("cannot select a key of whole configuration %q", unit.Resource())
		}
	}
	for _, row := range state.ManagedPaths() {
		if id, ok := topologyprojection.EntityID(row.Subject()); ok && id == unit.Resource() && row.Scope() == unit.Scope() && slices.Contains(row.ConsumerTargets(), unit.Target()) {
			return fmt.Errorf("whole configuration %q is managed; use ordinary apply to change ownership", id)
		}
	}
	return nil
}

func (handoff settingHandoff) requireAdoption(assessment readiness.Assessment) error {
	result := assessment.Reconciliation
	decisions, documents := result.Decisions(), result.Aggregates()
	if result.HasErrors() || len(decisions) != 1 || len(documents) != 1 || documents[0].MutatesHost() ||
		len(result.NativeNarrowings()) != 0 || len(result.Relations()) != 0 || len(result.RelationOrders()) != 0 ||
		len(result.CarrierAdoptions()) != 0 || len(result.CarrierAbsences()) != 0 || len(result.Delegates()) != 0 ||
		len(assessment.SequenceEdits) != 0 || len(assessment.MCPProviders) != 0 {
		return fmt.Errorf("adopting %q requires an existing match without other reconciliation", handoff.subject)
	}
	part, ok := decisions[0].Aggregate()
	if !ok || part.Subject() != handoff.subject ||
		!(part.IsNoOp() && documents[0].IsNoOp() || part.Kind() == reconcile.AggregateRecord && part.Reason() == reconcile.ReasonManagedExisting) {
		return fmt.Errorf("setting %q is not an eligible match for adoption; use ordinary apply", handoff.subject)
	}
	return nil
}

func (handoff *settingHandoff) declarations(manifest, lockfile string) []string {
	if handoff.releaseOnly() {
		return []string{manifest}
	}
	return []string{manifest, lockfile}
}
