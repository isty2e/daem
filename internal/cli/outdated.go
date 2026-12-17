package cli

import (
	"bytes"
	"fmt"
	"io"

	clipresent "github.com/isty2e/daem/internal/cli/present"

	workflowlock "github.com/isty2e/daem/internal/workflow/lock"
)

func prepareSourceUpdateInvocation(command string, args []string, stdout io.Writer, stderr io.Writer, options commandOptions) *preparedInvocation {
	flags := newCommandFlagSet([]string{command}, stderr)
	manifestPath := flags.String("manifest", "", "path to daem.toml")
	var dryRun, check bool
	if command == "outdated" {
		flags.BoolVar(&check, "check", false, "exit non-zero when the selected versions can advance")
	} else {
		flags.BoolVar(&dryRun, "dry-run", false, "preview selected versions without writing the lockfile")
	}
	flags.Bool("json", false, "emit structured JSON output")
	verbose := flags.Bool("verbose", false, "emit additional human-readable evidence")
	plan := prepareOperandArguments(flags, args, 2, goOptionSpelling)
	response := newCommandResponse(command, plan.output, stdout, stderr)

	return &preparedInvocation{response: response, execute: func() int {
		if commandHelpRequested(args) {
			printCommandUsage([]string{command}, stdout, 0)
			return 0
		}
		if err := plan.bind(flags); err != nil {
			return response.failure(usageFailure, flagBindingDiagnostic([]string{command}, err))
		}
		if err := validatePresentationFlags(command, plan.output == requestedJSON, *verbose, false); err != nil {
			return response.failure(usageFailure, humanFailureDiagnostic(err))
		}
		only, err := workflowlock.ParseUpdateResource(plan.positionals)
		if err != nil {
			return response.failure(usageFailure, humanFailureDiagnostic(err))
		}

		progress := newLockProgressRenderer(plan.output == requestedJSON, stderr, options)
		var result workflowlock.Result
		var prepared []byte
		if command == "outdated" {
			result, err = workflowlock.RunOutdated(options.context, workflowlock.OutdatedInput{
				ManifestPath: *manifestPath, Only: only, SourceEvents: progress.SourceSink(), LockEvents: progress.LockSink(),
			})
		} else {
			input := workflowlock.LockInput{ManifestPath: *manifestPath, DryRun: dryRun, SourceEvents: progress.SourceSink(), LockEvents: progress.LockSink()}
			if plan.output == requestedJSON {
				input.PrepareResult = func(result workflowlock.Result) error {
					var err error
					prepared, err = prepareLockResultJSON(command, result, dryRun)
					return err
				}
			}
			result, err = workflowlock.RunUpdate(options.context, input, only)
		}
		progress.Close()
		if err != nil {
			return response.failure(operationFailure, humanFailureDiagnostic(err).WithPrefix(command+" failed: ").WithGuidance(lockWorkflowGuidance(*manifestPath, err)...))
		}
		delta := result.Comparison()
		if delta == nil {
			return response.failure(operationFailure, clipresent.NewFailureDiagnostic(command+" failed: lock comparison is unavailable"))
		}
		if err := response.selectOrdinaryResult(); err != nil {
			return response.failure(operationFailure, humanFailureDiagnostic(err))
		}

		if plan.output == requestedJSON {
			if command == "outdated" {
				mode := "outdated"
				if check {
					mode = "check"
				}
				err = printLockComparisonJSON(stdout, command, mode, result)
			} else {
				_, err = io.Copy(stdout, bytes.NewReader(prepared))
			}
			if err != nil {
				return response.failure(operationFailure, humanFailureDiagnostic(err).WithPrefix(command+" failed: write json: "))
			}
		} else {
			var selected []string
			if only != nil {
				selected = []string{clipresent.ResourceReference(only.Kind(), only.Name())}
			}
			human := manifestHintOptions(*manifestPath, *verbose)
			if command == "outdated" {
				printOutdated(stdout, result, human, selected)
			} else {
				summary := lockSummary(result, dryRun)
				if dryRun {
					summary.NextCommand, _ = clipresent.ManifestCommand([]string{"update"}, result.ManifestPath, human, selected...)
				} else if !*verbose {
					summary.NextCommand, _ = clipresent.ManifestCommand([]string{"apply"}, result.ManifestPath, human, "--dry-run")
				}
				clipresent.PrintLockSummary(stdout, summary, human)
			}
		}
		if check && delta.HasChanges() {
			return 1
		}
		return 0
	}}
}

func printOutdated(stdout io.Writer, result workflowlock.Result, options clipresent.HumanOptions, selected []string) {
	delta := result.Comparison()
	if delta.HasChanges() {
		fmt.Fprintf(stdout, "outdated: source updates available: %s\n", humanDiagnosticText(result.LockfilePath))
		clipresent.PrintDeltaSummaryWithOptions(stdout, *delta, options)
		clipresent.PrintManifestCommand(stdout, "next: run ", []string{"update"}, result.ManifestPath, options, selected...)
		return
	}

	count := ""
	if len(selected) == 0 {
		count = " (" + clipresent.CountLabel(delta.Counts().Unchanged, "lock entry", "lock entries") + ")"
	}
	fmt.Fprintf(stdout, "outdated: selected source versions are current: %s%s\n", humanDiagnosticText(result.LockfilePath), count)
	if options.Verbose {
		clipresent.PrintDeltaSummaryWithOptions(stdout, *delta, options)
	}
}
