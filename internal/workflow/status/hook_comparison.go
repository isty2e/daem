package status

import (
	"github.com/isty2e/daem/internal/realization/aggregate"
	hookcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	"github.com/isty2e/daem/internal/reconcile"
)

func compareHook(row reconcile.AggregateSubjectDecision, projection reconcile.AggregateProjectionDecision, recorded aggregate.ManagedContribution, remaining *int) Comparison {
	c := Comparison{Relation: "unavailable", Detail: "selected handler cannot be independently identified; its contents are omitted"}
	if row.IsBlocked() && row.Reason() != reconcile.ReasonDriftedOutput && row.Reason() != reconcile.ReasonMissingOutput {
		return c
	}
	before := projection.Before()
	// Each attribution inspects the hooks container, even though only one
	// handler can be disclosed. Charge repeated inspections to the same budget.
	size := len(before.CanonicalProjection()) + len(recorded.CanonicalContribution())
	if size > *remaining || *remaining == 0 {
		c.Detail = "handler comparison budget exhausted"
		return c
	}
	*remaining -= size
	set, ok := projection.Desired()
	if !ok {
		c.Detail = "no declared handler to compare"
		return c
	}
	for _, item := range set.Contributions() {
		if item.SubjectID() != row.Subject() {
			continue
		}
		var peers []aggregate.ManagedContribution
		for _, prev := range projection.PreviousStates() {
			if prev.Subject() != row.Subject() {
				peers = append(peers, prev.Contribution())
			}
		}
		result, err := hookcodec.CompareHandler(before, recorded, item.Contribution(), peers)
		if err != nil || result.Before == hookcodec.HandlerUnresolved {
			return c
		}
		c.Relation = installedRelation(result.Before == hookcodec.HandlerExact, result.DesiredMatchesRecorded)
		c.Detail = ""
		if result.MatchesDesired {
			return c
		}
		c.Actual, c.Desired = result.Actual, result.Desired
		if result.Before == hookcodec.HandlerAbsent {
			c.Actual = "<absent>"
		}
		bytes := len(c.Actual) + len(c.Desired)
		if bytes > min(16<<10, *remaining) {
			c.Actual, c.Desired = "", ""
			c.Detail = "handler difference; detail omitted"
			return c
		}
		*remaining -= bytes
		c.Changed = true
		return c
	}
	c.Detail = "no declared handler to compare"
	return c
}
