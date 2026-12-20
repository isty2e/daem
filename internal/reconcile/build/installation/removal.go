package installation

import (
	"context"
	"slices"

	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

type SkillUse struct {
	Name   string
	Scope  target.Scope
	Target target.Target
}

type SkillDepartures []departingSkill

type departingSkill struct {
	path      reconcile.ManagedPathDecision
	name      string
	consumers []target.Target
}

func SkillDeletions(paths []reconcile.ManagedPathDecision) SkillDepartures {
	// A locked successor accounts only for the consumers that actually
	// move to it. A shared placement can lose other consumers at once.
	moving := make(map[topology.SubjectID][]target.Target)
	for _, path := range paths {
		for _, previous := range path.MoveSources() {
			for _, use := range path.Uses() {
				if use.Requested && use.Selected {
					moving[previous] = append(moving[previous], use.Target)
				}
			}
		}
	}
	var pending SkillDepartures
	for _, path := range paths {
		if path.Kind() != reconcile.ManagedPathRemove {
			continue
		}
		name, ok := realization.SkillName(path.Subject())
		if !ok {
			continue
		}
		departing := slices.DeleteFunc(path.PlacementConsumers(), func(consumer target.Target) bool {
			return slices.Contains(moving[path.Subject()], consumer)
		})
		if len(departing) != 0 {
			pending = append(pending, departingSkill{path: path, name: name, consumers: departing})
		}
	}
	return pending
}

// An include group supplies a child under its own name. A direct declaration
// can have a different installed name, so check both the departing use and
// the directory that another target could share.
func (paths SkillDepartures) Candidates(ctx context.Context, scope target.Scope, targets []target.Target, placements []profile.SelectedManagedPathPlacement, excluded map[SkillUse]bool) (map[string][]topology.SubjectID, error) {
	candidates := make(map[string][]topology.SubjectID)
	for _, item := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if item.path.Scope() != scope {
			continue
		}
		subject := item.path.Subject()
		supplied := slices.ContainsFunc(item.consumers, func(consumer target.Target) bool {
			return slices.Contains(targets, consumer) && !excluded[SkillUse{item.name, scope, consumer}]
		})
		if supplied {
			candidates[item.name] = append(candidates[item.name], subject)
		}

		for _, placement := range placements {
			name, err := placement.ChildName(item.path.Destination())
			if err != nil || (supplied && name == item.name) {
				continue
			}
			if slices.ContainsFunc(placement.ConsumerTargets(), func(consumer target.Target) bool {
				return !excluded[SkillUse{name, scope, consumer}]
			}) {
				candidates[name] = append(candidates[name], subject)
				break
			}
		}
	}
	return candidates, nil
}

func QualifySkillRemovals(paths []reconcile.ManagedPathDecision, checks control.ReturnChecks) error {
	for i, path := range paths {
		if reason := checks[path.Subject()]; reason != "" && path.Kind() == reconcile.ManagedPathRemove {
			blocked, err := path.BlockSkillRemoval(reason)
			if err != nil {
				return err
			}
			paths[i] = blocked
		}
	}
	return nil
}
