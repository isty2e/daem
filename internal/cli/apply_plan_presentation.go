package cli

import (
	"fmt"
	"io"

	clipresent "github.com/isty2e/daem/internal/cli/present"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
)

func printApplyPreviewPlan(output io.Writer, planning applyworkflow.CommandResult, mcpStatuses []clipresent.MCPStatus, options clipresent.HumanOptions) {
	if planning.NamedWorkOnly {
		fmt.Fprintln(output, "Apply scope: named outputs only")
	}
	clipresent.PrintApplyDeferrals(output, "Conflicts to leave unchanged", planning.DeferredOutputs)
	clipresent.PrintRecoveryCleanup(output, planning.RecoveryCleanup)
	clipresent.PrintPermissionProtection(output, planning.PermissionProtection)
	input := clipresent.HumanPlanInput{
		ClaudeHookSettings: planning.ClaudeHookSettings,
		Reconciliation:     planning.Reconciliation,
		ScriptChanges:      planning.ScriptChanges,
		PathReleases:       planning.PathReleases, CarrierReleases: planning.CarrierReleases,
		MCPStatuses: mcpStatuses,
	}
	if !options.Verbose && !planning.Reconciliation.HasErrors() {
		clipresent.PrintLockOnlyResourceSummary(output, clipresent.LockOnlyResourcesFrom(planning.LockOnly))
		clipresent.PrintApplyChangesWithOptions(output, input, options)
		return
	}
	clipresent.PrintDryRunPlanWithOptions(output, input, options)
	clipresent.PrintLockOnlyResourceSummary(output, clipresent.LockOnlyResourcesFrom(planning.LockOnly))
	clipresent.PrintCarrierReconciliationWithOptions(output, planning.Reconciliation, options)
}

func applyWorkflowGuidance(manifestPath string, result applyworkflow.CommandResult, err error) []clipresent.Guidance {
	selectedManifest := result.ManifestPath
	if selectedManifest == "" {
		selectedManifest = manifestPath
	}
	return append(applyInputWorkflowGuidance(manifestPath, result, err),
		clipresent.AgentConfigReconciliationGuidance(result.Reconciliation, selectedManifest, result.AgentConfigDeclarations)...)
}
