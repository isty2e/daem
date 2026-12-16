package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"

	clipresent "github.com/isty2e/daem/internal/cli/present"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
)

const maximumVerboseApplyFailureEvidenceRunes = 4_096

type applyFailureStage string

const (
	applyFailurePlanning     applyFailureStage = "planning"
	applyFailureProjection   applyFailureStage = "projection"
	applyFailureDiff         applyFailureStage = "diff"
	applyFailureConfirmation applyFailureStage = "confirmation"
	applyFailureExecution    applyFailureStage = "execution"
	applyFailureDiagnostics  applyFailureStage = "diagnostics"
	applyFailureOutput       applyFailureStage = "output"
)

type applyJSONRenderers struct {
	plan   func(io.Writer, clipresent.PlanJSONInput) error
	result func(io.Writer, clipresent.ApplyResultJSONInput) error
}

func prepareApplyInvocation(args []string, stdout io.Writer, stderr io.Writer, options commandOptions, renderJSON applyJSONRenderers) *preparedInvocation {
	flags := newCommandFlagSet([]string{"apply"}, stderr)

	var targetValues targetFlagValues
	manifestPath := flags.String("manifest", "", "path to daem.toml")
	dryRun := flags.Bool("dry-run", false, "compute and print actions without writing")
	showDiff := flags.Bool("diff", false, "show file content diffs with --dry-run")
	flags.Bool("json", false, "emit structured JSON output")
	verbose := flags.Bool("verbose", false, "emit additional human-readable evidence")
	yes := flags.Bool("yes", false, "bypass confirmation when applying mutations")
	ignore := flags.Bool("ignore", false, "leave conflicting outputs unchanged and apply independent work")
	manageExisting := flags.Bool("manage-existing", false, "record exact-match unmanaged outputs as managed without writing those outputs")
	flags.Var(&targetValues, "target", "target to reconcile; may be repeated")
	var resources, keys []string
	flags.Func("only", "apply the named managed output (kind/name); repeatable", func(value string) error {
		resources = append(resources, value)
		return nil
	})
	flags.Func("key", "select an exact RFC 6901 key in one agent-config output; repeatable", func(value string) error {
		keys = append(keys, value)
		return nil
	})
	var expectedFingerprint string
	flags.Func("expect-plan", "require the fingerprint from the named apply preview", func(value string) error {
		decoded, err := hex.DecodeString(value)
		if expectedFingerprint != "" || err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != value {
			return fmt.Errorf("provide one complete apply preview fingerprint")
		}
		expectedFingerprint = value
		return nil
	})
	arguments := prepareGoArguments(flags, args)
	response := newCommandResponse("apply", arguments.output, stdout, stderr)

	return &preparedInvocation{response: response, execute: func() int {
		if commandHelpRequested(args) {
			printCommandUsage([]string{"apply"}, stdout, 0)
			return 0
		}
		if err := arguments.bind(flags); err != nil {
			return response.failure(usageFailure, flagBindingDiagnostic([]string{"apply"}, err))
		}

		if flags.NArg() != 0 {
			return response.failure(usageFailure, unexpectedArgumentDiagnostic(flags.Arg(0), targetValues))
		}

		if *dryRun && *yes {
			return response.failure(usageFailure, clipresent.NewFailureDiagnostic("apply failed: --dry-run and --yes are mutually exclusive"))
		}
		if *showDiff && !*dryRun {
			return response.failure(usageFailure, clipresent.NewFailureDiagnostic("apply failed: --diff requires --dry-run"))
		}
		if err := validatePresentationFlags("apply", arguments.output == requestedJSON, *verbose, *showDiff); err != nil {
			return response.failure(usageFailure, humanFailureDiagnostic(err))
		}
		if arguments.output == requestedJSON && !*dryRun && !*yes {
			return response.failure(usageFailure, clipresent.NewFailureDiagnostic("apply failed: --json requires --dry-run or --yes"))
		}

		namedSelection, err := applyworkflow.ParseNamedSelection(resources, keys)
		if err != nil {
			return response.failure(usageFailure, humanFailureDiagnostic(err))
		}

		if expectedFingerprint != "" && (!*yes || len(resources) == 0) {
			return response.failure(usageFailure, clipresent.NewFailureDiagnostic("apply failed: --expect-plan requires --yes and --only"))
		}

		if *ignore && len(resources) != 0 {
			return response.failure(usageFailure, clipresent.NewFailureDiagnostic("apply failed: --ignore cannot be combined with --only"))
		}
		interactiveConfirmation := !*dryRun && !*yes
		conflictPolicy := applyworkflow.StrictConflicts
		switch {
		case *ignore:
			conflictPolicy = applyworkflow.IgnoreConflicts
		case interactiveConfirmation && len(resources) == 0:
			conflictPolicy = applyworkflow.OfferConflicts
		}
		if interactiveConfirmation && !options.confirmation.allowsInteractiveAuthorization() {
			printInteractiveConfirmationRequired(stderr, "apply", "apply")
			fmt.Fprintln(stderr, "next: run daem apply --dry-run first, then rerun with --yes when the plan is acceptable")
			return 2
		}

		if *dryRun {
			planning, err := applyworkflow.PlanDryRun(options.context, applyworkflow.CommandInput{
				ManifestPath:           *manifestPath,
				LockfilePath:           "",
				TargetValues:           targetValues.strings(),
				NamedSelection:         namedSelection,
				ConflictPolicy:         conflictPolicy,
				RelationObservations:   options.applyExecuteOptions.RelationObservations,
				ManageUnmanagedMatches: *manageExisting,
			})
			if err != nil {
				failure := applyworkflow.ClassifyFailure(err, planning.CommandResult)
				if arguments.output != requestedJSON && planning.ReconciliationReady && failure.Reason() == applyworkflow.FailureReasonApplyRefused {
					fmt.Fprintln(stdout, "Apply preview (not executable):")
					humanOptions := clipresent.HumanOptions{Verbose: *verbose}
					printApplyPreviewPlan(stdout, planning.CommandResult, nil, humanOptions)
					clipresent.PrintDiagnosticsWithOptions(stdout, planning.Diagnostics, humanOptions)
				}
				return response.failure(operationFailure, applyFailureDiagnostic(*manifestPath, err, applyFailurePlanning, planning.CommandResult, *verbose).WithPrefix("apply preview failed: ").WithGuidance(applyWorkflowGuidance(*manifestPath, planning.CommandResult, err)...))
			}
			defer planning.Close()
			mcpStatuses, err := clipresent.MCPStatusesFrom(planning.MCPProjections)
			if err != nil {
				return failApplyProjection(response, err, *verbose)
			}

			if arguments.output == requestedJSON {
				jsonInput := clipresent.PlanJSONInput{
					ClaudeHookSettings:   planning.ClaudeHookSettings,
					PermissionProtection: planning.PermissionProtection,
					RecoveryCleanup:      planning.RecoveryCleanup,
					Command:              "apply",
					Mode:                 "dry-run",
					NamedWorkOnly:        planning.NamedWorkOnly,
					DeferredOutputs:      planning.DeferredOutputs,
					Fingerprint:          planning.PreviewFingerprint,
					LockfilePath:         planning.LockfilePath,
					LockOnly:             clipresent.LockOnlyResourcesFrom(planning.LockOnly),
					Reconciliation:       planning.Reconciliation,
					ScriptChanges:        planning.ScriptChanges,
					PathReleases:         planning.PathReleases, CarrierReleases: planning.CarrierReleases,
					Diagnostics: planning.Diagnostics,
					MCPStatuses: mcpStatuses,
				}
				exitCode := 0
				if planning.Reconciliation.HasErrors() {
					exitCode = 1
				}
				return finishPreparedApplyJSON(response, exitCode, func(output io.Writer) error {
					return renderJSON.plan(output, jsonInput)
				})
			}

			if err := response.selectOrdinaryResult(); err != nil {
				return response.failure(operationFailure, humanFailureDiagnostic(err))
			}
			humanOptions := clipresent.HumanOptions{Verbose: *verbose}
			printApplyPreviewPlan(stdout, planning.CommandResult, mcpStatuses, humanOptions)
			if planning.Reconciliation.HasLockReadinessErrors() {
				printLockCommandHint(stdout, planning.ManifestPath, *manifestPath)
			}
			clipresent.PrintDiagnosticsWithOptions(stdout, planning.Diagnostics, humanOptions)
			if clipresent.PrintReconciliationGuidance(stdout, planning.Reconciliation, planning.ManifestPath, planning.AgentConfigDeclarations) {
				printReconciliationInspectionHint(stdout, planning.ManifestPath, *manifestPath, targetValues, *verbose)
			}
			if planning.Reconciliation.HasErrors() {
				return 1
			}
			if *showDiff {
				diffs, err := applyworkflow.BuildDiffs(options.context, planning)
				if err != nil {
					printApplyFailure(stderr, err, applyFailureDiff, applyworkflow.CommandResult{}, *verbose)
					return 1
				}
				if err := clipresent.PrintDryRunDiffs(
					options.context,
					stdout,
					clipresent.DryRunDiffReportFrom(diffs),
				); err != nil {
					printApplyFailure(stderr, err, applyFailureDiff, applyworkflow.CommandResult{}, *verbose)
					return 1
				}
			}

			return 0
		}

		readinessPlanning, err := applyworkflow.PlanWrite(options.context, applyworkflow.CommandInput{
			ManifestPath:           *manifestPath,
			LockfilePath:           "",
			TargetValues:           targetValues.strings(),
			NamedSelection:         namedSelection,
			ConflictPolicy:         conflictPolicy,
			ExpectedFingerprint:    expectedFingerprint,
			RelationObservations:   options.applyExecuteOptions.RelationObservations,
			ManageUnmanagedMatches: *manageExisting,
		})
		if err != nil {
			if arguments.output == requestedJSON && readinessPlanning.ReconciliationReady {
				mcpStatuses, statusErr := clipresent.MCPStatusesFrom(readinessPlanning.MCPProjections)
				if statusErr != nil {
					return failApplyProjection(response, statusErr, false)
				}
				failure := applyworkflow.ClassifyFailure(err, readinessPlanning.CommandResult)
				jsonInput := clipresent.ApplyResultJSONInput{
					ActionCount:          0,
					NamedWorkOnly:        readinessPlanning.NamedWorkOnly,
					DeferredOutputs:      readinessPlanning.DeferredOutputs,
					ClaudeHookSettings:   readinessPlanning.ClaudeHookSettings,
					PermissionProtection: readinessPlanning.PermissionProtection,
					StatefilePath:        readinessPlanning.StatefilePath,
					LockOnly:             clipresent.LockOnlyResourcesFrom(readinessPlanning.LockOnly),
					Reconciliation:       readinessPlanning.Reconciliation,
					ScriptChanges:        readinessPlanning.ScriptChanges,
					PathReleases:         readinessPlanning.PathReleases, CarrierReleases: readinessPlanning.CarrierReleases,
					MCPStatuses: mcpStatuses,
					Diagnostics: readinessPlanning.Diagnostics,
					Failure:     &failure,
				}
				return finishPreparedApplyJSON(response, 1, func(output io.Writer) error {
					return renderJSON.result(output, jsonInput)
				})
			}
			if arguments.output == requestedJSON {
				return response.failure(operationFailure, applyFailureDiagnostic(*manifestPath, err, applyFailurePlanning, readinessPlanning.CommandResult, false).WithPrefix("apply failed: ").WithGuidance(applyWorkflowGuidance(*manifestPath, readinessPlanning.CommandResult, err)...))
			}
			if readinessPlanning.ReconciliationReady {
				if selectErr := response.selectOrdinaryResult(); selectErr != nil {
					return response.failure(operationFailure, humanFailureDiagnostic(selectErr))
				}
			}
			diagnostic := applyFailureDiagnostic(*manifestPath, err, applyFailurePlanning, readinessPlanning.CommandResult, *verbose)
			fmt.Fprintln(stderr, diagnostic.WithPrefix("apply failed: ").HumanText())
			if readinessPlanning.ReconciliationReady {
				clipresent.PrintApplyDeferrals(stderr, "Conflicts left unchanged", readinessPlanning.DeferredOutputs)
				clipresent.PrintActionPlanWithOptions(
					stderr,
					"apply",
					clipresent.HumanPlanInput{
						Reconciliation:     readinessPlanning.Reconciliation,
						ScriptChanges:      readinessPlanning.ScriptChanges,
						ClaudeHookSettings: readinessPlanning.ClaudeHookSettings,
						PathReleases:       readinessPlanning.PathReleases, CarrierReleases: readinessPlanning.CarrierReleases,
					},
					clipresent.HumanOptions{Verbose: *verbose},
				)
				clipresent.PrintCarrierReconciliationWithOptions(stderr, readinessPlanning.Reconciliation, clipresent.HumanOptions{Verbose: *verbose})
			}
			printApplyWorkflowHints(stderr, *manifestPath, readinessPlanning.CommandResult, err)
			if readinessPlanning.ReconciliationReady && clipresent.PrintReconciliationGuidance(stderr, readinessPlanning.Reconciliation, readinessPlanning.ManifestPath, readinessPlanning.AgentConfigDeclarations) {
				printReconciliationInspectionHint(stderr, readinessPlanning.ManifestPath, *manifestPath, targetValues, *verbose)
			}
			if readinessPlanning.ReconciliationReady && readinessPlanning.Reconciliation.HasLockReadinessErrors() {
				printLockCommandHint(stderr, readinessPlanning.ManifestPath, *manifestPath)
			}
			return 1
		}
		defer readinessPlanning.Close()
		mcpStatuses, err := clipresent.MCPStatusesFrom(readinessPlanning.MCPProjections)
		if err != nil {
			return failApplyProjection(response, err, *verbose)
		}
		if arguments.output == requestedJSON {
			if err := renderJSON.result(io.Discard, clipresent.ApplyResultJSONInput{
				ClaudeHookSettings:   readinessPlanning.ClaudeHookSettings,
				PermissionProtection: readinessPlanning.PermissionProtection,
				RecoveryCleanup:      readinessPlanning.RecoveryCleanup,
				Reconciliation:       readinessPlanning.Reconciliation,
				ScriptChanges:        readinessPlanning.ScriptChanges,
				PathReleases:         readinessPlanning.PathReleases, CarrierReleases: readinessPlanning.CarrierReleases,
				DeferredOutputs: readinessPlanning.DeferredOutputs,
			}); err != nil {
				return failApplyProjection(response, err, false)
			}
		}
		// Reserve the result before disclosing the plan or entering execution.
		if err := response.selectOrdinaryResult(); err != nil {
			return response.failure(operationFailure, humanFailureDiagnostic(err))
		}

		humanOptions := clipresent.HumanOptions{Verbose: *verbose}
		if arguments.output != requestedJSON && readinessPlanning.NamedWorkOnly {
			fmt.Fprintln(stdout, "Apply scope: named outputs only")
		}
		ignoreNewConflicts := *ignore
		if interactiveConfirmation {
			clipresent.PrintRecoveryCleanup(stdout, readinessPlanning.RecoveryCleanup)
			clipresent.PrintPermissionProtection(stdout, readinessPlanning.PermissionProtection)
			clipresent.PrintLockOnlyResourceSummary(stdout, clipresent.LockOnlyResourcesFrom(readinessPlanning.LockOnly))
			clipresent.PrintApplyChangesWithOptions(stdout, clipresent.HumanPlanInput{
				ClaudeHookSettings: readinessPlanning.ClaudeHookSettings,
				Reconciliation:     readinessPlanning.Reconciliation,
				ScriptChanges:      readinessPlanning.ScriptChanges,
				PathReleases:       readinessPlanning.PathReleases, CarrierReleases: readinessPlanning.CarrierReleases,
				MCPStatuses: mcpStatuses,
			}, humanOptions)
			clipresent.PrintDiagnosticsWithOptions(stdout, readinessPlanning.Diagnostics, humanOptions)
			clipresent.PrintApplyDeferrals(stdout, "Conflicts to leave unchanged", readinessPlanning.DeferredOutputs)
			if applyConfirmationRequired(readinessPlanning.CommandResult) || len(readinessPlanning.DeferredOutputs) != 0 {
				var confirmed bool
				var err error
				if conflictPolicy == applyworkflow.OfferConflicts && len(readinessPlanning.DeferredOutputs) != 0 {
					choice, promptErr := options.confirmation.chooseConflictDeferral("Apply ready work and leave these conflicts unchanged")
					confirmed, err = choice != applyworkflow.StopForConflicts, promptErr
					ignoreNewConflicts = choice == applyworkflow.IgnoreNewConflicts
				} else {
					confirmed, err = options.confirmation.prompt("apply")
				}
				if err != nil {
					markOutputFailureReported(stdout)
					printApplyFailure(stderr, err, applyFailureConfirmation, applyworkflow.CommandResult{}, *verbose)
					return 1
				}
				if !confirmed {
					fmt.Fprintln(stderr, "apply canceled")
					return 1
				}
			}
		}
		if !interactiveConfirmation && arguments.output != requestedJSON {
			clipresent.PrintDiagnosticsWithOptions(stdout, readinessPlanning.Diagnostics, humanOptions)
			clipresent.PrintApplyCarrierPlanWithOptions(stdout, readinessPlanning.Reconciliation, humanOptions)
			clipresent.PrintDelegateActionsWithOptions(stdout, readinessPlanning.Reconciliation.Delegates(), humanOptions)
		}

		progress := newApplyProgressRenderer(arguments.output == requestedJSON, stderr, options)
		executeOptions := options.applyExecuteOptions
		executeOptions.ExecuteEvents = progress.Sink()
		executeOptions.PlanWasDisclosed = interactiveConfirmation || expectedFingerprint != ""
		executeOptions.ResolveNewConflicts = nil
		if interactiveConfirmation && conflictPolicy == applyworkflow.OfferConflicts {
			executeOptions.ResolveNewConflicts = func(_ context.Context, newlyDeferred []applyworkflow.DeferredOutput) (applyworkflow.ConflictChoice, error) {
				if ignoreNewConflicts {
					return applyworkflow.IgnoreNewConflicts, nil
				}
				progress.Close()
				clipresent.PrintApplyDeferrals(stdout, "New conflicts since approval", newlyDeferred)
				return options.confirmation.chooseConflictDeferral("Leave these new conflicts unchanged and continue")
			}
		}
		executeOptions.RelationOrderRiskAuthorizer = nil
		if interactiveConfirmation {
			executeOptions.RelationOrderRiskAuthorizer = newRelationOrderRiskAuthorizer(
				stdout,
				options.confirmation,
				progress.Close,
				humanOptions,
			)
		}
		result, err := applyworkflow.ExecuteWithOptions(options.context, readinessPlanning, executeOptions)
		progress.Close()
		delegateAttemptInputs := clipresent.DelegateAttemptInputsFrom(result.DelegateAttempts)
		if err != nil {
			if arguments.output == requestedJSON {
				failure := applyworkflow.ClassifyFailure(err, result)
				jsonInput := clipresent.ApplyResultJSONInput{
					CarrierHandoffProgress: result.CarrierHandoffProgress,
					RecoveryCleanup:        result.RecoveryCleanup,
					ActionCount:            result.ActionCount,
					NamedWorkOnly:          result.NamedWorkOnly,
					DeferredOutputs:        result.DeferredOutputs,
					PermissionProtection:   result.PermissionProtection,
					StatefilePath:          result.StatefilePath,
					LockOnly:               clipresent.LockOnlyResourcesFrom(result.LockOnly),
					Reconciliation:         result.Reconciliation,
					ScriptChanges:          result.ScriptChanges,
					PathReleases:           readinessPlanning.PathReleases, CarrierReleases: readinessPlanning.CarrierReleases,
					PathReleaseProgress:    result.PathReleaseProgress,
					RemainderAttempted:     result.RemainderAttempted,
					ClaudeHookSettings:     result.ClaudeHookSettings,
					ExecutionAttempted:     result.ExecutionAttempted,
					CarrierAdoptionResults: result.CarrierAdoptionResults,
					RelationOrderResults:   result.RelationOrderResults,
					HostRouteAttempts:      result.HostRouteAttempts,
					MCPStatuses:            mcpStatuses,
					Diagnostics:            result.Diagnostics,
					Failure:                &failure,
				}
				jsonInput.DelegateAttempts = delegateAttemptInputs
				if jsonErr := renderJSON.result(stdout, jsonInput); jsonErr != nil {
					return failApplyJSONOutput(response, jsonErr, result)
				}
				return 1
			}
			clipresent.PrintApplyDeferrals(stderr, "Conflicts left unchanged", result.DeferredOutputs)
			clipresent.PrintRecoveryCleanup(stderr, result.RecoveryCleanup)
			clipresent.PrintReleases(stderr, result)
			clipresent.PrintScriptResults(stderr, result, true)
			if progress := result.PathReleaseProgress; progress.Attempted() && !progress.Settled() {
				fmt.Fprintln(stderr, "Management release not confirmed. Check daem recover --dry-run before retrying.")
			} else if progress.Settled() && !result.RemainderAttempted && len(readinessPlanning.Reconciliation.MutatingDecisions()) != 0 {
				fmt.Fprintln(stderr, "The remaining output changes were not attempted.")
			}
			clipresent.PrintDelegateAttemptsWithOptions(stderr, delegateAttemptInputs, humanOptions)
			clipresent.PrintCarrierHandoffProgressWithOptions(stderr, result.Reconciliation, result.CarrierHandoffProgress, humanOptions)
			clipresent.PrintCarrierReconciliationAdoptionResultsWithOptions(
				stderr,
				result.Reconciliation,
				result.CarrierAdoptionResults,
				err,
				result.RemainderAttempted,
				humanOptions,
			)
			clipresent.PrintRelationOrderResultsWithOptions(stderr, result.RelationOrderResults, humanOptions)
			if !*verbose {
				clipresent.PrintApplyCarrierRecordRetirements(stderr, result.CarrierRecordRetirements)
			}
			if presentErr := clipresent.PrintApplyHostAttemptsWithOptions(stderr, result.HostRouteAttempts, readinessPlanning.Reconciliation, result.Reconciliation, humanOptions); presentErr != nil {
				printApplyFailure(stderr, presentErr, applyFailureDiagnostics, result, *verbose)
			}
			diagnostic := applyFailureDiagnostic(*manifestPath, err, applyFailureExecution, result, *verbose)
			fmt.Fprintln(stderr, diagnostic.WithPrefix("apply failed: ").HumanText())
			if clipresent.PrintReconciliationFailureGuidance(stderr, result.Reconciliation, result.ManifestPath, result.AgentConfigDeclarations) {
				printReconciliationInspectionHint(stderr, result.ManifestPath, *manifestPath, targetValues, *verbose)
			}
			return 1
		}

		if arguments.output == requestedJSON {
			jsonInput := clipresent.ApplyResultJSONInput{
				CarrierHandoffProgress: result.CarrierHandoffProgress,
				RecoveryCleanup:        result.RecoveryCleanup,
				ActionCount:            result.ActionCount,
				NamedWorkOnly:          result.NamedWorkOnly,
				DeferredOutputs:        result.DeferredOutputs,
				PermissionProtection:   result.PermissionProtection,
				StatefilePath:          result.StatefilePath,
				LockOnly:               clipresent.LockOnlyResourcesFrom(result.LockOnly),
				Reconciliation:         result.Reconciliation,
				ScriptChanges:          result.ScriptChanges,
				PathReleases:           readinessPlanning.PathReleases, CarrierReleases: readinessPlanning.CarrierReleases,
				PathReleaseProgress:    result.PathReleaseProgress,
				RemainderAttempted:     result.RemainderAttempted,
				ClaudeHookSettings:     result.ClaudeHookSettings,
				ExecutionAttempted:     result.ExecutionAttempted,
				CarrierAdoptionResults: result.CarrierAdoptionResults,
				RelationOrderResults:   result.RelationOrderResults,
				HostRouteAttempts:      result.HostRouteAttempts,
				Diagnostics:            result.Diagnostics,
			}
			jsonInput.DelegateAttempts = delegateAttemptInputs
			if err := renderJSON.result(stdout, jsonInput); err != nil {
				return failApplyJSONOutput(response, err, result)
			}
			return 0
		}

		clipresent.PrintApplyDeferrals(stdout, "Conflicts left unchanged", result.DeferredOutputs)
		clipresent.PrintRecoveryCleanup(stdout, result.RecoveryCleanup)
		if *verbose {
			fmt.Fprintf(stdout, "applied: %s\n", clipresent.CountLabel(result.ActionCount, "action", "actions"))
		}
		clipresent.PrintCarrierHandoffProgressWithOptions(stdout, result.Reconciliation, result.CarrierHandoffProgress, humanOptions)
		if !interactiveConfirmation {
			clipresent.PrintPermissionProtection(stdout, result.PermissionProtection)
		}
		clipresent.PrintCarrierReconciliationAdoptionResultsWithOptions(
			stdout,
			result.Reconciliation,
			result.CarrierAdoptionResults,
			nil,
			result.ExecutionAttempted,
			humanOptions,
		)
		var presentErr error
		if *verbose {
			clipresent.PrintRelationOrderResultsWithOptions(stdout, result.RelationOrderResults, humanOptions)
			clipresent.PrintReleases(stdout, result)
			clipresent.PrintScriptResults(stdout, result, false)
			clipresent.PrintPlanResultWithOptions(stdout, result.Reconciliation, humanOptions, result.DeferredOutputs)
			presentErr = clipresent.PrintHostRouteAttemptsWithOptions(stdout, result.HostRouteAttempts, humanOptions)
		} else {
			presentErr = clipresent.PrintApplyChangeResults(stdout, result, readinessPlanning.Reconciliation)
		}
		if presentErr != nil {
			printApplyFailure(stderr, presentErr, applyFailureDiagnostics, result, *verbose)
			return 1
		}
		clipresent.PrintDelegateAttemptsWithOptions(stdout, delegateAttemptInputs, humanOptions)
		clipresent.PrintLockOnlyResourceSummary(stdout, clipresent.LockOnlyResourcesFrom(result.LockOnly))
		if *verbose {
			fmt.Fprintf(stdout, "statefile: %s\n", humanDiagnosticText(result.StatefilePath))
		}

		return 0
	}}
}

