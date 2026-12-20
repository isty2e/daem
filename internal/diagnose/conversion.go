package diagnose

import (
	"github.com/isty2e/daem/internal/findings"
	"github.com/isty2e/daem/internal/reconcile"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ConversionDiagnostics covers a selected configuration when there is no
// file or key action on which to report the refusal.
func ConversionDiagnostics(result reconcile.Result) []findings.Diagnostic {
	var diagnostics []findings.Diagnostic
	for _, move := range result.ConversionMoves() {
		if !move.NoUnits {
			continue
		}
		id, _ := topologyprojection.EntityID(move.Placement)
		row := findings.Diagnostic{
			Severity: findings.SeverityError, Code: string(reconcile.ReasonDestinationConflict),
			EntityID: id, Target: move.Document.Target(), Scope: move.Document.Scope(),
			Detail: move.Detail(), NextStep: move.NextStep(),
		}
		diagnostics = append(diagnostics, row)
		if move.Verification != "" {
			row.Code = string(move.Verification)
			row.Detail = "could not verify the requested keys against the lock"
			row.NextStep = "check the configuration source and rebuild the lock before retrying"
			diagnostics = append(diagnostics, row)
		}
	}
	return diagnostics
}
