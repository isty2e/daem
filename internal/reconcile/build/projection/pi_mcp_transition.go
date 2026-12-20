package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
)

func hasPiMCPUpgrade(projection setting.Projection) bool {
	return len(projection.Previous) == 1 && projection.Desired != nil &&
		aggregate.IsPiMCPUpgrade(projection.Previous[0].Contribution().Contract(), projection.Desired.Contract())
}

func checkPiMCPUpgrade(
	projection setting.Projection, document aggregate.Document, codecs aggregate.CodecCatalog,
) (reconcile.ActionReason, string, error) {
	previous := projection.Previous[0]
	desired := projection.Desired.Contributions()
	if len(desired) != 1 || desired[0].SubjectID() != previous.Subject() {
		return "", "", fmt.Errorf("Pi MCP upgrade must retain the managed subject")
	}
	prior, next := previous.Contribution(), desired[0].Contribution()
	other := prior.Contract()
	recorded := projection.Contract.Equal(other)
	if recorded {
		other = next.Contract()
	}
	codec, ok := codecs.Lookup(other.CodecContractID())
	if !ok {
		return "", "", fmt.Errorf("Pi MCP codec %q is not admitted", other.CodecContractID())
	}
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{other})
	if err != nil {
		return "", "", err
	}
	view, failure := codec.Read(document, selection)
	if failure != nil {
		return reconcile.ReasonDriftedOutput, "cannot verify this entry in both Pi MCP formats; restore its previous value: " + failure.Error(), nil
	}
	old, current := view.States()[0], projection.Before
	if recorded {
		old, current = current, old
	}
	if !old.Present() || old.CanonicalProjection() != prior.CanonicalContribution() {
		return reconcile.ReasonDriftedOutput, "existing Pi MCP entry differs from the prior management record; restore the previously managed entry before upgrading", nil
	}
	if !current.Present() || current.DeclaredProjection() != next.CanonicalContribution() {
		return reconcile.ReasonInvalidDesiredState, "keep the previous Pi MCP command, args and environment references; update them separately after the management upgrade", nil
	}
	return "", "", nil
}
