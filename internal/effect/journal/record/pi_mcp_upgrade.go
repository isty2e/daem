package record

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/topology"
)

// ValidatePiMCPUpgrades joins both State images to the same physical capture.
// Only the returned subjects can bridge a change of codec in split apply.
func ValidatePiMCPUpgrades(before, after durable.Snapshot, mutations []CaptureMutation, codecs aggregate.CodecCatalog) (map[topology.SubjectID]bool, error) {
	next := make(map[topology.SubjectID]aggregate.ManagedContribution)
	for _, row := range after.ManagedAggregates() {
		if row.Contribution().CodecContractID().IsPiMCP() {
			next[row.Subject()] = row.Contribution()
		}
	}
	if len(next) == 0 {
		return nil, nil
	}

	groups := make(map[aggregate.DocumentAddress]*piUpgradeDocument)
	upgraded := make(map[topology.SubjectID]bool)
	previous := before.ManagedAggregates()
	for _, row := range previous {
		prior := row.Contribution()
		current, present := next[row.Subject()]
		if !present || !prior.CodecContractID().IsLegacyPiMCP() || current.CodecContractID() != aggregate.MCPCodecPiStdio {
			continue
		}
		if !aggregate.IsPiMCPUpgrade(prior.Contract(), current.Contract()) {
			return nil, fmt.Errorf("Pi MCP upgrade for %q changes its address", row.Subject())
		}
		upgraded[row.Subject()] = true
		address := prior.Address().Document()
		if groups[address] == nil {
			groups[address] = &piUpgradeDocument{entries: make(map[topology.SubjectID]CaptureMutation)}
		}
		groups[address].current = append(groups[address].current, current.Contract())
	}
	if len(groups) == 0 {
		return nil, nil
	}

	for _, row := range previous {
		prior := row.Contribution()
		group := groups[prior.Address().Document()]
		if group == nil || !prior.CodecContractID().IsLegacyPiMCP() {
			continue
		}
		if remaining, present := next[row.Subject()]; present && remaining.Equal(prior) {
			continue
		}
		group.rows = append(group.rows, row)
	}
	for _, m := range mutations {
		contract, ok := m.AggregateContract()
		if !ok {
			continue
		}
		group := groups[contract.Address().Document()]
		if group == nil {
			continue
		}
		if _, exists := group.entries[m.Subject()]; exists {
			return nil, fmt.Errorf("duplicate Pi MCP upgrade capture for %q", m.Subject())
		}
		group.entries[m.Subject()] = m
	}
	for _, group := range groups {
		if err := group.validate(next, codecs); err != nil {
			return nil, err
		}
	}
	return upgraded, nil
}

type piUpgradeDocument struct {
	rows    []durable.ManagedAggregateState
	current []aggregate.ProjectionContract
	entries map[topology.SubjectID]CaptureMutation
}

func (group piUpgradeDocument) validate(next map[topology.SubjectID]aggregate.ManagedContribution, codecs aggregate.CodecCatalog) error {
	if len(group.entries) != len(group.rows) {
		return fmt.Errorf("Pi MCP upgrade requires exactly one capture per changed entry")
	}
	retiring := len(group.rows) > len(group.current)
	prior := make([]aggregate.ProjectionContract, 0, len(group.rows))
	for _, row := range group.rows {
		prior = append(prior, row.Contribution().Contract())
	}
	first := group.entries[group.rows[0].Subject()]
	source := first.source
	mode := first.facts.LivePathMode
	historical, err := aggregate.NewSelection(prior)
	if err != nil {
		return err
	}
	reader, ok := codecs.Lookup(historical.CodecContractID())
	if !ok {
		return fmt.Errorf("missing recorded Pi MCP codec %q", historical.CodecContractID())
	}
	old, failure := reader.Read(source, historical)
	if failure != nil {
		return failure
	}
	current, err := aggregate.NewSelection(group.current)
	if err != nil {
		return err
	}
	writer, ok := codecs.Lookup(current.CodecContractID())
	if !ok {
		return fmt.Errorf("missing current Pi MCP codec")
	}
	live, failure := writer.Read(source, current)
	if failure != nil {
		return failure
	}

	intents := make([]aggregate.ProjectionIntent, 0, len(group.rows))
	for _, row := range group.rows {
		m := group.entries[row.Subject()]
		recorded := row.Contribution()
		state, _ := old.State(recorded.Contract())
		if state.Present() && state.CanonicalProjection() != recorded.CanonicalContribution() {
			return fmt.Errorf("Pi MCP capture differs from the recorded value for %q", row.Subject())
		}
		physical := state
		var intent aggregate.ProjectionIntent
		if replacement, remains := next[row.Subject()]; remains {
			observed, _ := live.State(replacement.Contract())
			if !retiring {
				physical = observed
			}
			if m.Kind() != CaptureRecord || !observed.Present() || observed.DeclaredProjection() != replacement.CanonicalContribution() ||
				!m.facts.ExpectedExists || m.DesiredHash() != m.LiveHash() || (!retiring && !m.RetainsAggregateContent()) {
				return fmt.Errorf("Pi MCP upgrade must retain the complete entry for %q", row.Subject())
			}
			intent, err = aggregate.NewPiMCPRetention(state)
		} else if m.Kind() == CaptureRetireAbsent {
			intent, err = aggregate.NewAbsentProjectionRetirement(state)
		} else if m.Kind() == CaptureRemove && state.Present() {
			intent, err = aggregate.NewProjectionIntent(state, nil)
		} else {
			return fmt.Errorf("Pi MCP upgrade lacks a verified retirement for %q", row.Subject())
		}
		if err != nil {
			return err
		}
		contract, present := m.AggregateContract()
		if !present || !contract.Equal(physical.Contract()) || m.LiveExists() != physical.Present() || m.LiveHash() != projectionStateHash(physical) ||
			m.facts.LivePathMode != mode || m.LivePathHash() != first.LivePathHash() || !m.LivePathExists() ||
			!m.facts.ExpectedPathExists || m.ExpectedPathMode() != source.ModeForWrite(mode) || m.facts.ExpectedPathHash != first.facts.ExpectedPathHash {
			return fmt.Errorf("inconsistent Pi MCP document capture for %q", row.Subject())
		}
		intents = append(intents, intent)
	}
	if !retiring {
		return nil
	}
	// Reconstruct the only permitted write. Equal survivor hashes alone would
	// also admit unrelated edits to the rest of the file.
	plan, err := aggregate.NewPlan(old, intents)
	if err != nil {
		return err
	}
	result, failure := plan.Composition().Render(reader, source)
	if failure != nil {
		return failure
	}
	candidate := result.Document()
	if documentHash(candidate, first.ExpectedPathMode()) != first.facts.ExpectedPathHash {
		return fmt.Errorf("Pi MCP upgrade document differs from the verified removals")
	}
	retained, failure := writer.Read(candidate, current)
	if failure != nil {
		return failure
	}
	if !live.Equal(retained) {
		return fmt.Errorf("Pi MCP removal changed a retained entry")
	}
	return nil
}
