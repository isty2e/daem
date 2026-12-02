package status

import (
	"bytes"
	"context"
	"errors"

	"github.com/isty2e/daem/internal/assurance/observe"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// FileComparison contains only a verified actual/desired pair; it never
// reconstructs the old file from its installed digest.
type FileComparison struct{ Actual, Desired []byte }

func compareFile(ctx context.Context, row reconcile.ManagedPathDecision, seen observe.ManagedPathEvidence, loaded commandInputs, reads *liveobserve.Readbacks, resolver liveobserve.DestinationResolver, native *readiness.NativeAssessmentInput, remaining *int) Comparison {
	c := Comparison{Relation: "unavailable"}
	state, recorded := row.PreviousState()
	if !recorded {
		c.Relation = "not recorded"
		return c
	}
	if state.Destination() != row.Destination() || state.Scope() != row.Scope() || row.PlacementMode() != realization.PathProjectionCopy ||
		row.ContentKind() != realization.PathProjectionFile || row.DesiredHash() == "" || seen.Subject() != row.Subject() || seen.WrongKind() != "" {
		return c
	}
	if row.IsBlocked() && row.Reason() != reconcile.ReasonDriftedOutput {
		return c
	}
	base := state.ContentHash()
	actualMatches := seen.MatchesBaseline(base)
	if base.IsInstalled() == row.DesiredHash().IsInstalled() {
		c.Relation = installedRelation(actualMatches, base == row.DesiredHash())
	}
	var original aggregate.Document
	whole := aggregate.IsAgentConfigDocumentSubject(row.Subject())
	if whole {
		var ok bool
		original, c.Referent, ok = native.ObservedWholeDocument(row.Subject(), row.Destination())
		if !ok || original.Exists() != seen.Exists() {
			c.Detail = "native document unavailable"
			return c
		}
	}
	if seen.Matches(row.DesiredHash()) {
		c.Relation = installedRelation(actualMatches, actualMatches)
		if row.Kind() == reconcile.ManagedPathRecord {
			c.Detail = "file is already desired; only the recorded state needs updating"
		}
		return c
	}
	c.Detail = "file difference; current or desired contents unavailable"
	id, ok := topologyprojection.EntityID(row.Subject())
	if !ok {
		return c
	}
	resolution, err := loaded.SourceEpoch.FileResolution(id)
	if err != nil {
		return c
	}
	contract, ok := loaded.Lockfile.Locked.ExactSupplySubject(id)
	if !ok {
		return c
	}
	locked, ok := contract.ExactSupply()
	if !ok || !locked.Equal(resolution.Identity()) {
		return c
	}

	maximum := min(4<<20, *remaining)
	if maximum <= 0 {
		c.Detail = "file difference; comparison budget exhausted"
		return c
	}
	var actual []byte
	if seen.Exists() && whole {
		if original.ContentSize() > int64(maximum) {
			c.Detail = "file difference; comparison size limit reached"
			return c
		}
		actual = original.Content()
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
	content, err := resolution.View().ReadRootFileVerified(ctx, locked, int64(maximum-len(actual)))
	if err != nil {
		*remaining -= maximum - len(actual)
		c.Detail = fileReadOmission(err)
		return c
	}
	desired := content.Bytes()
	*remaining -= len(desired)
	if !row.DesiredHash().MatchesFile(desired) {
		c.Detail = "file difference; desired file changed after assessment"
		return c
	}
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