func finishPreparedApplyJSON(response *commandResponse, exitCode int, render func(io.Writer) error) int {
	// Prepare the complete document without touching stdout. Selection is
	// irrevocable once delivery is attempted, even if the writer accepts nothing.
	var payload bytes.Buffer
	if err := render(&payload); err != nil {
		return failApplyProjection(response, err, false)
	}
	if err := response.ordinaryResult(func() error {
		_, err := payload.WriteTo(response.stdout)
		return err
	}); err != nil {
		return failApplyJSONOutput(response, err, applyworkflow.CommandResult{})
	}
	return exitCode
}

func failApplyProjection(response *commandResponse, err error, verbose bool) int {
	diagnostic := applyFailureDiagnostic("", err, applyFailureProjection, applyworkflow.CommandResult{}, verbose)
	return response.failure(operationFailure, diagnostic.WithPrefix("apply failed: "))
}

func failApplyJSONOutput(response *commandResponse, err error, result applyworkflow.CommandResult) int {
	markOutputFailureReported(response.stdout)
	printApplyFailure(response.stderr, err, applyFailureOutput, result, false)
	return 1
}

func printApplyFailure(
	output io.Writer,
	err error,
	stage applyFailureStage,
	result applyworkflow.CommandResult,
	verbose bool,
) {
	fmt.Fprintln(output, applyFailureDiagnostic("", err, stage, result, verbose).WithPrefix("apply failed: ").HumanText())
}

