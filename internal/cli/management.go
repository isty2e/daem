package cli

import (
	"fmt"
	"io"
	"strings"

	clipresent "github.com/isty2e/daem/internal/cli/present"
	"github.com/isty2e/daem/internal/target"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/internal/workflow/authoring"
)

type managementInvocation struct {
	*commandResponse
	manifest                   string
	request                    authoring.PolicyRequest
	dryRun, yes, diff, verbose bool
}

func prepareManagementInvocation(command string, args []string, stdout, stderr io.Writer, options commandOptions) *preparedInvocation {
	path := []string{command}
	flags := newCommandFlagSet(path, stderr)
	var call managementInvocation
	var targets targetFlagValues
	var scopes scopeFlagValues
	local := command == "adopt" || command == "release"
	flags.StringVar(&call.manifest, "manifest", "", "path to daem.toml")
	flags.BoolVar(&call.dryRun, "dry-run", false, "preview without writing")
	flags.Bool("json", false, "emit structured JSON output")
	flags.BoolVar(&call.verbose, "verbose", false, "show detailed evidence")
	if local {
		flags.BoolVar(&call.yes, "yes", false, "approve this handoff")
	} else {
		flags.BoolVar(&call.diff, "diff", false, "show manifest diff with --dry-run")
	}
	flags.Var(&targets, "target", "narrow to a coding agent")
	flags.Var(&scopes, "scope", "narrow to a scope")
	flags.Func("key", "one exact agent-config key (JSON Pointer)", func(value string) error {
		if call.request.Key != nil {
			return fmt.Errorf("specify --key only once")
		}
		call.request.Key = &value
		return nil
	})
	arguments := prepareAuthoringArguments(flags, args, len(args))
	call.commandResponse = newCommandResponse(command, arguments.output, stdout, stderr)
	return &preparedInvocation{response: call.commandResponse, execute: func() int {
		if commandHelpRequested(args) {
			printCommandUsage(path, stdout, 0)
			return 0
		}
		operands, err := arguments.operands()
		if err != nil {
			return call.failure(usageFailure, authoringArgumentDiagnostic(path, err, args))
		}
		if err := arguments.bind(flags); err != nil {
			return call.failure(usageFailure, flagBindingDiagnostic(path, err))
		}
		if err := validateAuthoringPresentation(command, arguments.output, call.verbose, call.diff, call.dryRun); err != nil {
			return call.failure(usageFailure, humanFailureDiagnostic(err))
		}
		scope, err := singleScopeValue(scopes)
		if err != nil {
			return call.failure(usageFailure, humanFailureDiagnostic(err))
		}
		call.request.Operands = operands
		call.request.Targets = targets
		call.request.Scope = target.Scope(scope)
		selection, err := call.request.Resolve()
		if err != nil {
			return call.failure(usageFailure, humanFailureDiagnostic(err).WithGuidance(commandHelpGuidance(path)))
		}
		if !local {
			return call.edit(options)
		}
		if call.dryRun && call.yes {
			return call.failure(usageFailure, clipresent.NewFailureDiagnostic("--dry-run and --yes cannot be combined"))
		}
		if call.output == requestedJSON && !call.yes && !call.dryRun {
			return call.failure(usageFailure, clipresent.NewFailureDiagnostic("--json requires --dry-run or --yes"))
		}
		return call.handoff(options, clipresent.HandoffSelection(selection))
	}}
}

func (call managementInvocation) edit(options commandOptions) int {
	result, err := authoring.EditManagement(options.context, authoringExecutionOptions(call.manifest, call.dryRun), authoring.PolicyOperation(call.command), call.request)
	if err != nil {
		return call.failure(operationFailure, authoringFailureDiagnostic(call.command, call.manifest, err))
	}
	if err := call.selectOrdinaryResult(); err != nil {
		return call.failure(operationFailure, humanFailureDiagnostic(err))
	}
	payload := clipresent.ManagementPolicy(result)
	if call.output == requestedJSON {
		return call.jsonResult(clipresent.PrintManifestAuthoringJSON(call.stdout, payload), nil)
	}
	clipresent.PrintManagementPolicy(call.stdout, payload)
	if call.diff {
		clipresent.PrintManifestDiff(call.stdout, result.ManifestPath, result.Original, result.ManifestPath, result.Content)
	}
	return 0
}

func (call managementInvocation) jsonResult(delivery, execution error) int {
	if delivery != nil {
		markOutputFailureReported(call.stdout)
		return call.failure(operationFailure, humanFailureDiagnostic(delivery).WithPrefix(call.command+" failed: write json: "))
	}
	if execution != nil {
		return 1
	}
	return 0
}

