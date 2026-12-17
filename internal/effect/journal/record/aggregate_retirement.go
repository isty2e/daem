package record

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// Global /hooks can remain present after its final managed handler leaves.
// Derive this at both capture and recovery, never from the live document.
func entriesForClaimCoverage(entries []recoveryEntry, before, after durable.Snapshot) []recoveryEntry {
	departing := make(map[aggregate.ProjectionAddress]bool)
	for _, row := range before.ManagedAggregates() {
		value := row.Contribution()
		if _, hook := aggregate.HookPlacementForCodec(value.CodecContractID()); hook && value.Scope() == target.ScopeGlobal {
			departing[value.Address()] = true
		}
	}
	for _, row := range after.ManagedAggregates() {
		delete(departing, row.Contribution().Address())
	}
	if len(departing) == 0 {
		return entries
	}
	result := slices.Clone(entries)
	for i, entry := range result {
		if entry.Aggregate == nil || !entry.Before.Existed || !entry.ExpectedAfter.Existed {
			continue
		}
		contract, err := entry.Aggregate.canonical()
		if err == nil && departing[contract.Address()] {
			result[i].releasesHookClaim = true
		}
	}
	return result
}

func usesAbsentAggregateRetirement(entries []recoveryEntry) bool {
	return slices.ContainsFunc(entries, func(entry recoveryEntry) bool { return entry.RetiresAbsentAggregate })
}

func validateAbsentAggregateRetirements(journal recoveryJournal) error {
	if !usesAbsentAggregateRetirement(journal.Entries) {
		return nil
	}
	if journal.Version != ordinaryAbsentRetirementVersion && journal.Version != nativeAbsentRetirementVersion {
		return fmt.Errorf("recovery journal version %d cannot retire an absent global aggregate", journal.Version)
	}

	before := make(map[topology.SubjectID]aggregate.ProjectionContract)
	for _, state := range journal.StatefileBefore.ManagedAggregates() {
		before[state.Subject()] = state.Contribution().Contract()
	}
	after := make(map[ownership.LogicalKey]struct{})
	for _, state := range journal.StatefileAfter.ManagedAggregates() {
		address := state.Contribution().Contract().Address()
		if address.Document().Scope() == target.ScopeGlobal {
			after[retirementClaimKey(address)] = struct{}{}
		}
	}

	for index, entry := range journal.Entries {
		if !entry.RetiresAbsentAggregate {
			continue
		}
		if entry.Aggregate == nil || !entry.StateIndependent || entry.Scope != string(target.ScopeGlobal) {
			return fmt.Errorf("recovery entries[%d]: absent aggregate retirement requires a global aggregate contract", index)
		}
		contract, err := entry.Aggregate.canonical()
		if err != nil {
			return fmt.Errorf("recovery entries[%d].aggregate: %w", index, err)
		}
		subject, err := entry.Subject.canonical()
		if err != nil {
			return fmt.Errorf("recovery entries[%d].subject: %w", index, err)
		}
		prior, ok := before[subject]
		if !ok || !prior.Equal(contract) {
			return fmt.Errorf("recovery entries[%d]: absent aggregate retirement has no matching prior managed subject", index)
		}
		if _, retained := after[retirementClaimKey(contract.Address())]; retained {
			return fmt.Errorf("recovery entries[%d]: absent aggregate retirement would release a retained projection", index)
		}
		_, hooks := aggregate.HookPlacementForCodec(contract.CodecContractID())
		if entry.Before.Existed != entry.ExpectedAfter.Existed ||
			(entry.Before.Existed && (!hooks || entry.Before.ContentHash != entry.ExpectedAfter.ContentHash)) {
			return fmt.Errorf("recovery entries[%d]: absent aggregate retirement must retain the selected observation", index)
		}
	}
	return nil
}

func retirementClaimKey(address aggregate.ProjectionAddress) ownership.LogicalKey {
	return ownership.LogicalKey{Destination: address.Document().AggregateRoot(), Footprint: address.Footprint()}
}
