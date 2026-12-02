package status

import (
	"context"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/reconcile"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type MemberChange struct{ Path, Change string }

func compareSkill(ctx context.Context, row reconcile.ManagedPathDecision, seen observe.ManagedPathEvidence, loaded commandInputs, remaining *int) Comparison {
	c := Comparison{Relation: "unavailable", Detail: "shipped member comparison unavailable"}
	previous, ok := row.PreviousState()
	if !ok || previous.Destination() != row.Destination() || previous.Scope() != row.Scope() || row.PlacementMode() != realization.PathProjectionCopy || seen.Subject() != row.Subject() || seen.WrongKind() != "" || row.IsBlocked() && row.Reason() != reconcile.ReasonDriftedOutput {
		return c
	}
	c.Relation = seen.CompareInstalledHashes(previous.ContentHash(), row.DesiredHash()).Description()
	installed, desired := previous.TreeMembers(), row.DesiredMembers()
	if !installed.Known() {
		installed = seen.VerifiedMembers(previous.ContentHash())
	}
	if !installed.Known() || !desired.Known() {
		c.Detail = "installed or desired shipped membership is unavailable"
		return c
	}
	id, ok := topologyprojection.EntityID(row.Subject())
	if !ok {
		return c
	}
	supply, ok := loaded.Lockfile.Locked.ExactSupplySubject(id)
	if !ok {
		return c
	}
	store := loaded.SourceEpoch.MemberDigests
	locked, omitted := store.Files(supply.SubjectID().String())
	if locked == nil {
		c.Detail = "locked source members could not be verified"
		if omitted {
			c.Detail = "desired member details omitted: digest budget exhausted"
		}
		return c
	}
	live, omitted := store.Files(row.Subject().String() + "\x00" + row.Destination().String())
	if seen.Exists() && live == nil {
		c.Detail = "installed members could not be observed"
		if omitted {
			c.Detail = "installed member details omitted: digest budget exhausted"
		}
		return c
	}
	c.Detail = ""
	if !seen.Exists() {
		c.Detail = "installed skill directory is absent"
	}
	add := func(name, change string) bool {
		cost := len(name) + len(change)
		if cost > *remaining {
			if c.Detail != "" {
				c.Detail += "; "
			}
			c.Detail += "additional shipped member details omitted: comparison budget exhausted"
			return false
		}
		*remaining -= cost
		c.Members = append(c.Members, MemberChange{name, change})
		return true
	}
	for _, name := range desired.Entries() {
		if ctx.Err() != nil {
			return c
		}
		path := strings.TrimSuffix(name, "/")
		if !installed.Includes(path) {
			if !add(name, "newly shipped; no installed ownership at this path") {
				return c
			}
			continue
		}
		want, verified := locked[name]
		if !verified {
			c.Detail = "desired member evidence unavailable"
			continue
		}
		got, present := live[name]
		change := ""
		switch {
		case !present:
			change = "missing or changed kind"
		case got != want:
			change = "differs from desired"
		}
		if change != "" && !add(name, change) {
			return c
		}
	}
	for _, name := range installed.Entries() {
		if !desired.Includes(strings.TrimSuffix(name, "/")) && !add(name, "no longer shipped") {
			break
		}
	}
	slices.SortFunc(c.Members, func(a, b MemberChange) int { return strings.Compare(a.Path, b.Path) })
	return c
}
