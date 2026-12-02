package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/buildidentity"
	clipresent "github.com/isty2e/daem/internal/cli/present"
	"github.com/isty2e/daem/internal/platformsupport"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	migrateworkflow "github.com/isty2e/daem/internal/workflow/migrate"
	platformworkflow "github.com/isty2e/daem/internal/workflow/platform"
	probeworkflow "github.com/isty2e/daem/internal/workflow/probe"
	recoverworkflow "github.com/isty2e/daem/internal/workflow/recover"
	refreshworkflow "github.com/isty2e/daem/internal/workflow/refresh"
)

// RunOptions describes one CLI invocation, including process-boundary capabilities and effect dependencies.
type RunOptions struct {
	Context               context.Context
	Stdin                 io.Reader
	Stdout                io.Writer
	Stderr                io.Writer
	StdinIsTerminal       bool
	StdoutIsTerminal      bool
	StderrIsTerminal      bool
	ReadConfirmationLine  func(context.Context, io.Reader, int) (string, error)
	ApplyExecuteOptions   applyworkflow.ExecuteOptions
	ProbeExecutor         probeworkflow.RuntimeProbeExecutor
	RecoverExecuteOptions recoverworkflow.ExecuteOptions
	RefreshPlanOptions    refreshworkflow.PlanOptions
	RefreshExecuteOptions refreshworkflow.ExecuteOptions
	PlatformObserver      platformworkflow.RuntimeObserver
	HelpWidth             int
}

type commandOptions struct {
	context               context.Context
	stderrIsTerminal      bool
	confirmation          confirmationBoundary
	applyExecuteOptions   applyworkflow.ExecuteOptions
	probeExecutor         probeworkflow.RuntimeProbeExecutor
	recoverExecuteOptions recoverworkflow.ExecuteOptions
	refreshPlanOptions    refreshworkflow.PlanOptions
	refreshExecuteOptions refreshworkflow.ExecuteOptions
	stateMigrationPlan    func(context.Context, migrateworkflow.StateInput) (*migrateworkflow.PreparedState, error)
	metadataMigrationPlan func(context.Context, migrateworkflow.MetadataInput) (*migrateworkflow.PreparedMetadata, error)
	platformAdmission     platformsupport.Admission
	platformObserver      platformworkflow.RuntimeObserver
	buildIdentity         buildidentity.Identity
}

type workspacePreflightScope uint8

const (
	workspacePreflightBypass workspacePreflightScope = iota
	workspacePreflightWholeCommand
	workspacePreflightSelectedSubject
)

type commandWorkspacePreflight struct {
	scope    workspacePreflightScope
	subjects []string
}

// commandRuntimeCatalog is the ingress authority for dispatch and workspace-runtime
// preflight. Product support and release verification are independent.
var commandRuntimeCatalog = map[string]commandWorkspacePreflight{
	"--help":    {},
	"--version": {},
	"-h":        {},
	"add": {
		scope: workspacePreflightSelectedSubject,
		subjects: []string{
			"extension", "instruction", "hook", agentConfigSubject, "mcp-server", "skill", "skill-group",
		},
	},
	"replace":  {scope: workspacePreflightSelectedSubject, subjects: []string{agentConfigSubject, "instruction", "skill", "hook-asset", "hook", "mcp-server"}},
	"apply":    {scope: workspacePreflightWholeCommand},
	"attach":   {scope: workspacePreflightSelectedSubject, subjects: []string{"extension"}},
	"doctor":   {},
	"help":     {},
	"import":   {scope: workspacePreflightWholeCommand},
	"init":     {scope: workspacePreflightWholeCommand},
	"list":     {},
	"lock":     {scope: workspacePreflightWholeCommand},
	"migrate":  {scope: workspacePreflightWholeCommand},
	"outdated": {scope: workspacePreflightWholeCommand},
	"probe":    {},
	"recover":  {scope: workspacePreflightWholeCommand},
	"refresh":  {scope: workspacePreflightWholeCommand},
	"remove": {
		scope:    workspacePreflightSelectedSubject,
		subjects: []string{"extension", "instruction", "hook", agentConfigSubject, "mcp-server", "skill"},
	},
	"status": {},
	"unmanage": {
		scope:    workspacePreflightSelectedSubject,
		subjects: []string{"extension", agentConfigSubject},
	},
	"version": {},
}

type stableOutputWriter struct {
	output          io.Writer
	err             error
	failureReported bool
}

type stableOutputWriteError struct {
	writer *stableOutputWriter
}

func (*stableOutputWriteError) Error() string {
	return "command output could not be written"
}

func (writer *stableOutputWriter) failure() error {
	if writer == nil || writer.err == nil {
		return nil
	}
	return &stableOutputWriteError{writer: writer}
}

