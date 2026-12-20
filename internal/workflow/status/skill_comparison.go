package status

import (
	"context"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/workflow/readiness"
)

type MemberChange struct{ Path, Change string }

func compareSkill(ctx context.Context, req readiness.PathComparison, remaining *int) Comparison {
	row, seen := req.Decision, req.Observed
	previous, _ := row.PreviousState()
	c := Comparison{Relation: seen.CompareInstalledHashes(previous.ContentHash(), row.DesiredHash()).Description()}
	installed, desired := req.Skill.Installed.Members, req.Skill.Desired.Members
	if !installed.Known() || !desired.Known() {
		c.Detail = "installed or desired shipped membership is unavailable"
		return c
	}
	locked := req.Skill.Desired.Files
	if locked == nil {
		c.Detail = "locked source members could not be verified"
		if req.Skill.Desired.Omitted {
			c.Detail = "desired member details omitted: digest budget exhausted"
		}
		return c
	}
	live := req.Skill.Installed.Files
	if seen.Exists() && live == nil {
		c.Detail = "installed members could not be observed"
		if req.Skill.Installed.Omitted {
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
