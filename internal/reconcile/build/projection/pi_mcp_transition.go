package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
)

func hasPiMCPSharedTransition(projection aggregateProjectionDecision) bool {
	return len(projection.previous) == 1 && aggregate.IsPiMCPSharedTransition(projection.previous[0].Contribution().Contract(), projection.contract)
}

func checkPiMCPSharedTransition(
	projection aggregateProjectionDecision, document aggregate.Document, codecs aggregate.CodecCatalog,
) (reconcile.ActionReason, string, error) {
	previous := projection.previous[0]
	if projection.desired == nil {
		return "", "", fmt.Errorf("shared Pi MCP transition requires its matching declaration")
	}
	desired := projection.desired.Contributions()
	if len(desired) != 1 || desired[0].SubjectID() != previous.Subject() {
		return "", "", fmt.Errorf("shared Pi MCP transition must retain the managed subject")
	}
	prior := previous.Contribution()
	legacyCodec, ok := codecs.Lookup(prior.CodecContractID())
	if !ok {
		return "", "", fmt.Errorf("legacy Pi MCP transition codec %q is not admitted", prior.CodecContractID())
	}
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{prior.Contract()})
	if err != nil {
		return "", "", err
	}
	legacy, failure := legacyCodec.Read(document, selection)
	if failure != nil {
		return reconcile.ReasonDriftedOutput, "cannot verify the existing entry against its previous Pi MCP format: " + failure.Error(), nil
	}
	state := legacy.States()[0]
	if !state.Present() || state.CanonicalProjection() != prior.CanonicalContribution() {
		return reconcile.ReasonDriftedOutput, "existing Pi MCP entry differs from the prior management record; restore the previously managed entry before transitioning", nil
	}
	if !projection.before.Present() || projection.before.DeclaredProjection() != desired[0].Contribution().CanonicalContribution() {
		return reconcile.ReasonInvalidDesiredState, "keep the previous Pi MCP command, args and environment references when selecting the shared form; update them after the transition", nil
	}
	return "", "", nil
}