func applyFailureDiagnostic(
	requestedManifestPath string,
	err error,
	stage applyFailureStage,
	result applyworkflow.CommandResult,
	verbose bool,
) clipresent.FailureDiagnostic {
	diagnostic, reason := applyFailurePrimary(stage, err, result, requestedManifestPath != "")
	diagnostic = diagnostic.WithPermissionProtection(result.PermissionProtection)
	stateGuidance, missingState := clipresent.MissingStateEvidenceGuidance(err)
	var instruction string
	switch reason {
	case applyworkflow.FailureReasonApplyRefused:
		instruction = applyworkflow.ClassifyFailure(err, result).NativeSupportRepairInstruction()
	case applyworkflow.FailureReasonRelationOrderRiskExpanded:
		instruction = "inspect a fresh dry-run with daem apply --dry-run, then rerun interactively to authorize the updated extension order"
	case applyworkflow.FailureReasonInterruptedApply:
		diagnostic = diagnostic.WithGuidance(applyRecoverGuidance(result.ManifestPath, requestedManifestPath, "first"))
	case applyworkflow.FailureReasonInterruptedApplyFileSetFence:
		diagnostic = diagnostic.WithGuidance(applyRecoverGuidance(result.ManifestPath, requestedManifestPath, "first; the file-set fence remains after recover and is not cleared by it"))
	case applyworkflow.FailureReasonJournalCleanupIncomplete:
		diagnostic = diagnostic.WithGuidance(applyRecoverGuidance(result.ManifestPath, requestedManifestPath, "to finish journal cleanup"))
	case applyworkflow.FailureReasonJournalCleanupFileSetFence:
		diagnostic = diagnostic.WithGuidance(applyRecoverGuidance(result.ManifestPath, requestedManifestPath, "to finish journal cleanup; the file-set fence remains afterward"))
	case applyworkflow.FailureReasonInterruptedFileSetTransaction:
		if !missingState {
			instruction = "retry the interrupted declaration edit before apply; for an older extension handoff, use the originating version"
		}
	case applyworkflow.FailureReasonFileSetEvidenceInvalid:
		instruction = "preserve and repair the invalid file-set evidence before apply or recover"
	case applyworkflow.FailureReasonAbandonedFileSetResidue:
		instruction = "preserve the reported residue for analysis; do not retry apply or delete reserved names by prefix"
	case applyworkflow.FailureReasonFileSetFenceCensusLimit:
		instruction = "inspect or reduce StateDir entries so the bounded file-set census can complete"
	case applyworkflow.FailureReasonFileSetAccessUnprovable:
		instruction = "restore StateDir access and identity before apply or recover"
	case applyworkflow.FailureReasonMCPBackendTransition:
		instruction = applyworkflow.ClassifyFailure(err, result).MCPBackendRepairInstruction()
	}
	if instruction != "" {
		diagnostic = diagnostic.WithGuidance(clipresent.InstructionGuidance(instruction))
	}
	if missingState {
		diagnostic = diagnostic.WithGuidance(stateGuidance...)
	} else if verbose && err != nil {
		diagnostic = diagnostic.WithGuidance(clipresent.BoundedEvidenceGuidance(err, maximumVerboseApplyFailureEvidenceRunes, "apply failure evidence: "))
	}
	return diagnostic
}

