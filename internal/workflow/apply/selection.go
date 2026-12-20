package apply

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/assurance/durable"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/findings"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// NamedSelection requests specific managed projections, not a change to the
// declaration. An empty request keeps normal target-wide apply behavior.
type NamedSelection struct {
	resources []entity.ID
	keys      []output.KeyPath
}

func planQualifiedApplyPreview(ctx context.Context, input CommandInput) (DryRunPlan, error) {
	qualified, err := qualifyApplyPlan(ctx, input, reconcile.ContextDryRun)
	closeErr := closeCommandPlan(&qualified.plan)
	qualified.plan.cleanup = nil
	return newDryRunPlan(qualified.plan), errors.Join(err, closeErr)
}

// ParseNamedSelection admits direct path and native configuration selections.
// Key paths are exact atomic values of one named configuration declaration.
func ParseNamedSelection(references, pointers []string) (NamedSelection, error) {
	resources := make([]entity.ID, 0, len(references))
	for _, reference := range references {
		kind, name, ok := strings.Cut(reference, "/")
		if !ok {
			return NamedSelection{}, fmt.Errorf("--only requires a kind/name resource reference")
		}
		family, err := entity.ParsePublicKind(kind)
		if err != nil || family != entity.KindInstructions && family != entity.KindSkill && family != entity.KindAgentConfig {
			return NamedSelection{}, fmt.Errorf("--only supports instruction, skill, and agent-config resources")
		}
		id, err := entity.New(family, name)
		if err != nil {
			return NamedSelection{}, err
		}
		resources = append(resources, id)
	}

	slices.SortFunc(resources, entity.Compare)
	if len(slices.Compact(resources)) != len(resources) {
		return NamedSelection{}, fmt.Errorf("an apply resource was selected more than once")
	}
	if len(pointers) != 0 && (len(resources) != 1 || resources[0].Kind() != entity.KindAgentConfig) {
		return NamedSelection{}, fmt.Errorf("--key requires one --only agent-config selection")
	}

	keys := make([]output.KeyPath, 0, len(pointers))
	for _, pointer := range pointers {
		key, err := output.ParseKeyPath(pointer)
		if err != nil {
			return NamedSelection{}, fmt.Errorf("--key: %w", err)
		}
		if key.IsRoot() {
			return NamedSelection{}, fmt.Errorf("--key requires a non-root atomic key")
		}
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(left, right output.KeyPath) int { return strings.Compare(left.String(), right.String()) })
	return NamedSelection{resources: resources, keys: slices.Compact(keys)}, nil
}

type namedSelectionRefusal string

func (refusal namedSelectionRefusal) Error() string { return string(refusal) }

// SelectionRefusalDetail reports selector-specific refusals for presentation.
func SelectionRefusalDetail(err error) (string, bool) {
	var path reconcileprojection.PathSelectionError
	if errors.As(err, &path) {
		return path.Error() + "; preview with daem apply --dry-run using the required targets and no --only filter", true
	}

	var refusal namedSelectionRefusal
	if !errors.As(err, &refusal) {
		return "", false
	}
	return refusal.Error(), true
}

func (request NamedSelection) resolve(locked lock.LockedSection, targets targetselection.Selection, before durable.Snapshot, environment desired.Environment) (reconcile.SelectedProjections, error) {
	if len(request.resources) == 0 {
		return reconcile.SelectedProjections{}, nil
	}

	subjects := make(map[topology.SubjectID]struct{})
	matches := make(map[entity.ID]int, len(request.resources))
	destinations := make(map[entity.ID][]string)
	matchedKeys := make(map[output.KeyPath]struct{}, len(request.keys))
	placements := make(map[entity.ID]setting.ModeRequest)
	for _, contract := range locked.Subjects() {
		id := contract.EntityID()
		if !request.includesResource(id) {
			continue
		}
		if placement, present := contract.AgentConfigPlacement(); present && targets.Includes(placement.Target()) {
			mode, err := readiness.ConfigurationMode(contract)
			if err != nil {
				return reconcile.SelectedProjections{}, err
			}
			placements[id] = mode
		}
		if !selectableProjection(contract, targets) {
			continue
		}
		if len(request.keys) != 0 {
			_, key, native := topologyprojection.AgentConfigKeyIdentity(contract.SubjectID())
			if !native || !slices.Contains(request.keys, key) {
				continue
			}
			matchedKeys[key] = struct{}{}
		}
		matches[id]++
		subjects[contract.SubjectID()] = struct{}{}
		if realization.HasDirectPathUses(id) {
			spec, _ := contract.Realization()
			path, _ := spec.ManagedPathProjection()
			destinations[id] = append(destinations[id], path.Destination().String())
		}
	}

	// Count each selected placement once, whether reached through its new
	// recipe, a recorded departure or an applicable exclusion.
	exact := make(map[entity.ID]bool)
	if len(request.keys) == 0 {
		recipes := make(map[entity.ID]bool)
		for _, value := range environment.Instructions() {
			recipes[value.ID()] = true
		}
		for _, value := range environment.Skills() {
			recipes[value.ID()] = true
		}
		for _, unit := range environment.Unmanaged().Units() {
			if realization.HasDirectPathUses(unit.Resource()) && targets.Includes(unit.Target()) {
				exact[unit.Resource()] = true
			}
		}
		excluded, err := lockrefine.ExcludedPathPlacements(environment)
		if err != nil {
			return reconcile.SelectedProjections{}, err
		}
		for _, state := range before.ManagedPaths() {
			id, ok := topologyprojection.EntityID(state.Subject())
			if !ok || !request.includesResource(id) || !realization.HasDirectPathUses(id) {
				continue
			}
			departure := recipes[id] && targets.IncludesAny(state.ConsumerTargets())
			if !departure && !targets.IncludesAny(reconcileprojection.PathExclusionTargets(state, excluded[state.Subject()])) {
				continue
			}
			if _, present := subjects[state.Subject()]; !present {
				matches[id]++
				destinations[id] = append(destinations[id], state.Destination().String())
				subjects[state.Subject()] = struct{}{}
			}
		}
	}

	if err := request.includeRecordedConfigWork(placements, before, environment.Unmanaged(), subjects, matchedKeys); err != nil {
		return reconcile.SelectedProjections{}, err
	}
	for _, key := range request.keys {
		if _, found := matchedKeys[key]; !found {
			return reconcile.SelectedProjections{}, namedSelectionRefusal("--key does not match a locked atomic key of the selected configuration")
		}
	}
	for _, id := range request.resources {
		placement, native := placements[id]
		keySelection := native && !placement.Whole
		if matches[id] == 0 && !keySelection && !exact[id] {
			return reconcile.SelectedProjections{}, namedSelectionRefusal("--only does not match a managed output in the selected lock and targets")
		}
		if id.Kind() != entity.KindAgentConfig && matches[id] > 1 {
			paths := destinations[id]
			slices.Sort(paths)
			return reconcile.SelectedProjections{}, namedSelectionRefusal(fmt.Sprintf(
				"--only matches multiple placements %q; narrow with --target or preview both with daem apply --dry-run without --only", paths,
			))
		}
	}

	return reconcile.NewSelectedProjections(slices.Collect(maps.Keys(subjects)))
}