func (call managementInvocation) handoff(options commandOptions, handoff *clipresent.HandoffJSON) int {
	prepare := applyworkflow.PlanAdoption
	if call.command == "release" {
		prepare = applyworkflow.PlanRelease
	}
	plan, err := prepare(options.context, call.manifest, call.request)
	if err != nil {
		diagnostic := humanFailureDiagnostic(err)
		if missing, ok := clipresent.MissingStateFailureDiagnostic(err); ok {
			guidance, _ := clipresent.MissingStateEvidenceGuidance(err)
			diagnostic = missing.WithGuidance(guidance...)
		}
		return call.failure(operationFailure, diagnostic.WithPrefix(call.command+" failed: "))
	}
	defer plan.Close()
	if err := call.selectOrdinaryResult(); err != nil {
		return call.failure(operationFailure, humanFailureDiagnostic(err))
	}

	handoff.ChangeRequired = applyConfirmationRequired(plan.CommandResult)
	human := clipresent.HumanOptions{Verbose: call.verbose}
	if call.output == requestedJSON && call.dryRun {
		return call.jsonResult(clipresent.PrintPlanJSON(call.stdout, clipresent.PlanJSONInput{
			Command: call.command, Mode: "dry-run", Handoff: handoff, NamedWorkOnly: true,
			LockfilePath: plan.LockfilePath, LockOnly: clipresent.LockOnlyResourcesFrom(plan.LockOnly),
			ClaudeHookSettings: plan.ClaudeHookSettings, PermissionProtection: plan.PermissionProtection,
			Reconciliation: plan.Reconciliation,
			ScriptChanges:  plan.ScriptChanges,
			PathReleases:   plan.PathReleases, CarrierReleases: plan.CarrierReleases, Diagnostics: plan.Diagnostics,
		}), nil)
	}
	if call.output != requestedJSON {
		fmt.Fprintf(call.stdout, "%s: %s", call.command, clipresent.Escape(strings.Join(handoff.Resources, ", ")))
		if handoff.Key != "" {
			fmt.Fprintf(call.stdout, " key %s", clipresent.Quote(handoff.Key))
		}
		fmt.Fprintln(call.stdout, "; installed content unchanged")
		if call.command == "release" {
			clipresent.PrintDiagnosticsWithOptions(call.stdout, plan.Diagnostics, human)
		}
		if !handoff.ChangeRequired {
			fmt.Fprintln(call.stdout, "No local management changes needed.")
			return 0
		}
		clipresent.PrintApplyChangesWithOptions(call.stdout, clipresent.HumanPlanInput{
			Reconciliation:     plan.Reconciliation,
			ScriptChanges:      plan.ScriptChanges,
			ClaudeHookSettings: plan.ClaudeHookSettings,
			PathReleases:       plan.PathReleases, CarrierReleases: plan.CarrierReleases,
		}, human)
		if call.dryRun {
			return 0
		}
		if !call.yes {
			confirmed, err := options.confirmation.prompt(call.command)
			if err != nil {
				markOutputFailureReported(call.stdout)
				return call.failure(operationFailure, humanFailureDiagnostic(err).WithPrefix(call.command+" failed: "))
			}
			if !confirmed {
				fmt.Fprintln(call.stderr, call.command, "canceled")
				return 1
			}
		}
	}

	execution := options.applyExecuteOptions
	execution.PlanWasDisclosed = call.output != requestedJSON
	result, err := applyworkflow.ExecuteWithOptions(options.context, plan, execution)
	if call.output == requestedJSON {
		payload := clipresent.ApplyResultJSONInput{
			Command: call.command, Handoff: handoff, NamedWorkOnly: true,
			ActionCount: result.ActionCount, StatefilePath: result.StatefilePath,
			LockOnly:             clipresent.LockOnlyResourcesFrom(result.LockOnly),
			PermissionProtection: result.PermissionProtection, ClaudeHookSettings: result.ClaudeHookSettings,
			Reconciliation: result.Reconciliation,
			ScriptChanges:  result.ScriptChanges,
			PathReleases:   plan.PathReleases, CarrierReleases: plan.CarrierReleases, PathReleaseProgress: result.PathReleaseProgress,
			ExecutionAttempted: result.ExecutionAttempted, RemainderAttempted: result.RemainderAttempted,
			CarrierAdoptionResults: result.CarrierAdoptionResults, Diagnostics: result.Diagnostics,
		}
		if err != nil {
			failure := applyworkflow.ClassifyFailure(err, result)
			payload.Failure = &failure
		}
		return call.jsonResult(clipresent.PrintApplyResultJSON(call.stdout, payload), err)
	}
	clipresent.PrintCarrierAdoptionResultsWithOptions(call.stdout, plan.Reconciliation.CarrierAdoptions(), result.CarrierAdoptionResults, err, result.ExecutionAttempted, human)
	if err != nil {
		clipresent.PrintReleases(call.stderr, result)
		clipresent.PrintScriptResults(call.stderr, result, true)
		if progress := result.PathReleaseProgress; progress.Attempted() && !progress.Settled() {
			fmt.Fprintln(call.stderr, "Release outcome uncertain. Inspect daem recover --dry-run before retrying.")
		}
		return call.failure(operationFailure, humanFailureDiagnostic(err).WithPrefix(call.command+" failed: "))
	}
	if err := clipresent.PrintApplyChangeResults(call.stdout, result, plan.Reconciliation); err != nil {
		return call.failure(operationFailure, humanFailureDiagnostic(err))
	}
	return 0
}
