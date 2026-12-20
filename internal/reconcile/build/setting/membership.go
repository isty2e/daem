package setting

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
)

// DocumentCohort keeps physical groups separate from the subset participating
// in a State publication. Neither a declaration nor a read grants membership.
type DocumentCohort struct {
	groups      [][]aggregate.DocumentAddress
	members     map[aggregate.DocumentAddress]bool
	publication []aggregate.DocumentAddress
}

// AssessDocuments takes the union of recorded and proposed participants.
// A retirement is already covered by its old address. A deferred first
// installation contributes nothing until a candidate actually records it.
func AssessDocuments(ctx context.Context, groups [][]aggregate.DocumentAddress, recorded []aggregate.DocumentAddress, candidate reconcile.Result) (DocumentCohort, error) {
	locations := make(map[aggregate.DocumentAddress]bool, len(recorded))
	for _, address := range recorded {
		locations[address] = true
	}
	for _, path := range candidate.ManagedPaths() {
		if err := ctx.Err(); err != nil {
			return DocumentCohort{}, err
		}
		switch path.Kind() {
		case reconcile.ManagedPathCreate, reconcile.ManagedPathReplace, reconcile.ManagedPathRecord:
			if script, ok := path.Script(); ok && script.WithdrawalOnly {
				continue
			}
			for _, target := range path.ConsumerTargets() {
				address, err := aggregate.NewDocumentAddress(target, path.Scope(), path.Destination())
				if err != nil {
					return DocumentCohort{}, err
				}
				locations[address] = true
			}
		}
	}
	for _, edit := range candidate.Aggregates() {
		if edit.MutatesState() && len(edit.DesiredContributions()) != 0 {
			locations[edit.DocumentAddress()] = true
		}
	}
	for _, action := range candidate.NativeNarrowings() {
		for _, key := range action.DesiredContributions() {
			locations[key.Contribution().Address().Document()] = true
		}
	}

	cohort := DocumentCohort{members: make(map[aggregate.DocumentAddress]bool)}
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return DocumentCohort{}, err
		}
		if len(group) == 0 {
			return DocumentCohort{}, fmt.Errorf("empty configuration document group")
		}
		present := slices.ContainsFunc(group, func(alias aggregate.DocumentAddress) bool { return locations[alias] })
		for _, alias := range group {
			if err := alias.Validate(); err != nil {
				return DocumentCohort{}, err
			}
			if _, duplicate := cohort.members[alias]; duplicate {
				return DocumentCohort{}, fmt.Errorf("configuration document alias repeated across groups")
			}
			cohort.members[alias] = present
		}
		cohort.groups = append(cohort.groups, slices.Clone(group))
		if present {
			cohort.publication = append(cohort.publication, group...)
		}
	}
	if err := ctx.Err(); err != nil {
		return DocumentCohort{}, err
	}
	return cohort, nil
}

func (c DocumentCohort) Groups() [][]aggregate.DocumentAddress {
	groups := make([][]aggregate.DocumentAddress, len(c.groups))
	for i, group := range c.groups {
		groups[i] = slices.Clone(group)
	}
	return groups
}

func (c DocumentCohort) HasMember(address aggregate.DocumentAddress) bool { return c.members[address] }

func (c DocumentCohort) Publication(changed bool) []aggregate.DocumentAddress {
	if !changed {
		return nil
	}
	return slices.Clone(c.publication)
}
