package status

import (
	"bytes"
	"context"
	"errors"

	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// FileComparison contains only a verified actual/desired pair; it never
// reconstructs the old file from its installed digest.
type FileComparison struct{ Actual, Desired []byte }

func compareFile(ctx context.Context, req readiness.PathComparison, reads *liveobserve.Readbacks, resolver liveobserve.DestinationResolver, remaining *int) Comparison {
	row, seen, original := req.Decision, req.Observed, req.File.Original
	state, _ := row.PreviousState()
	base := state.ContentHash()
	actualMatches := seen.MatchesBaseline(base)
	c := Comparison{Referent: req.File.Referent, Relation: seen.CompareInstalledHashes(base, row.DesiredHash()).Description()}
	if seen.Matches(row.DesiredHash()) {
		c.Relation = installedRelation(actualMatches, actualMatches)
		if row.Kind() == reconcile.ManagedPathRecord {
			c.Detail = "file is already desired; only the recorded state needs updating"
		}
		return c
	}
	c.Detail = "file difference; current or desired contents unavailable"
	maximum := min(4<<20, *remaining)
	if maximum <= 0 {
		c.Detail = "file difference; comparison budget exhausted"
		return c
	}
	var actual []byte
	if seen.Exists() && original != nil {
		if original.ContentSize() > int64(maximum) {
			c.Detail = "file difference; comparison size limit reached"
			return c
		}
		actual = original.Content()
		if !seen.ContentHash().MatchesFile(actual) {
			*remaining -= len(actual)
			c.Detail = "file difference; native observation does not match its digest"
			return c
		}
	} else if seen.Exists() {
		view, err := reads.ObservedView(row.Subject(), row.Destination(), resolver)
		if err != nil {
			c.Detail = "file difference; path changed or unavailable after assessment"
			return c
		}
		content, err := view.ReadFile(ctx, ".", int64(maximum))
		if err != nil {
			// The read did not return a byte count. Charge its full admission.
			*remaining -= maximum
			c.Detail = fileReadOmission(err)
			return c
		}
		actual = content.Bytes()
		if !seen.InstalledHash().MatchesFile(actual) {
			*remaining -= len(actual)
			c.Detail = "file difference; current file changed after assessment"
			return c
		}
	}
	*remaining -= len(actual)
	if len(actual) >= maximum {
		c.Detail = "file difference; comparison size limit reached"
		return c
	}
	desired, err := req.File.Desired.Read(ctx, int64(maximum-len(actual)))
	if err != nil {
		*remaining -= maximum - len(actual)
		c.Detail = fileReadOmission(err)
		return c
	}
	*remaining -= len(desired)
	c.Relation = installedRelation(actualMatches, base.MatchesFile(desired))
	if seen.Exists() && bytes.Equal(actual, desired) {
		c.Detail = "file bytes already match"
		return c
	}
	c.Detail = ""
	if c.Relation == "matches neither actual nor desired" {
		c.Detail = "both host and lock differ from the installed baseline; individual lines cannot be attributed"
	}
	c.File = &FileComparison{Actual: actual, Desired: desired}
	return c
}

func fileReadOmission(err error) string {
	var limit *access.LimitError
	if errors.As(err, &limit) {
		return "file difference; comparison size limit reached"
	}
	return "file difference; content changed or unavailable after assessment"
}
