package setting

import (
	"fmt"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/control"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// KeySources keeps the requested destinations separate from the membership
// of each old atomic use. A lock entry cannot establish a current recipe.
type KeySources struct {
	Recipes          map[aggregate.DocumentAddress][]topology.SubjectID
	Locked, Excluded map[topology.SubjectID]bool
}

type KeyLocationGroup struct {
	Observed, Aliases []aggregate.DocumentAddress
}

type keyDeparture struct {
	Subject  topology.SubjectID
	file     topology.SubjectID
	Document aggregate.DocumentAddress
	Key      output.KeyPath
}

type KeyProbe struct {
	Subject   topology.SubjectID
	Key       output.KeyPath
	ExactOnly bool
}

type DepartingKeys []keyDeparture

func KeyDeletions(aggregates []reconcile.AggregateDecision) DepartingKeys {
	var pending DepartingKeys
	for _, decision := range aggregates {
		for _, p := range decision.Projections() {
			if p.Kind() != reconcile.AggregateRemove || !p.MutatesHost() {
				continue
			}
			for _, state := range p.PreviousStates() {
				_, key, native := topologyprojection.AgentConfigKeyIdentity(state.Subject())
				if native {
					document := state.Contribution().Address().Document()
					pending = append(pending, keyDeparture{
						Subject: state.Subject(), file: declarationFor(state.Subject(), document), Key: key,
						Document: document,
					})
				}
			}
		}
	}
	return pending
}

// A moved recipe can bring back the exact use. At the same physical
// document, any declaration can also supply a parent or child of the key.
func (s KeySources) Probes(pending DepartingKeys, groups []KeyLocationGroup) (map[topology.SubjectID][]KeyProbe, error) {
	byDocument := make(map[aggregate.DocumentAddress]DepartingKeys)
	byFile := make(map[topology.SubjectID]DepartingKeys)
	for _, item := range pending {
		byDocument[item.Document] = append(byDocument[item.Document], item)
		if !s.Locked[item.Subject] && !s.Excluded[item.Subject] {
			byFile[item.file] = append(byFile[item.file], item)
		}
	}
	needed := make(map[topology.SubjectID][]KeyProbe)
	for address, files := range s.Recipes {
		for _, file := range files {
			for _, item := range byFile[file] {
				if item.Document != address {
					needed[file] = append(needed[file], KeyProbe{Subject: item.Subject, Key: item.Key, ExactOnly: true})
				}
			}
		}
	}
	for _, group := range groups {
		var keys DepartingKeys
		for _, address := range group.Observed {
			keys = append(keys, byDocument[address]...)
			delete(byDocument, address)
		}
		for _, addresses := range [][]aggregate.DocumentAddress{group.Observed, group.Aliases} {
			for _, address := range addresses {
				for _, file := range s.Recipes[address] {
					for _, item := range keys {
						needed[file] = append(needed[file], KeyProbe{Subject: item.Subject, Key: item.Key})
					}
				}
			}
		}
	}
	if len(byDocument) != 0 {
		return nil, fmt.Errorf("key removal has no observed document namespace")
	}
	return needed, nil
}

func (pending DepartingKeys) Constraints(failures control.ReturnChecks) ([]Constraint, error) {
	var constraints []Constraint
	for _, item := range pending {
		reason := failures[item.Subject]
		if reason == "" {
			continue
		}
		detail := "cannot check the configuration source before removing this key"
		if reason == reconcile.ReasonStaleLock {
			detail = "configuration source no longer confirms removal of this key; run daem lock"
		}
		constraint, err := NewConstraint(item.Subject, reason, detail)
		if err != nil {
			return nil, err
		}
		constraints = append(constraints, constraint)
	}
	return constraints, nil
}
