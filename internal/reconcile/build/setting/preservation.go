package setting

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
)

// KeyRequest keeps an explicit empty set distinct from an omitted source.
type KeyRequest struct {
	File     topology.SubjectID
	Document aggregate.DocumentAddress
	Grammar  configuration.Grammar
	Values   []aggregate.SubjectContribution
}

// ProtectedKey keeps the value's codec distinct from the grammar shared by
// all readers of its physical document.
type ProtectedKey struct {
	Value   aggregate.ManagedContribution
	Grammar configuration.Grammar
}

// InvocationMembers separates verified intent from recorded membership. An
// observation of the file is needed for refresh, not proof of a future Apply.
type InvocationMembers struct {
	Files         []durable.ManagedPathState
	Keys          []KeyRequest
	RecordedFiles map[topology.SubjectID]durable.ManagedPathState
	RecordedKeys  map[topology.SubjectID]ProtectedKey
}

// RequireManagedState checks prior settlement. A pending conversion to zero
// keys still has a recorded whole file, even with no expected values to test.
func (members InvocationMembers) RequireManagedState(matchingFiles map[topology.SubjectID]bool) error {
	owners := make(map[topology.SubjectID]bool)
	for subject := range members.RecordedFiles {
		owner, err := fileDeclaration(subject)
		if err != nil || !matchingFiles[subject] {
			return fmt.Errorf("whole-file settings require apply before refresh")
		}
		owners[owner] = true
	}
	for _, expected := range members.Files {
		if held, ok := members.RecordedFiles[expected.Subject()]; !ok || !held.Equal(expected) {
			return fmt.Errorf("whole-file settings require apply before refresh")
		}
	}
	for _, request := range members.Keys {
		id, err := fileDeclaration(request.File)
		if err != nil || owners[id] {
			return fmt.Errorf("settings ownership changes require apply before refresh")
		}
		for _, expected := range request.Values {
			if held, ok := members.RecordedKeys[expected.SubjectID()]; !ok || held.Grammar != request.Grammar || !held.Value.Equal(expected.Contribution()) {
				return fmt.Errorf("selected settings require apply before refresh")
			}
		}
	}
	return nil
}

// Preservation describes the host invocation window. The plan neither runs
// the prefix nor proves its settlement.
type Preservation struct {
	whole   map[aggregate.DocumentAddress]bool
	grammar map[aggregate.DocumentAddress][]configuration.Grammar
	keys    []ProtectedKey
}

// AfterPrefix protects the recorded file until a positive narrowing replaces
// it. Empty narrowings and ordinary file changes settle after the host call.
func (members InvocationMembers) AfterPrefix(narrowings []reconcile.NativeNarrowingAction) (Preservation, error) {
	positive := make(map[topology.SubjectID]bool)
	for _, action := range narrowings {
		if _, ok := action.KeyPlan(); ok {
			baseline := action.Baseline()
			if held, found := members.RecordedFiles[baseline.Subject()]; !found || !held.Equal(baseline) {
				return Preservation{}, fmt.Errorf("positive narrowing requires its recorded file")
			}
			positive[baseline.Subject()] = true
		}
	}
	result := Preservation{whole: make(map[aggregate.DocumentAddress]bool), grammar: make(map[aggregate.DocumentAddress][]configuration.Grammar)}
	addFile := func(file durable.ManagedPathState) error {
		for _, target := range file.ConsumerTargets() {
			address, err := aggregate.NewDocumentAddress(target, file.Scope(), file.Destination())
			if err != nil {
				return err
			}
			result.whole[address] = true
		}
		return nil
	}
	for subject, file := range members.RecordedFiles {
		if !positive[subject] {
			if err := addFile(file); err != nil {
				return Preservation{}, err
			}
		}
	}
	for _, file := range members.Files {
		if err := addFile(file); err != nil {
			return Preservation{}, err
		}
	}
	for _, key := range members.RecordedKeys {
		doc := key.Value.Address().Document()
		result.grammar[doc] = append(result.grammar[doc], key.Grammar)
	}
	for _, request := range members.Keys {
		result.grammar[request.Document] = append(result.grammar[request.Document], request.Grammar)
		for _, key := range request.Values {
			result.keys = append(result.keys, ProtectedKey{Value: key.Contribution(), Grammar: request.Grammar})
		}
	}
	return result, nil
}

func (plan Preservation) Participates() bool {
	return len(plan.whole) != 0 || len(plan.grammar) != 0
}

func (plan Preservation) Whole(aliases []aggregate.DocumentAddress) bool {
	return slices.ContainsFunc(aliases, func(alias aggregate.DocumentAddress) bool { return plan.whole[alias] })
}

// Grammar selects the common language of the retained and requested readers.
// A JSON-only member still has to read a file shared with a JSONC member.
func (plan Preservation) Grammar(aliases []aggregate.DocumentAddress) (configuration.Grammar, error) {
	var selected configuration.Grammar
	for _, alias := range aliases {
		for _, grammar := range plan.grammar[alias] {
			switch {
			case selected == "" && grammar.Accepts(grammar), selected.Accepts(grammar):
				selected = grammar
			case !grammar.Accepts(selected):
				return "", fmt.Errorf("native invocation requires incompatible document grammars")
			}
		}
	}
	if selected == "" {
		return "", fmt.Errorf("native invocation document has no selected syntax")
	}
	return selected, nil
}

func (plan Preservation) Keys() []ProtectedKey { return slices.Clone(plan.keys) }
