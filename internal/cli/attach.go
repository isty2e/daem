package cli

import (
	"fmt"
	"io"

	clipresent "github.com/isty2e/daem/internal/cli/present"
	"github.com/isty2e/daem/internal/workflow/attach"
)

func runAttach(args []string, stdout, stderr io.Writer) int {
	if handled, code := handleGroupHelp("attach", args, stdout, stderr); handled {
		return code
	}
	fmt.Fprintf(stderr, "unknown attach subject %s\n", clipresent.Quote(args[0]))
	printCommandHelpHint(stderr, []string{"attach"})
	return 2
}

func prepareAttachExtensionInvocation(args []string, stdout, stderr io.Writer, options commandOptions) *preparedInvocation {
	path := []string{"attach", "extension"}
	flags := newCommandFlagSet(path, stderr)
	manifest := flags.String("manifest", "", "path to daem.toml")
	home := flags.String("original-home", "", "original Codex home of the selected records")
	dryRun := flags.Bool("dry-run", false, "show the selected records and observations without writing")
	flags.Bool("json", false, "emit structured dry-run output")
	arguments := prepareAuthoringArguments(flags, args, len(args))
	response := newCommandResponse("attach extension", arguments.output, stdout, stderr)

	return &preparedInvocation{response: response, execute: func() int {
		if commandHelpRequested(args) {
			printCommandUsage(path, stdout, 0)
			return 0
		}
		ids, err := arguments.operands()
		if err != nil {
			return response.failure(usageFailure, authoringArgumentDiagnostic(path, err, args))
		}
		if err := arguments.bind(flags); err != nil {
			return response.failure(usageFailure, flagBindingDiagnostic(path, err))
		}
		if len(ids) == 0 || *home == "" {
			diagnostic := clipresent.NewFailureDiagnostic("attach extension requires at least one extension id and --original-home")
			return response.failure(usageFailure, diagnostic.WithGuidance(commandHelpGuidance(path)))
		}
		asJSON := arguments.output == requestedJSON
		if asJSON && !*dryRun {
			return response.failure(usageFailure, clipresent.NewFailureDiagnostic("attach extension: --json requires --dry-run"))
		}

		prepared, err := attach.Prepare(options.context, attach.Request{
			ManifestPath: *manifest, OriginalHome: *home, IDs: ids,
		})
		if err != nil {
			return response.failure(operationFailure, humanFailureDiagnostic(err).WithPrefix("attach extension failed: "))
		}
		plan := prepared.Disclosure()
		count := plan.AttachCount()
		if !*dryRun && plan.Eligible() && count != 0 && !options.confirmation.allowsInteractiveAuthorization() {
			return response.failure(usageFailure, clipresent.NewFailureDiagnostic("recording an original Codex home requires terminal confirmation; use --dry-run to inspect the records"))
		}

		report, err := clipresent.FormatCodexAttachment(plan, asJSON)
		if err != nil {
			return response.failure(operationFailure, humanFailureDiagnostic(err).WithPrefix("attach extension failed: disclose records: "))
		}
		if err := response.ordinaryResult(func() error {
			_, err := io.WriteString(stdout, report)
			return err
		}); err != nil {
			return response.failure(operationFailure, humanFailureDiagnostic(err).WithPrefix("attach extension failed: write report: "))
		}
		if !plan.Eligible() {
			return 1
		}
		if *dryRun || count == 0 {
			return 0
		}

		confirmed, err := options.confirmation.prompt("attaching these Codex records")
		if err != nil {
			printConfirmationFailure(stderr, "attach extension", err)
			return 1
		}
		if !confirmed {
			fmt.Fprintln(stderr, "Codex attachment canceled")
			return 1
		}
		if err := prepared.Commit(options.context); err != nil {
			return response.failure(operationFailure, humanFailureDiagnostic(err).WithPrefix("attach extension failed: "))
		}
		if _, err := fmt.Fprintf(stdout, "Attached %d Codex management record(s).\n", count); err != nil {
			return response.failure(operationFailure, humanFailureDiagnostic(err).WithPrefix("Codex records attached, but writing the result failed: "))
		}
		return 0
	}}
}
