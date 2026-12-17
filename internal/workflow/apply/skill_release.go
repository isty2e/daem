package apply

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/findings"
	"github.com/isty2e/daem/internal/output"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/target"
)

type skillReleaseSite struct {
	id          entity.ID
	state       durable.ManagedPathState
	selected    bool
	allExcluded bool
}

func (site skillReleaseSite) needsCoverage() bool {
	return !site.selected || !site.allExcluded
}

// These are possible users of a selected directory, never requests to install it.
type possibleSkillUser struct {
	released, child entity.ID
	group           skill.SkillSetDeclarationIdentity
	ordinal         int
	consumer        target.Target
	scope           target.Scope
	directory       output.Destination
}

func (user possibleSkillUser) diagnostic() findings.Diagnostic {
	adoption := "After release you may need to run daem adopt."
	if user.child == user.released {
		adoption = fmt.Sprintf("If the group supplies this skill after release, run daem lock again. For a matching installation, use daem adopt with --target %s.", user.consumer)
	}

	return findings.Diagnostic{
		Severity: findings.SeverityWarn, Code: "skill_release_possible_user",
		EntityID: user.released, Target: user.consumer, Scope: user.scope,
		Detail:   fmt.Sprintf("Skill group #%d (counting only include groups) may request %q for skill/%s.", user.ordinal, user.directory, user.child.Name()),
		NextStep: "Run daem lock and daem apply --dry-run before release to check whether the group needs this directory. " + adoption,
	}
}

func assessSkillReleaseGroups(ctx context.Context, env desired.Environment, selected desired.UnmanagedSet, sites []skillReleaseSite) ([]possibleSkillUser, error) {
	sets := env.SkillSets()
	if len(sets) == 0 {
		return nil, ctx.Err()
	}

	// Direct declarations and explicit names reserve their IDs even when
	// excluded. No valid group expansion can generate them again.
	fixed := make(map[entity.ID]bool)
	for _, value := range env.Skills() {
		fixed[value.ID()] = true
	}

	budget := skill.NewExpansionBudget()
	relevant := 0
	var users []possibleSkillUser
	for i, set := range sets {
		candidates, err := skillReleaseCandidates(ctx, set, env.Unmanaged(), selected, sites, fixed)
		if err != nil {
			return nil, err
		}
		if len(candidates) == 0 {
			continue
		}

		relevant++
		if err := budget.CheckGroupCount(relevant); err != nil {
			return nil, err
		}
		matched, err := set.MatchingCandidates(ctx, slices.Sorted(maps.Keys(candidates)), budget)
		if err != nil {
			return nil, err
		}
		if len(matched) == 0 {
			continue
		}

		group, err := set.DeclarationIdentity()
		if err != nil {
			return nil, err
		}
		for _, name := range matched {
			for _, candidate := range candidates[name] {
				user, err := candidate.qualify(group, i+1, set.Scope())
				if err != nil {
					return nil, err
				}
				users = append(users, user)
			}
		}
	}
	return users, ctx.Err()
}

type skillReleaseCandidate struct {
	site        *skillReleaseSite
	child       entity.ID
	consumer    target.Target
	destination output.Destination
}

func (candidate skillReleaseCandidate) qualify(group skill.SkillSetDeclarationIdentity, ordinal int, scope target.Scope) (possibleSkillUser, error) {
	site := candidate.site
	if candidate.destination != site.state.Destination() || scope != site.state.Scope() {
		return possibleSkillUser{}, fmt.Errorf(
			"cannot release skill/%s: include group #%d could move %s from %s %q to %s %q; run daem lock and daem apply --dry-run",
			site.id.Name(), ordinal, candidate.consumer, site.state.Scope(), site.state.Destination(), scope, candidate.destination,
		)
	}
	if site.needsCoverage() {
		return possibleSkillUser{}, fmt.Errorf(
			"cannot determine whether to release skill/%s at %q: include group #%d might supply skill/%s for %s (%s); run daem lock and daem apply --dry-run",
			site.id.Name(), candidate.destination, ordinal, candidate.child.Name(), candidate.consumer, scope,
		)
	}
	return possibleSkillUser{
		released: site.id, child: candidate.child, group: group, ordinal: ordinal,
		consumer: candidate.consumer, scope: scope, directory: candidate.destination,
	}, nil
}

func skillReleaseCandidates(
	ctx context.Context, set skill.SkillSet, policy, selected desired.UnmanagedSet,
	sites []skillReleaseSite, fixed map[entity.ID]bool,
) (map[string][]skillReleaseCandidate, error) {
	placements, err := lockrefine.SkillPlacements(set.Scope(), set.Targets(), set.TargetPlacements())
	if err != nil {
		return nil, err
	}
	candidates := make(map[string][]skillReleaseCandidate)
	for i := range sites {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		site := &sites[i]
		recorded := site.state.ConsumerTargets()
		for _, placement := range placements {
			// At the old address a generated skill's ID is the installed
			// name, which need not be the ID being released.
			var child entity.ID
			sameRoot := placement.ID() == site.state.Subject().Namespace()
			if sameRoot {
				name, err := placement.ChildName(site.state.Destination())
				if err != nil {
					return nil, err
				}
				child, err = entity.New(entity.KindSkill, name)
				if err != nil {
					return nil, err
				}
			}

			for _, consumer := range placement.ConsumerTargets() {
				if sameRoot && !fixed[child] {
					active := site.selected && !policy.ExcludesResource(child, set.Scope(), consumer)
					coverage := child == site.id && site.needsCoverage() && selected.ExcludesResource(child, set.Scope(), consumer)
					if active || coverage {
						candidates[child.Name()] = append(candidates[child.Name()], skillReleaseCandidate{site, child, consumer, site.state.Destination()})
					}
				}

				// Follow the recorded use to another address, even across
				// scopes. An unrelated target at a disjoint root is immaterial.
				if !site.selected || child == site.id || fixed[site.id] ||
					!slices.Contains(recorded, consumer) || policy.ExcludesResource(site.id, set.Scope(), consumer) {
					continue
				}
				destination, err := placement.ChildDestination(site.id.Name())
				if err != nil {
					return nil, err
				}
				candidates[site.id.Name()] = append(candidates[site.id.Name()], skillReleaseCandidate{site, site.id, consumer, destination})
			}
		}
	}
	return candidates, nil
}
