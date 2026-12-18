package status

import (
	"context"

	"github.com/isty2e/daem/internal/assurance/observe"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	"github.com/isty2e/daem/internal/workflow/nativeconfig"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// Comparison is diagnostic evidence, never a patch or an approved action.
type Comparison struct {
	SelectedFile    string
	Members         []MemberChange
	Referent        string
	File            *FileComparison
	Relation        string
	Detail          string
	Changed         bool
	Actual, Desired string
	Key             output.KeyPath
}

func installedRelation(actual, desired bool) string {
	return observe.CompareInstalled(actual, desired).Description()
}

type Endpoint struct {
	Subject     topology.SubjectID
	Destination output.Destination
}

func comparisons(ctx context.Context, assessment readiness.Assessment, loaded commandInputs, reads *liveobserve.Readbacks, resolver liveobserve.DestinationResolver, native *readiness.NativeAssessmentInput) (map[Endpoint]Comparison, error) {
	rows := make(map[Endpoint]Comparison)
	remaining := 16 << 20
	files := make(map[output.Destination]bool)
	for _, obs := range assessment.Ownership {
		if obs.Footprint() != output.WholePathFootprint() {
			continue
		}
		key := obs.Destination()
		claim, hasClaim := obs.Claim().Get()
		ok := hasClaim && claim.OwnedBy(assessment.Owner) && claim.State() == ownership.ClaimActive &&
			obs.PlacementFailure() == "" && obs.CorrelatesClaimAddress()
		if prior, seen := files[key]; seen {
			ok = ok && prior
		}
		files[key] = ok
	}
	type documentRoute struct{ selected, referent string }
	routes := make(map[aggregate.DocumentAddress]documentRoute)
	for _, e := range assessment.NativeApproval {
		ref, exact := e.Authority.Reference()
		if !exact {
			continue
		}
		for _, addr := range e.Aliases {
			if request, err := e.AuthorityRequest(addr); err == nil {
				routes[addr] = documentRoute{request.Path, ref.Locator()}
			}
		}
	}
	for _, doc := range assessment.Reconciliation.Aggregates() {
		for _, projection := range doc.Projections() {
			for _, row := range projection.SubjectDecisions() {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				c := Comparison{Relation: "unavailable"}
				baseline, managed := row.PreviousContribution()
				nativeSyntax, native := aggregate.AgentConfigSyntaxForCodec(projection.Contract().CodecContractID())
				_, mcp := topologymcp.ServerID(row.Subject())
				_, hook := aggregate.HookPlacementForCodec(projection.Contract().CodecContractID())
				switch {
				case !managed:
					c.Relation = "not recorded"
				case !assessment.Settings.CanCompare(row.Subject(), doc.DocumentAddress(), row.Footprint()):
					c.Detail = "ownership not qualified; contents omitted"
				case hook:
					c = compareHook(row, projection, baseline, &remaining)
				case native || mcp:
					c = compareSingleContribution(ctx, row, projection, baseline, nativeSyntax, native, remaining)
					remaining -= len(c.Actual) + len(c.Desired)
				}
				if managed && c.Relation != "unavailable" {
					route := routes[projection.Contract().Address().Document()]
					c.SelectedFile, c.Referent = route.selected, route.referent
				}
				rows[Endpoint{row.Subject(), row.Destination()}] = c
			}
		}
	}
	evidence := make(map[Endpoint]observe.ManagedPathEvidence, len(assessment.ManagedPathEvidence))
	for _, seen := range assessment.ManagedPathEvidence {
		evidence[Endpoint{seen.Subject(), seen.Destination()}] = seen
	}
	for _, row := range assessment.Reconciliation.ManagedPaths() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		previous, recorded := row.PreviousState()
		if !recorded {
			rows[Endpoint{row.Subject(), row.Destination()}] = Comparison{Relation: "not recorded"}
			continue
		}
		qualified := row.Scope() != target.ScopeGlobal || files[row.Destination()]
		if aggregate.IsAgentConfigDocumentSubject(row.Subject()) {
			qualified = false
			if consumers := previous.ConsumerTargets(); len(consumers) == 1 {
				doc, err := aggregate.NewDocumentAddress(consumers[0], row.Scope(), row.Destination())
				qualified = err == nil && assessment.Settings.CanCompare(row.Subject(), doc, output.WholePathFootprint())
			}
		}
		if !qualified {
			rows[Endpoint{row.Subject(), row.Destination()}] = Comparison{Relation: "unavailable", Detail: "ownership not qualified; contents omitted"}
			continue
		}
		if row.ContentKind() == realization.PathProjectionDirectory {
			rows[Endpoint{row.Subject(), row.Destination()}] = compareSkill(ctx, row, evidence[Endpoint{row.Subject(), row.Destination()}], loaded, &remaining)
			continue
		}
		rows[Endpoint{row.Subject(), row.Destination()}] = compareFile(ctx, row, evidence[Endpoint{row.Subject(), row.Destination()}], loaded, reads, resolver, native, &remaining)
	}
	return rows, ctx.Err()
}

func compareSingleContribution(ctx context.Context, row reconcile.AggregateSubjectDecision, projection reconcile.AggregateProjectionDecision, baseline aggregate.ManagedContribution, nativeSyntax string, native bool, remaining int) Comparison {
	c := Comparison{Relation: "unavailable", Key: projection.Contract().Address().KeyPath()}
	if !allowsAggregateComparison(row) {
		return c
	}
	before := projection.Before()
	desired, ok := projection.Desired()
	if !ok || !before.Present() && !before.Absent() {
		return c
	}
	contract := projection.Contract()
	if !before.Contract().Equal(contract) || !baseline.Contract().Equal(contract) || !desired.Contract().Equal(contract) {
		return c
	}
	items := desired.Contributions()
	if len(items) != 1 || items[0].SubjectID() != row.Subject() {
		return c
	}
	currentValue, desiredValue := before.DeclaredProjection(), items[0].Contribution().CanonicalContribution()
	c.Relation = installedRelation(before.Present() && currentValue == baseline.CanonicalContribution(), desiredValue == baseline.CanonicalContribution())
	if before.Present() && currentValue == desiredValue {
		return c
	}

	c.Detail = "value difference; detail omitted"
	if len(currentValue)+len(desiredValue) > min(remaining, 16*1024) {
		return c
	}
	if native {
		syntax, err := configdocument.ParseSyntax(nativeSyntax)
		if err != nil {
			return c
		}
		if before.Present() {
			currentValue, err = configdocument.DisplayValue(ctx, syntax, currentValue, nativeconfig.DocumentLimits())
			if err != nil {
				return c
			}
		}
		desiredValue, err = configdocument.DisplayValue(ctx, syntax, desiredValue, nativeconfig.DocumentLimits())
		if err != nil {
			return c
		}
	}
	if !before.Present() {
		currentValue = "<absent>"
	}
	if len(currentValue)+len(desiredValue) > remaining {
		return c
	}
	c.Detail, c.Changed, c.Actual, c.Desired = "", true, currentValue, desiredValue
	return c
}

func allowsAggregateComparison(row reconcile.AggregateSubjectDecision) bool {
	if !row.IsBlocked() {
		return true
	}
	switch row.Reason() {
	case reconcile.ReasonDriftedOutput, reconcile.ReasonMissingOutput, reconcile.ReasonAggregateSiblingBlocked:
		return true
	default:
		return false
	}
}