func applyRecoverGuidance(manifestPath, requestedManifestPath, purpose string) clipresent.Guidance {
	if manifestPath == "" {
		manifestPath = requestedManifestPath
	}
	if manifestPath != "" {
		argv := clipresent.ManifestCommandArguments([]string{"recover"}, manifestPath, manifestHintOptions(requestedManifestPath, false), "--dry-run")
		// Recovery-barrier diagnostics are path-neutral. A selector that needs
		// an explicit local path remains manual advice, not disclosed argv.
		if !slices.Contains(argv, "--manifest") {
			if guidance, err := clipresent.CommandGuidance(argv, purpose); err == nil {
				return guidance
			}
		}
	}
	return clipresent.InstructionGuidance("run daem recover --dry-run " + purpose)
}

func applyFailurePrimary(stage applyFailureStage, err error, result applyworkflow.CommandResult, explicitManifest bool) (clipresent.FailureDiagnostic, applyworkflow.FailureReason) {
	cancelled := errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
	if cancelled || stage == applyFailurePlanning || stage == applyFailureExecution {
		failure := applyworkflow.ClassifyFailure(err, result)
		if !cancelled && failure.Phase() == applyworkflow.FailurePhasePreflight {
			if diagnostic, globalMetadata := clipresent.GlobalMetadataFailureDiagnostic(err); globalMetadata {
				return diagnostic, failure.Reason()
			}
			if diagnostic, missing := clipresent.MissingStateFailureDiagnostic(err); missing {
				return diagnostic, failure.Reason()
			}
		}
		if !cancelled && stage == applyFailurePlanning {
			if cause, ok := applyInputErrorCause(err, failure); ok {
				return clipresent.FailureDiagnosticFromError(cause), failure.Reason()
			}
			if failure.Phase() == applyworkflow.FailurePhasePreflight && failure.Reason() == applyworkflow.FailureReasonApplyRefused {
				if detail, selected := applyworkflow.SelectionRefusalDetail(err); selected {
					return clipresent.NewFailureDiagnostic(detail), failure.Reason()
				}
				if diagnostic, mismatch := claudeHookProfileDiagnostic(err); mismatch {
					return diagnostic, failure.Reason()
				}
				if diagnostic, native := clipresent.NativePlanningFailureDiagnostic(err); native {
					return diagnostic, failure.Reason()
				}
			}
			if declaration, stale := failure.StaleAgentConfigSource(); stale {
				instruction := "from the same directory and environment, run daem lock --dry-run. If the changes are expected, run daem lock, then preview apply again."
				if explicitManifest {
					instruction = "from the same directory and environment, run daem lock --dry-run with the same --manifest argument. If the changes are expected, run daem lock with that argument, then preview apply again."
				}
				resource := clipresent.ResourceReference(declaration.Kind(), declaration.Name())
				return clipresent.NewFailureDiagnostic("the lockfile no longer matches " + resource).
					WithGuidance(clipresent.InstructionGuidance(instruction)), failure.Reason()
			}
		}
		diagnostic := clipresent.NewFailureDiagnostic(failure.PrimaryDetail())
		if stage == applyFailureExecution {
			if path := failure.SELinuxLabelDestination(); path != "" {
				diagnostic = diagnostic.WithGuidance(clipresent.FilePathNote("affected file", path))
			}
			if path := failure.RollbackSELinuxLabelDestination(); path != "" {
				diagnostic = diagnostic.WithGuidance(clipresent.FilePathNote("rollback file", path))
			}
			if failure.SELinuxRecoveryIncomplete() {
				command := "run daem recover --dry-run"
				if explicitManifest {
					command += " with the same --manifest argument"
				}
				diagnostic = diagnostic.WithGuidance(clipresent.InstructionGuidance(command + " to inspect the recovery journal"))
			}
		}
		return diagnostic, failure.Reason()
	}
	switch stage {
	case applyFailureProjection:
		return clipresent.NewFailureDiagnostic("apply result projection failed"), applyworkflow.FailureReasonApplyRefused
	case applyFailureDiff:
		return clipresent.NewFailureDiagnostic("apply diff could not be generated"), applyworkflow.FailureReasonApplyRefused
	case applyFailureConfirmation:
		return clipresent.NewFailureDiagnostic("apply confirmation failed"), applyworkflow.FailureReasonApplyRefused
	case applyFailureDiagnostics:
		return clipresent.NewFailureDiagnostic("apply diagnostics could not be rendered"), applyworkflow.FailureReasonApplyIncomplete
	case applyFailureOutput:
		return clipresent.NewFailureDiagnostic("apply output could not be written"), applyworkflow.FailureReasonApplyIncomplete
	default:
		return clipresent.NewFailureDiagnostic("apply was refused before effects"), applyworkflow.FailureReasonApplyRefused
	}
}

