package apply

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// NamedSelection requests specific managed projections, not a change to the
// declaration. An empty request keeps normal target-wide apply behavior.
type NamedSelection struct {
	resources []entity.ID
	keys      []output.KeyPath
}

func planNamedApplyPreview(ctx context.Context, input CommandInput) (DryRunPlan, error) {
	prepared, err := PlanWrite(ctx, input)
	if err != nil {
		return DryRunPlan{CommandResult: prepared.CommandResult}, err
	}
	planned := prepared.lifecycle.planned
	planned.projectRoot = nil
	return newDryRunPlan(planned), prepared.Close()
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
		var family entity.Kind
		switch kind {
		case "instruction":
			family = entity.KindInstructions
		case "skill":
			family = entity.KindSkill
		case "agent-config":
			family = entity.KindAgentConfig
		default:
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
	return NamedSelection{resources: resources, keys: keys}, nil
}

func (request NamedSelection) resolve(locked lock.LockedSection, targets targetselection.Selection) (reconcile.SelectedProjections, error) {
	if len(request.resources) == 0 {
		return reconcile.SelectedProjections{}, nil
	}

	var subjects []topology.SubjectID
	matches := make(map[entity.ID]int, len(request.resources))
	matchedKeys := make(map[output.KeyPath]struct{}, len(request.keys))
	for _, contract := range locked.Subjects() {
		id := contract.EntityID()
		if _, named := slices.BinarySearchFunc(request.resources, id, entity.Compare); !named {
			continue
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
		subjects = append(subjects, contract.SubjectID())
	}

	for _, id := range request.resources {
		if matches[id] == 0 {
			return reconcile.SelectedProjections{}, fmt.Errorf("apply selection has no matching managed output in the selected lock and targets")
		}
		if id.Kind() != entity.KindAgentConfig && matches[id] > 1 {
			return reconcile.SelectedProjections{}, fmt.Errorf("apply resource has more than one placement; select one --target")
		}
	}
	for _, key := range request.keys {
		if _, found := matchedKeys[key]; !found {
			return reconcile.SelectedProjections{}, fmt.Errorf("apply key selection does not match a locked atomic key")
		}
	}
	return reconcile.NewSelectedProjections(subjects)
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
