package piorder

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/realization/aggregate"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/target"
)

// OrderObservation binds the original Pi settings to the selected positional edit.
type OrderObservation struct {
	selection orderSelection
	inventory settingsImage
	retiring  []observerelation.CorrelationKey
	selected  observerelation.SelectedSequenceEdit
	handoffs  observerelation.OrderHandoffs
}

// WithHandoffRetirements selects removals against the observed file, using the
// same command context as the desired relations. Later reservations use AfterRetiring.
func (view OrderObservation) WithHandoffRetirements(keys []observerelation.CorrelationKey, handoffs observerelation.OrderHandoffs) (OrderObservation, error) {
	if len(view.selection.relations) == 0 || len(view.retiring) != 0 || !view.handoffs.Empty() {
		return OrderObservation{}, fmt.Errorf("Pi retirement requires an initial order observation")
	}
	if len(keys) == 0 && handoffs.Empty() {
		return view, nil
	}
	retiring := slices.Clone(keys)
	slices.SortFunc(retiring, func(a, b observerelation.CorrelationKey) int {
		return strings.Compare(a.Subject().String(), b.Subject().String())
	})
	return selectOrder(view.selection, view.inventory, retiring, handoffs)
}

func (selection orderSelection) retirementSources(retiring []observerelation.CorrelationKey, handoffs observerelation.OrderHandoffs) (map[string]observerelation.CorrelationKey, error) {
	if !handoffs.Empty() {
		if err := handoffs.ValidateDesired(selection.relations); err != nil {
			return nil, err
		}
	}
	if len(retiring) == 0 {
		return nil, nil
	}
	byLoad := make(map[hostrelation.HostLoadIdentity]observerelation.CorrelationKey, len(selection.relations))
	for i, member := range selection.constraint.Members() {
		byLoad[member.HostLoadIdentity()] = selection.relations[i]
	}

	sources := make(map[string]observerelation.CorrelationKey, len(retiring))
	identities := make(map[hostrelation.HostLoadIdentity]bool, len(retiring))
	for i, key := range retiring {
		if i > 0 && retiring[i-1].Subject() == key.Subject() {
			return nil, fmt.Errorf("Pi retirement requires unique explicit correlations")
		}
		if err := key.Validate(); err != nil {
			return nil, err
		}
		source, load, err := selection.settingsIdentity(key)
		if err != nil {
			return nil, err
		}
		_, repeated := sources[source]
		exact, exactOverlap := selection.bySource[source]
		identity, identityOverlap := byLoad[load]
		if repeated || identities[load] ||
			(exactOverlap && !handoffs.AllowsPair(key, selection.relations[exact])) ||
			(identityOverlap && !handoffs.AllowsPair(key, identity)) {
			return nil, fmt.Errorf("Pi retirement overlaps desired or ambiguous source identity")
		}
		sources[source], identities[load] = key, true
	}
	return sources, nil
}

func selectOrder(selection orderSelection, inventory settingsImage, retiring []observerelation.CorrelationKey, handoffs observerelation.OrderHandoffs) (OrderObservation, error) {
	sources, err := selection.retirementSources(retiring, handoffs)
	if err != nil {
		return OrderObservation{}, err
	}
	rows, err := normalizedOrderRows(selection, inventory)
	if err != nil {
		return OrderObservation{}, err
	}
	var removed []int
	var slots []observerelation.RetiringSequenceSlot
	for index, source := range inventory.sources {
		key, retiring := sources[source]
		if !retiring {
			continue
		}
		if handoffs.AllowsRetirement(key) {
			rows[index], err = observerelation.NewObservedRelationRow(rows[index].HostLoadIdentity())
			slots = append(slots, observerelation.RetiringSequenceSlot{OriginalSlot: index, Correlation: key})
		} else {
			rows[index], err = observerelation.NewCorrelatedObservedRelationRow(rows[index].HostLoadIdentity(), key.Subject())
		}
		if err != nil {
			return OrderObservation{}, err
		}
		removed = append(removed, index)
	}
	sequence, err := newObservedOrderSequence(selection, rows, inventory.revision)
	if err != nil {
		return OrderObservation{}, err
	}
	var selected observerelation.SelectedSequenceEdit
	if !handoffs.Empty() {
		selected, err = observerelation.NewSelectedHandoffSequenceEdit(selection.capability, sequence, selection.constraint, removed, slots, handoffs)
	} else {
		selected, err = observerelation.NewSelectedSequenceEdit(selection.capability, sequence, selection.constraint, removed)
	}
	if err != nil {
		return OrderObservation{}, err
	}
	return OrderObservation{selection: selection, inventory: inventory, retiring: retiring, selected: selected, handoffs: handoffs}, nil
}

func (view OrderObservation) SelectedSequence() observerelation.SelectedSequenceEdit {
	return view.selected
}

func (view OrderObservation) OriginalDocument() aggregate.Document { return view.inventory.original }

func (view OrderObservation) SettingsPath() string {
	base := view.selection.settingsContext.BaseRoot()
	if base == "" {
		return ""
	}
	return filepath.Join(base, "settings.json")
}

func (view OrderObservation) Scope() target.Scope { return view.selection.capability.Scope() }

func (view OrderObservation) AfterRetiring(correlations []observerelation.CorrelationKey) (OrderObservation, error) {
	if err := view.selected.Projection().Validate(); err != nil {
		return OrderObservation{}, err
	}
	if len(correlations) == 0 {
		return view, nil
	}
	retained, err := observerelation.RemainingCorrelations(view.retiring, correlations)
	if err != nil {
		return OrderObservation{}, err
	}
	remaining := make([]observerelation.CorrelationKey, 0, len(retained))
	for _, key := range view.retiring {
		if _, ok := retained[key]; ok {
			remaining = append(remaining, key)
		}
	}
	return selectOrder(view.selection, view.inventory, remaining, view.handoffs.WithoutRetiring(correlations))
}

func (view OrderObservation) DefinitionRoots() []string {
	root := view.selection.commandContext.BaseRoot()
	if root == "" {
		return nil
	}
	return []string{root}
}

func (view OrderObservation) SameSelection(other OrderObservation) bool {
	if !view.selected.SameIntent(other.selected) || view.selection.settingsContext != other.selection.settingsContext || view.selection.commandContext != other.selection.commandContext {
		return false
	}
	return slices.Equal(view.selection.relations, other.selection.relations) && slices.Equal(view.retiring, other.retiring)
}

func (view OrderObservation) VerifySelectedExpected(selected observerelation.SelectedSequenceEdit, expected aggregate.Document) error {
	if !view.selected.SameMutation(selected) || view.selected.Projection().Validate() != nil {
		return fmt.Errorf("Pi completed image does not have its selected normalizer edit")
	}
	post, err := readSettingsImage(expected)
	if err != nil {
		return err
	}
	rows, err := normalizedOrderRows(view.selection, post)
	if err != nil {
		return err
	}
	// Expected rows are a permutation of a validated sequence with removals.
	// Equal rows therefore also preserve its identity and cardinality checks.
	if !slices.Equal(rows, selected.ExpectedRows()) {
		return fmt.Errorf("Pi completed image differs from its selected removal/order rows")
	}
	return nil
}