func applyInputErrorCause(err error, failure applyworkflow.Failure) (error, bool) {
	if failure.Phase() != applyworkflow.FailurePhasePreflight {
		return nil, false
	}
	switch failure.Reason() {
	case applyworkflow.FailureReasonApplyRefused, applyworkflow.FailureReasonLockfileUnavailable:
		return applyworkflow.InputErrorCause(err)
	default:
		return nil, false
	}
}

func newRelationOrderRiskAuthorizer(
	output io.Writer,
	confirmation confirmationBoundary,
	closeProgress func(),
	humanOptions clipresent.HumanOptions,
) applyworkflow.RelationOrderRiskAuthorizer {
	return func(
		_ context.Context,
		expansion applyworkflow.RelationOrderRiskExpansion,
	) (bool, error) {
		if closeProgress != nil {
			closeProgress()
		}
		fmt.Fprintf(
			output,
			"extension order changed after carrier updates: %s\n",
			clipresent.CountLabel(expansion.AddedRiskCount(), "new precedence risk", "new precedence risks"),
		)
		clipresent.PrintRelationOrderRiskDeltasWithOptions(
			output,
			expansion.Deltas(),
			humanOptions,
		)
		return confirmation.prompt("updated apply plan")
	}
}

func applyConfirmationRequired(planning applyworkflow.CommandResult) bool {
	if len(planning.PathReleases)+len(planning.CarrierReleases) != 0 || len(planning.RecoveryCleanup) != 0 || len(planning.Reconciliation.NativeNarrowings()) != 0 || len(planning.Reconciliation.MutatingDecisions()) != 0 {
		return true
	}
	for _, action := range planning.Reconciliation.Relations() {
		if action.InvokesHostRoute() {
			return true
		}
	}
	for _, decision := range planning.Reconciliation.RelationOrders() {
		if decision.RequiresMutation() {
			return true
		}
	}
	for _, action := range planning.Reconciliation.CarrierAdoptions() {
		if action.StateOnly() {
			return true
		}
	}
	for _, action := range planning.Reconciliation.CarrierAbsences() {
		if action.RequiresConfirmation() {
			return true
		}
	}
	for _, action := range planning.Reconciliation.Delegates() {
		if action.SchedulesAttempt() {
			return true
		}
	}
	return false
}