func (writer *stableOutputWriter) Write(content []byte) (int, error) {
	if writer.err != nil {
		return 0, writer.failure()
	}
	count, err := writer.output.Write(content)
	if err == nil && count != len(content) {
		err = io.ErrShortWrite
	}
	if err != nil {
		writer.err = err
		return count, writer.failure()
	}
	return count, nil
}

// RunWithOptions executes the CLI with explicit process streams, terminal facts, and confirmation-read capability.
func RunWithOptions(args []string, options RunOptions) int {
	ctx := options.Context
	if ctx == nil {
		ctx = context.Background()
	}
	providedStdout := options.Stdout
	stdout := providedStdout
	var stableOutput *stableOutputWriter
	if stdout != nil {
		stableOutput = &stableOutputWriter{output: stdout}
		stdout = stableOutput
	} else {
		stdout = io.Discard
	}
	providedStderr := options.Stderr
	stderr := providedStderr
	if stderr == nil {
		stderr = io.Discard
	}
	commandInvocation := commandOptions{
		context:          ctx,
		stderrIsTerminal: providedStderr != nil && options.StderrIsTerminal,
		confirmation: confirmationBoundary{
			context:              ctx,
			input:                options.Stdin,
			promptOutput:         stderr,
			readLine:             options.ReadConfirmationLine,
			inputIsTerminal:      options.Stdin != nil && options.StdinIsTerminal,
			disclosureIsTerminal: providedStdout != nil && options.StdoutIsTerminal,
			promptIsTerminal:     providedStderr != nil && options.StderrIsTerminal,
			disclosureError: func() error {
				return stableOutput.failure()
			},
		},
		applyExecuteOptions:   options.ApplyExecuteOptions,
		probeExecutor:         options.ProbeExecutor,
		recoverExecuteOptions: options.RecoverExecuteOptions,
		refreshPlanOptions:    options.RefreshPlanOptions,
		refreshExecuteOptions: options.RefreshExecuteOptions,
		platformAdmission:     platformsupport.Current(),
		platformObserver:      options.PlatformObserver,
		buildIdentity:         buildidentity.Current(),
	}

	if len(args) == 0 {
		printUsage(stderr, options.HelpWidth)
		return 2
	}

	exitCode := runCommand(args, stdout, stderr, options, commandInvocation)
	if stableOutput != nil && stableOutput.err != nil && !stableOutput.failureReported {
		fmt.Fprintln(stderr, "output failed: command output could not be written")
	}
	if stableOutput != nil && stableOutput.err != nil && exitCode == 0 {
		return 1
	}
	return exitCode
}

func markOutputFailureReported(output io.Writer) {
	if stable, ok := output.(*stableOutputWriter); ok && stable.err != nil {
		stable.failureReported = true
	}
}

func runCommand(args []string, stdout io.Writer, stderr io.Writer, options RunOptions, commandInvocation commandOptions) int {
	if _, recognized := commandRuntimeCatalog[args[0]]; !recognized {
		fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		fmt.Fprintln(stderr, "next: run daem help")
		return 2
	}
	prepared := prepareInvocation(args, stdout, stderr, commandInvocation)
	if diagnostic, rejected := platformRefusal(args, commandInvocation); rejected {
		if prepared != nil {
			return prepared.response.failure(operationFailure, diagnostic)
		}
		fmt.Fprintln(stderr, diagnostic.HumanText())
		return 1
	}
	if prepared != nil {
		return prepared.execute()
	}

	switch args[0] {
	case "add":
		return runAdd(commandInvocation.context, args[1:], stdout, stderr)
	case "attach":
		return runAttach(args[1:], stdout, stderr)
	case "list":
		return runList(args[1:], stdout, stderr, commandInvocation)
	case "migrate":
		return runMigrate(args[1:], stdout, stderr, commandInvocation)
	case "probe":
		return runProbe(args[1:], stdout, stderr, commandInvocation)
	case "refresh":
		return runRefresh(args[1:], stdout, stderr, commandInvocation)
	case "remove":
		return runRemove(commandInvocation.context, args[1:], stdout, stderr)
	case "replace":
		if commandHelpRequested(args[1:]) {
			printCommandUsage([]string{"replace"}, stdout, options.HelpWidth)
			return 0
		}
		fmt.Fprintln(stderr, "replace requires a supported resource kind and one declaration id")
		printCommandHelpHint(stderr, []string{"replace"})
		return 2
	case "unmanage":
		return runUnmanage(commandInvocation.context, args[1:], stdout, stderr)
	case "version":
		return runVersion(args[1:], stdout, stderr, options, commandInvocation)
	case "--version":
		return runVersionAlias(args[1:], stdout, stderr, commandInvocation)
	case "help", "-h", "--help":
		if args[0] == "help" && len(args) > 1 {
			if printCommandUsage(args[1:], stdout, options.HelpWidth) {
				return 0
			}
			fmt.Fprintf(stderr, "unknown help topic %q\n", strings.Join(args[1:], " "))
			printNearestHelpHint(stderr, args[1:])
			return 2
		}
		if len(args) > 1 {
			fmt.Fprintf(stderr, "unexpected argument %q\n", args[1])
			return 2
		}
		printUsage(stdout, options.HelpWidth)
		return 0
	default:
		fmt.Fprintf(stderr, "command %q is registered without an implementation\n", args[0])
		return 1
	}
}

