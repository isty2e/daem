package apply

import (
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
)

// CarrierHandoffProgress records observed retirement progress independently
// from the plan-time conditional remainder.
type CarrierHandoffProgress struct {
	RetiredClaims []durablecarrier.ManagedCarrierClaim
	Requalified   bool
	Complete      bool
}

func carrierHandoffProgressFor(phase carrierHandoffPhaseResult, actions []carrierabsence.Action, requalified bool, commitErr error) CarrierHandoffProgress {
	return CarrierHandoffProgress{
		RetiredClaims: phase.retired.confirmedCarrierRetirements(actions, commitErr),
		Requalified:   requalified,
	}
}

func cloneCarrierHandoffProgress(progress *CarrierHandoffProgress) *CarrierHandoffProgress {
	if progress == nil {
		return nil
	}
	copy := *progress
	copy.RetiredClaims = append([]durablecarrier.ManagedCarrierClaim(nil), progress.RetiredClaims...)
	return &copy
}