func printApplyWorkflowHints(
	output io.Writer,
	manifestPath string,
	result applyworkflow.CommandResult,
	err error,
) {
	for _, guidance := range applyInputWorkflowGuidance(manifestPath, result, err) {
		fmt.Fprintln(output, guidance.HumanText())
	}
}

func applyInputWorkflowGuidance(manifestPath string, result applyworkflow.CommandResult, err error) []clipresent.Guidance {
	var guidance []clipresent.Guidance
	selectedManifest := result.ManifestPath
	if selectedManifest == "" {
		selectedManifest = manifestPath
	}
	failure := applyworkflow.ClassifyFailure(err, result)
	if cause, ok := applyInputErrorCause(err, failure); ok {
		if _, recognized := clipresent.RecognizedInputDiagnostic(cause); !recognized {
			switch {
			case errors.Is(cause, applyworkflow.ErrReadLockfile) && errors.Is(cause, fs.ErrNotExist):
				guidance = append(guidance, manifestCommandGuidance([]string{"lock"}, selectedManifest, manifestHintOptions(manifestPath, false)))
			case errors.Is(cause, fs.ErrNotExist):
				if init, present := missingManifestInitGuidance(selectedManifest, cause); present {
					guidance = append(guidance, init)
				}
			default:
				guidance = append(guidance, clipresent.InstructionGuidance("correct the reported manifest or lockfile input, then retry"))
			}
		}
	}
	if failure.Reason() == applyworkflow.FailureReasonApplyRefused && errors.Is(err, targetselection.ErrInvalid) {
		guidance = append(guidance, targetSelectionGuidance(selectedManifest, manifestPath)...)
	}
	return guidance
}
