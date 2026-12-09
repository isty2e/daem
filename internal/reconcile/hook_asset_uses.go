package reconcile

import (
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// HookAssetUse is a managed hook's reference to a recorded asset path.
type HookAssetUse struct {
	Hook   topology.SubjectID
	Target target.Target
}

// HookAssetUses indexes references by recorded asset subject. An empty
// entry still identifies a recorded HookAsset, as distinct from other paths.
type HookAssetUses map[topology.SubjectID][]HookAssetUse

// Consumers returns the targets using that recorded path.
func (uses HookAssetUses) Consumers(asset topology.SubjectID) ([]target.Target, bool) {
	references, known := uses[asset]
	targets := make([]target.Target, 0, len(references))
	for _, reference := range references {
		targets = append(targets, reference.Target)
	}
	slices.Sort(targets)
	return slices.Compact(targets), known
}

// ObservationTargets includes installed hooks missing from older path records.
// It does not change the durable baseline used to authorize an effect.
func (uses HookAssetUses) ObservationTargets(path durable.ManagedPathState) []target.Target {
	consumers := path.ConsumerTargets()
	installed, _ := uses.Consumers(path.Subject())
	if len(installed) == 0 {
		return consumers
	}
	consumers = append(consumers, installed...)
	slices.Sort(consumers)
	return slices.Compact(consumers)
}

// After returns uses of the recorded paths after the admitted hook decisions.
// A blocked document or an untouched hook leaves its installed use in place.
func (uses HookAssetUses) After(desired HookAssetUses, decisions []AggregateDecision) HookAssetUses {
	if len(uses) == 0 {
		return nil
	}
	changed := make(map[topology.SubjectID]struct{})
	for _, document := range decisions {
		if document.IsBlocked() {
			continue
		}
		for _, subject := range document.MutatingSubjects() {
			changed[subject] = struct{}{}
		}
	}

	remaining := make(HookAssetUses, len(uses))
	for asset, installed := range uses {
		remaining[asset] = nil
		for _, reference := range installed {
			if _, replaced := changed[reference.Hook]; !replaced {
				remaining[asset] = append(remaining[asset], reference)
			}
		}
		for _, reference := range desired[asset] {
			if _, adopted := changed[reference.Hook]; adopted {
				remaining[asset] = append(remaining[asset], reference)
			}
		}
	}
	return remaining
}