func (request NamedSelection) includeRecordedConfigWork(
	placements map[entity.ID]setting.ModeRequest,
	before durable.Snapshot,
	policy desired.UnmanagedSet,
	subjects map[topology.SubjectID]struct{},
	matchedKeys map[output.KeyPath]struct{},
) error {
	if len(placements) == 0 {
		return nil
	}
	for _, state := range before.ManagedAggregates() {
		id, key, native := topologyprojection.AgentConfigKeyIdentity(state.Subject())
		if !native {
			continue
		}
		placement, selected := placements[id]
		if !selected {
			continue
		}
		document := state.Contribution().Address().Document()
		if document.Target() != placement.Document.Target() || document.Scope() != placement.Document.Scope() {
			return namedSelectionRefusal("--only cannot move a configuration without its previous placement; preview a full apply")
		}
		if placement.Changes(state.Subject()) {
			return namedSelectionRefusal(setting.ErrSelectedOwnershipTransition.Error())
		}
		if len(request.keys) == 0 {
			subjects[state.Subject()] = struct{}{}
		} else if slices.Contains(request.keys, key) && policy.ExcludesExactKey(id, document.Scope(), document.Target(), key) {
			// Omission alone must not turn --key into permission to remove an old value.
			subjects[state.Subject()] = struct{}{}
			matchedKeys[key] = struct{}{}
		}
	}
	for _, state := range before.ManagedPaths() {
		id, valid := topologyprojection.EntityID(state.Subject())
		if !valid {
			continue
		}
		placement, selected := placements[id]
		if !selected {
			continue
		}
		if state.Scope() != placement.Document.Scope() || !slices.Contains(state.ConsumerTargets(), placement.Document.Target()) {
			return namedSelectionRefusal("--only cannot move a configuration without its previous placement; preview a full apply")
		}
		if placement.Changes(state.Subject()) {
			return namedSelectionRefusal(setting.ErrSelectedOwnershipTransition.Error())
		}
	}
	return nil
}

func (request NamedSelection) sourceScope(locked lock.LockedSection, selected reconcile.SelectedProjections) lockobserve.SourceScope {
	if len(request.resources) == 0 {
		return lockobserve.SourceScope{}.ForReconciliation(nil)
	}
	// An exact key is selectable without a locked projection only for
	// release of its own recorded setting. A whole declaration may still
	// need to check a pending removal even when it has no locked keys.
	var keys []topology.SubjectID
	if len(request.keys) != 0 {
		for _, subject := range selected.Subjects() {
			if _, present := locked.Subject(subject); present {
				keys = append(keys, subject)
			}
		}
		if len(keys) == 0 {
			return lockobserve.OnlySources(nil)
		}
	}
	return lockobserve.OnlySources(request.resources).ForReconciliation(keys)
}

func (request NamedSelection) includesResource(id entity.ID) bool {
	if len(request.resources) == 0 {
		return true
	}
	_, present := slices.BinarySearchFunc(request.resources, id, entity.Compare)
	return present
}

func (request NamedSelection) diagnostics(diagnostics []findings.Diagnostic) []findings.Diagnostic {
	if len(request.resources) == 0 {
		return diagnostics
	}
	return slices.DeleteFunc(diagnostics, func(diagnostic findings.Diagnostic) bool {
		return diagnostic.EntityID != (entity.ID{}) && !request.includesResource(diagnostic.EntityID)
	})
}

func selectableProjection(contract lock.LockedSubjectContract, targets targetselection.Selection) bool {
	realization, present := contract.Realization()
	if !present {
		return false
	}
	if path, present := realization.ManagedPathProjection(); present {
		return slices.ContainsFunc(path.ConsumerTargets(), targets.Includes)
	}
	if contribution, present := realization.ManagedAggregateContribution(); present {
		_, _, key := topologyprojection.AgentConfigKeyIdentity(contract.SubjectID())
		return key && targets.Includes(contribution.Target())
	}
	return false
}