func runVersion(args []string, stdout io.Writer, stderr io.Writer, options RunOptions, commandInvocation commandOptions) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		printCommandUsage([]string{"version"}, stdout, options.HelpWidth)
		return 0
	}

	plan := prepareVersionArguments(args)
	response := newCommandResponse("version", plan.output, stdout, stderr)
	if plan.err != nil {
		diagnostic := clipresent.NewFailureDiagnostic(plan.err.Error())
		return response.failure(usageFailure, diagnostic)
	}

	err := response.ordinaryResult(func() error {
		if plan.output == requestedJSON {
			return clipresent.PrintVersionJSON(stdout, commandInvocation.buildIdentity)
		}
		return clipresent.PrintVersion(stdout, commandInvocation.buildIdentity)
	})
	if err != nil {
		return response.failure(operationFailure, humanFailureDiagnostic(err).WithPrefix("version failed: "))
	}
	return 0
}

func runVersionAlias(args []string, stdout io.Writer, stderr io.Writer, commandInvocation commandOptions) int {
	if len(args) != 0 {
		fmt.Fprintf(stderr, "unexpected argument %q\n", args[0])
		return 2
	}
	if err := clipresent.PrintVersion(stdout, commandInvocation.buildIdentity); err != nil {
		fmt.Fprintf(stderr, "version failed: %s\n", humanDiagnosticError(err))
		return 1
	}
	return 0
}

func platformRefusal(args []string, options commandOptions) (clipresent.FailureDiagnostic, bool) {
	if !requiresWorkspaceRuntime(args) || commandInvocationRequestsHelp(args[1:]) {
		return clipresent.FailureDiagnostic{}, false
	}
	assessment, err := options.assessPlatform()
	if err != nil {
		return humanFailureDiagnostic(err).WithPrefix(args[0] + " failed: observe platform runtime: "), true
	}
	if err := assessment.RequireWorkspaceRuntime(); err != nil {
		diagnostic := humanFailureDiagnostic(err).WithPrefix(args[0] + " failed: ")
		if doctor, guidanceErr := clipresent.CommandGuidance([]string{"daem", "doctor"}, ""); guidanceErr == nil {
			diagnostic = diagnostic.WithGuidance(doctor)
		}
		return diagnostic, true
	}
	return clipresent.FailureDiagnostic{}, false
}

func (options commandOptions) assessPlatform() (platformsupport.PlatformAssessment, error) {
	return platformworkflow.Assess(options.context, options.platformAdmission, options.platformObserver)
}

func humanDiagnosticText(value string) string {
	return clipresent.Escape(value)
}

func humanDiagnosticError(err error) string {
	return humanFailureDiagnostic(err).HumanText()
}

func humanFailureDiagnostic(err error) clipresent.FailureDiagnostic {
	var outputFailure *stableOutputWriteError
	if errors.As(err, &outputFailure) {
		if outputFailure.writer != nil && outputFailure.writer.err != nil {
			outputFailure.writer.failureReported = true
		}
		return clipresent.NewFailureDiagnostic(outputFailure.Error())
	}
	return clipresent.FailureDiagnosticFromError(err)
}

func requiresWorkspaceRuntime(args []string) bool {
	if len(args) == 0 {
		return false
	}
	policy, recognized := commandRuntimeCatalog[args[0]]
	if !recognized {
		return false
	}
	return policy.requires(args[1:])
}

func (policy commandWorkspacePreflight) requires(args []string) bool {
	switch policy.scope {
	case workspacePreflightWholeCommand:
		return true
	case workspacePreflightSelectedSubject:
		return len(args) > 0 && slices.Contains(policy.subjects, args[0])
	default:
		return false
	}
}

func commandInvocationRequestsHelp(args []string) bool {
	return commandHelpRequested(args) || (len(args) > 0 && args[0] == "help")
}

func printNearestHelpHint(output io.Writer, path []string) {
	for length := len(path) - 1; length > 0; length-- {
		if _, ok := helpTopic(path[:length]); ok {
			fmt.Fprintf(output, "next: run daem help %s\n", strings.Join(path[:length], " "))
			return
		}
	}
	fmt.Fprintln(output, "next: run daem help")
}

func helpTopic(path []string) ([]string, bool) {
	var sink strings.Builder
	if printCommandUsage(path, &sink, 80) {
		return path, true
	}
	return nil, false
}
