package setting

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
)

// InventorySupply distinguishes concrete requests from unexpanded commands.
// A concrete request competes for a live match even without matching supply.
// An unexpanded hook identifies only a placement.
type InventorySupply uint8

const (
	InventoryUnconfirmed InventorySupply = iota
	InventorySupplied
	InventoryUnexpanded
)

// AggregateFinding is a confirmed unowned match or an ownership blocker.
type AggregateFinding struct {
	Subject  topology.SubjectID
	Contract aggregate.ProjectionContract
	Reason   reconcile.ActionReason
	Detail   string
}

// Inventory separates records from requests: a moved subject can have both,
// and only a qualified request can report an unmanaged live match.
type Inventory struct {
	Recorded map[aggregate.ProjectionAddress]aggregate.ContributionSet
	Requests []aggregate.ContributionSet
	Supply   map[topology.SubjectID]InventorySupply
}

// OccupancyCheck includes every competing concrete handler, even when
// only some of them have confirmed supply.
type OccupancyCheck struct {
	Candidates aggregate.ContributionSet
	Recorded   *aggregate.ContributionSet
}

func (c Control) InspectInventory(inventory Inventory) ([]AggregateFinding, []OccupancyCheck, error) {
	var findings []AggregateFinding
	blocked := func(set aggregate.ContributionSet) bool {
		address := set.Address()
		blocked := false
		for _, item := range set.Contributions() {
			finding := c.Inspect(item.SubjectID(), address.Document(), address.Footprint())
			if finding.Reason != "" {
				findings = append(findings, AggregateFinding{item.SubjectID(), set.Contract(), finding.Reason, finding.Detail})
			}
			blocked = blocked || finding.Covered || finding.Reason != ""
		}
		return blocked
	}

	for _, record := range inventory.Recorded {
		blocked(record)
	}
	var probes []OccupancyCheck
	for _, request := range inventory.Requests {
		if blocked(request) {
			continue
		}

		recorded, managed := inventory.Recorded[request.Address()]
		_, hook := aggregate.HookPlacementForCodec(request.Contract().CodecContractID())
		if managed && !hook {
			continue
		}
		items := request.Contributions()
		concrete := slices.DeleteFunc(items, func(item aggregate.SubjectContribution) bool {
			return inventory.Supply[item.SubjectID()] == InventoryUnexpanded
		})
		if len(concrete) == 0 {
			continue
		}
		if len(concrete) != len(items) {
			filtered, err := aggregate.NewContributionSet(concrete)
			if err != nil {
				return nil, nil, err
			}
			request = filtered
		}
		probe := OccupancyCheck{Candidates: request}
		if managed {
			probe.Recorded = &recorded
		}
		probes = append(probes, probe)
	}
	return findings, probes, nil
}

func (inventory Inventory) Matches(probe OccupancyCheck, occupancy aggregate.ContributionOccupancySet) ([]AggregateFinding, error) {
	var findings []AggregateFinding
	for _, item := range probe.Candidates.Contributions() {
		subject := item.SubjectID()
		fact, ok := occupancy.State(subject)
		if !ok {
			return nil, fmt.Errorf("missing inventory occupancy for %q", subject)
		}
		if fact == aggregate.ContributionPresent && inventory.Supply[subject] == InventorySupplied {
			findings = append(findings, AggregateFinding{subject, probe.Candidates.Contract(), reconcile.ReasonUnmanagedOutputExists, unmanagedDetail})
		}
	}
	return findings, nil
}
