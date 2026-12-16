package apply

import (
	"context"
	"fmt"
	"slices"

	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// A named handoff constrains the direction of the entire operation, not just
// which projections may change. Resolve it again on every planning pass.
type localHandoff struct {
	desired.ManagementSelection
	release bool
}

func PlanAdoption(ctx context.Context, manifest string, request desired.ManagementRequest) (*PreparedWrite, error) {
	return planHandoff(ctx, manifest, request, false)
}

func PlanRelease(ctx context.Context, manifest string, request desired.ManagementRequest) (*PreparedWrite, error) {
	return planHandoff(ctx, manifest, request, true)
}

func planHandoff(ctx context.Context, manifest string, request desired.ManagementRequest, release bool) (*PreparedWrite, error) {
	input, err := handoffInput(manifest, request, release)
	if err != nil {
		return nil, err
	}
	return PlanWrite(ctx, input)
}

func handoffInput(manifest string, request desired.ManagementRequest, release bool) (CommandInput, error) {
	selection, err := request.Resolve()
	if err != nil {
		return CommandInput{}, err
	}
	handoff := &localHandoff{ManagementSelection: selection, release: release}
	input := CommandInput{ManifestPath: manifest, loadSelected: declarationmanifest.LoadHandoffPolicy, handoff: handoff, ManageUnmanagedMatches: !release}
	input.NamedSelection.resources = selection.Resources
	if !selection.Key.IsRoot() {
		input.NamedSelection.keys = []output.KeyPath{selection.Key}
	}
	for _, consumer := range selection.Targets {
		input.TargetValues = append(input.TargetValues, string(consumer))
	}
	return input, nil
}

func (h localHandoff) kind() entity.Kind { return h.Resources[0].Kind() }

func (h localHandoff) names(id entity.ID) bool {
	_, ok := slices.BinarySearchFunc(h.Resources, id, entity.Compare)
	return ok
}

func (h localHandoff) includes(id entity.ID, scope target.Scope, consumer target.Target) bool {
	return h.names(id) && (h.Scope == "" || h.Scope == scope) && (len(h.Targets) == 0 || slices.Contains(h.Targets, consumer))
}

func ambiguousPlacement(id entity.ID) error {
	return fmt.Errorf("multiple placements for %q; narrow with --target or --scope", id)
}

func (h *localHandoff) releaseOnly() bool { return h != nil && h.release }

func (h *localHandoff) declarations(manifest, lockfile string) []string {
	if h.releaseOnly() {
		return []string{manifest}
	}
	return []string{manifest, lockfile}
}

func requireAdoption(assessment readiness.Assessment, selected reconcile.SelectedProjections) error {
	result := assessment.Reconciliation
	refusal := fmt.Errorf("adoption requires an existing match without other reconciliation; use ordinary apply")

	if result.HasErrors() || len(result.NativeNarrowings()) != 0 || len(result.Relations()) != 0 || len(result.RelationOrders()) != 0 || len(result.CarrierAdoptions()) != 0 || len(result.CarrierAbsences()) != 0 || len(result.Delegates()) != 0 || len(assessment.SequenceEdits) != 0 || len(assessment.MCPProviders) != 0 {
		return refusal
	}
	for _, doc := range result.Aggregates() {
		if doc.MutatesHost() {
			return refusal
		}
	}
	decisions := result.Decisions()
	remaining := len(selected.Subjects())
	for _, decision := range decisions {
		if !selected.Includes(decision.Subject()) {
			// A retained hook in the same host projection is context only.
			if part, ok := decision.Aggregate(); ok && part.IsNoOp() {
				if _, hook := aggregate.HookPlacementForCodec(part.Contract().CodecContractID()); hook {
					continue
				}
			}
			return refusal
		}
		remaining--
		if decision.IsNoOp() {
			continue
		}
		if part, ok := decision.Aggregate(); ok && part.Kind() == reconcile.AggregateRecord && part.Reason() == reconcile.ReasonManagedExisting {
			continue
		}
		if path, ok := decision.ManagedPath(); ok && path.Kind() == reconcile.ManagedPathRecord && len(path.MoveSources()) == 0 {
			if path.Reason() == reconcile.ReasonManagedExisting {
				continue
			}
			if script, ok := path.Script(); ok && len(script.Accepted) > 0 && path.RecordsScriptWork() {
				continue
			}
		}
		return fmt.Errorf("%q: %w", decision.Subject(), refusal)
	}
	if remaining != 0 {
		return refusal
	}
	return nil
}
