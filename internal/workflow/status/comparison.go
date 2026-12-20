package status

import (
	"context"

	"github.com/isty2e/daem/internal/assurance/observe"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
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

func comparisons(ctx context.Context, requests readiness.InspectionComparisons, reads *liveobserve.Readbacks, resolver liveobserve.DestinationResolver) (map[Endpoint]Comparison, error) {
	rows := make(map[Endpoint]Comparison)
	remaining := 16 << 20
	for _, req := range requests.Contributions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := req.Decision
		c := Comparison{Relation: "unavailable"}
		baseline, managed := row.PreviousContribution()
		switch {
		case !managed:
			c.Relation = "not recorded"
		case req.OwnershipBlocked:
			c.Detail = "ownership not qualified; contents omitted"
		case req.Projection != nil:
			projection := *req.Projection
			codec := projection.Contract().CodecContractID()
			nativeSyntax, native := aggregate.AgentConfigSyntaxForCodec(codec)
			_, mcp := topologymcp.ServerID(row.Subject())
			_, hook := aggregate.HookPlacementForCodec(codec)
			switch {
			case hook:
				c = compareHook(row, projection, baseline, &remaining)
			case native || mcp:
				c = compareSingleContribution(ctx, row, projection, baseline, nativeSyntax, native, remaining)
				remaining -= len(c.Actual) + len(c.Desired)
			}
			if c.Relation != "unavailable" {
				c.SelectedFile, c.Referent = req.SelectedFile, req.Referent
			}
		}
		rows[Endpoint{row.Subject(), row.Destination()}] = c
	}
	for _, req := range requests.Paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := req.Decision
		c := Comparison{Relation: "unavailable"}
		_, recorded := row.PreviousState()
		switch {
		case !recorded:
			c.Relation = "not recorded"
		case row.Reason().IsOwnershipBlock():
			c.Detail = "ownership not qualified; contents omitted"
		case req.Skill != nil:
			c = compareSkill(ctx, req, &remaining)
		case req.File != nil:
			c = compareFile(ctx, req, reads, resolver, &remaining)
		case row.ContentKind() == realization.PathProjectionDirectory:
			c.Detail = "shipped member comparison unavailable"
		}
		rows[Endpoint{row.Subject(), row.Destination()}] = c
	}
	return rows, ctx.Err()
}

func compareSingleContribution(ctx context.Context, row reconcile.AggregateSubjectDecision, projection reconcile.AggregateProjectionDecision, baseline aggregate.ManagedContribution, nativeSyntax string, native bool, remaining int) Comparison {
	c := Comparison{Relation: "unavailable", Key: projection.Contract().Address().KeyPath()}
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
