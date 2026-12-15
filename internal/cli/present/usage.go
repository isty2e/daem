package clipresent

import (
	"fmt"
	"io"
	"strings"
)

const defaultHelpWidth = 80

// UsageContext contains dynamic facts needed to render static CLI help.
type UsageContext struct {
	SupportedTargets          string
	ImportTargets             string
	MCPAuthoringTargets       string
	MCPAuthoringScopes        string
	MCPAuthoringPlacements    string
	MCPRuntimeProbeTargets    string
	MCPRuntimeProbeScopes     string
	MCPRuntimeProbePlacements string
	Width                     int
}

type helpPage struct {
	Path      string
	Usage     string
	Summary   string
	Sections  []helpSection
	Examples  []string
	Reference string
}

type helpSection struct {
	Title string
	Rows  []helpRow
}

type helpRow struct {
	Label string
	Text  string
}

// PrintUsage renders concise root command discovery.
func PrintUsage(output io.Writer, context UsageContext) {
	width := helpWidth(context.Width)
	lines := []string{
		"daem - manage declarative agent environments",
		"Usage: daem <command> [options]",
		"Start, edit and resolve",
		"  init       Create a starter manifest.",
		"  import     Build desired state from existing agent files.",
		"  add        Add a resource and refresh the lockfile.",
		"  remove     Remove desired state and refresh the lockfile.",
		"  unmanage   Exclude resources and keep their recipes.",
		"  manage     Clear exclusions for supplied resources.",
		"  lock       Sync declarations and working inputs, keeping locked versions.",
		"  update     Advance all or selected source versions.",
		"  outdated   Check whether locked sources can advance.",
		"Inspect and diagnose",
		"  list       List declared resources or managed outputs.",
		"  status     Compare desired, locked, managed, and live state.",
		"  version    Show this executable's embedded build identity.",
		"  doctor     Check passive environment prerequisites.",
		"  probe      Run an explicitly authorized runtime check.",
		"Operate and reconcile",
		"  refresh    Refresh one explicitly selected host extension.",
		"  attach     Record the original home of a managed Codex plugin.",
		"  adopt      Record existing matches under local management.",
		"  release    Give up local management and keep installed content.",
		"  replace    Explicitly replace selected configuration values.",
		"  apply      Reconcile the locked environment.",
		"  recover    Recover an operation or finish journal cleanup.",
		"  migrate    Move legacy user-state authority without reinstalling.",

		"First project: daem init",
		"Existing setup: daem import --target <target>",
		"More help: daem help <command>",
	}
	printWrappedLines(output, lines, width)
}

// PrintCommandUsage renders help for one canonical command path.
func PrintCommandUsage(output io.Writer, path []string, context UsageContext) bool {
	page, ok := commandHelpPage(path, context)
	if !ok {
		return false
	}

	width := helpWidth(context.Width)
	printWrappedLines(output, []string{
		page.Path + " - " + page.Summary,
		"",
		"Usage: " + page.Usage,
	}, width)

	for _, section := range page.Sections {
		fmt.Fprintln(output)
		fmt.Fprintln(output, section.Title+":")
		for _, row := range section.Rows {
			printHelpRow(output, row, width)
		}
	}

	if len(page.Examples) != 0 {
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Examples:")
		for _, example := range page.Examples {
			printShellExample(output, example, width)
		}
	}

	if page.Reference != "" {
		fmt.Fprintln(output)
		printWrappedLines(output, []string{"Reference: " + page.Reference}, width)
	}
	return true
}

func printShellExample(output io.Writer, example string, width int) {
	const (
		firstIndent        = "  "
		continuationIndent = "    "
		shellContinuation  = " \\"
	)

	remaining := strings.TrimSpace(example)
	indent := firstIndent
	for len(indent)+len(remaining) > width {
		breakAt := shellExampleBreak(remaining, width-len(indent)-len(shellContinuation))
		if breakAt < 0 {
			break
		}
		fmt.Fprintln(output, indent+strings.TrimSpace(remaining[:breakAt])+shellContinuation)
		remaining = strings.TrimLeft(remaining[breakAt:], " \t")
		indent = continuationIndent
	}
	fmt.Fprintln(output, indent+remaining)
}

func shellExampleBreak(value string, limit int) int {
	best := -1
	singleQuoted := false
	doubleQuoted := false
	escaped := false
	for index := 0; index < len(value); index++ {
		character := value[index]
		if escaped {
			escaped = false
			continue
		}
		if character == '\\' && !singleQuoted {
			escaped = true
			continue
		}
		if character == '\'' && !doubleQuoted {
			singleQuoted = !singleQuoted
			continue
		}
		if character == '"' && !singleQuoted {
			doubleQuoted = !doubleQuoted
			continue
		}
		if (character == ' ' || character == '\t') && !singleQuoted && !doubleQuoted && index <= limit {
			best = index
		}
	}
	return best
}

func printHelpRow(output io.Writer, row helpRow, width int) {
	if row.Label == "" {
		printWrappedLines(output, []string{"  " + row.Text}, width)
		return
	}
	prefix := "  " + row.Label
	prefix += strings.Repeat(" ", max(1, 28-len(prefix)))
	printWrappedWithContinuation(output, prefix, row.Text, strings.Repeat(" ", len(prefix)), width)
}

func printWrappedLines(output io.Writer, lines []string, width int) {
	for _, line := range lines {
		indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
		printWrappedWithContinuation(output, indent, line[len(indent):], indent, width)
	}
}

func printWrappedWithContinuation(output io.Writer, prefix string, line string, continuation string, width int) {
	if line == "" || len(prefix)+len(line) <= width {
		fmt.Fprintln(output, prefix+line)
		return
	}

	current := prefix
	for word := range strings.FieldsSeq(strings.TrimSpace(line)) {
		candidate := current + word
		if current != prefix {
			candidate = current + " " + word
		}
		if current != prefix && len(candidate) > width {
			fmt.Fprintln(output, current)
			current = continuation + word
			continue
		}
		current = candidate
	}
	if current != "" {
		fmt.Fprintln(output, current)
	}
}

func helpWidth(width int) int {
	if width < 40 {
		return defaultHelpWidth
	}
	return width
}

const (
	manifestDocumentReference = "Manifest Reference for exhaustive declarative configuration."
	cliDocumentReference      = "CLI Reference for workspace selection, output, and exit behavior."
)

func commandHelpPage(path []string, context UsageContext) (helpPage, bool) {
	key := strings.Join(path, " ")
	page, ok := helpPages(context)[key]
	return page, ok
}

func helpPages(context UsageContext) map[string]helpPage {
	workspace := helpRow{"--manifest <path>", "Select a manifest explicitly. Otherwise use an existing ./daem.toml, then the user manifest; parent directories are not searched."}
	target := helpRow{"--target <target>", "Select one target; repeat for multiple targets. Values: " + context.SupportedTargets + ". Comma lists are not accepted."}
	scope := helpRow{"--scope <scope>", "Select project or global scope; repeat only where the command admits multiple scopes."}
	mcpAuthoringTarget := helpRow{"--target <target>", "Select one effective target. Values: " + context.MCPAuthoringTargets + "."}
	mcpAuthoringScope := helpRow{"--scope <scope>", "Select one effective scope. Values: " + context.MCPAuthoringScopes + "."}
	mcpProbeTarget := helpRow{"--target <target>", "Narrow the server to one runtime-probe target. Values: " + context.MCPRuntimeProbeTargets + "."}
	mcpProbeScope := helpRow{"--scope <scope>", "Narrow the server to one runtime-probe scope. Values: " + context.MCPRuntimeProbeScopes + "."}
	dryRun := helpRow{"--dry-run", "Preview without writing or launching runtime effects."}
	jsonOutput := helpRow{"--json", "Emit one schema-versioned JSON document. Mutually exclusive with --verbose."}
	jsonOutputWithDiff := helpRow{"--json", "Emit one schema-versioned JSON document. Mutually exclusive with --verbose and --diff."}
	verbose := helpRow{"--verbose", "Add bounded human-readable evidence. Mutually exclusive with --json."}
	diff := helpRow{"--diff", "Show content changes. Requires --dry-run and is mutually exclusive with --json."}
	check := helpRow{"--check", "Return non-zero when the command's clean predicate fails; output is unchanged."}
	yes := helpRow{"--yes", "Authorize non-interactive runtime effects after the same planning, stale-state, and authority checks."}
	updateNotes := []helpRow{
		{"", "Requires a lock matching the manifest. Use lock --dry-run to check working inputs."},
		{"", "Omit the resource to follow all moving Git refs and versioned S3 objects. Select one with kind/id or kind id: skill, instruction, hook_asset or agent-config."},
		{"", "A selected group member cannot move other members. Preview the whole update if the group changes together."},
	}
	pages := map[string]helpPage{
		"add": groupPage("daem add", "add a resource and refresh the lockfile", []helpRow{
			{"extension", "Host-native extension row."},
			{"instruction", "Instruction source rendered for selected agents."},
			{"hook", "Lifecycle hook command."},
			{"agent-config", "Coding-agent settings from a prepared source file."},
			{"mcp-server", "Standalone stdio MCP server."},
			{"skill", "One local or Git-backed skill."},
			{"skill-group", "Selected skills from one source root."},
		}, "Selector flags accept one token per occurrence; each resource help page states its admitted cardinality. Add writes by default; use --dry-run to preview."),
		"remove": groupPage("daem remove", "remove desired state and refresh the lockfile", []helpRow{
			{"extension", "Remove an extension row."},
			{"instruction", "Remove an instruction declaration."},
			{"hook", "Remove a hook declaration."},
			{"agent-config", "Remove an agent configuration declaration."},
			{"mcp-server", "Remove an MCP server row."},
			{"skill", "Remove a skill or skill-group resource."},
		}, "Omitted selectors remove an unambiguous whole resource. Remove writes by default; use --dry-run to preview."),
		"replace": groupPage("daem replace", "restore selected managed configuration", []helpRow{{"agent-config", "Restore locked keys or an explicitly selected dedicated file."}}, "Ordinary apply never gains replacement authority."),
		"replace agent-config": leaf("daem replace agent-config", "daem replace agent-config <id> [--manifest <path>] [--key <pointer> ... | --whole-document] [options]", "replace selected configuration using explicit consent", nil,
			[]helpRow{workspace, {"--key <pointer>", "Narrow the current declared atomic key set using RFC 6901; repeatable."}, {"--whole-document", "Restore the dedicated file of a document-owned declaration. Excludes --key."}, dryRun, {"--yes", "Execute only with --expect-plan from a reviewed dry-run."}, {"--expect-plan <fingerprint>", "Require the exact versioned semantic plan; requires --yes."}, diff, jsonOutputWithDiff, verbose},
			[]helpRow{{"", "Interactive execution shows selected current and declared values, then asks once. Noninteractive execution requires --yes --expect-plan."}, {"", "Replacement does not run host CLIs or modify other resources. --key cannot add undeclared keys or array elements."}},
			[]string{"daem replace agent-config preferences --dry-run --json", "daem replace agent-config preferences --key /tui/theme"}, cliDocumentReference),
		"attach": groupPage("daem attach", "record the original home of retained management records", []helpRow{
			{"extension", "Attach selected settled Codex plugin records."},
		}, "Attachment updates management records only. It does not install, move, or remove any plugin."),

		"migrate": {
			Path: "daem migrate", Usage: "daem migrate <subject>",
			Summary: "move management metadata without changing installed outputs",
			Sections: []helpSection{{Title: "Subjects", Rows: []helpRow{
				{"state", "Move the default user manifest's legacy state to XDG storage."},
				{"metadata", "Convert the reachable shared registries and participating State files."},
			}}},
			Examples: []string{"daem help migrate state", "daem help migrate metadata"}, Reference: cliDocumentReference,
		},
		"migrate state": leaf("daem migrate state", "daem migrate state [--manifest <path>] [--recover] [--dry-run|--yes] [--json]", "move legacy user-state authority without reinstalling", nil,
			[]helpRow{workspace, {"--recover", "Restore or finalize an interrupted state migration."}, dryRun, {"--yes", "Authorize metadata transfer or recovery without a terminal prompt."}, {"--json", "Emit one schema-versioned JSON document; requires --dry-run or --yes."}},
			[]helpRow{{"", "Only the default user manifest is eligible. Destination state must be absent; existing states are not merged."}, {"", "Execution requires terminal stdin/stdout/stderr or --yes. --dry-run and --yes are mutually exclusive."}, {"", "Managed output bytes and host packages are retained. Old local caches are not moved or deleted."}, {"", "Resolve old apply recovery first with recover --legacy-user-state."}},
			[]string{"daem migrate state --dry-run", "daem migrate state --yes", "daem migrate state --recover --dry-run"}, cliDocumentReference),
		"migrate metadata": leaf("daem migrate metadata", "daem migrate metadata [--manifest <path>] [--reference <path>|--recover|--baseline-tree <dir>] [--dry-run|--yes] [--json]", "convert management metadata without reinstalling", nil,
			[]helpRow{workspace, {"--reference", "Supply a path you assert was used for a recorded legacy identity; may be repeated."}, {"--recover", "Restore or finalize the recorded interrupted conversion."}, {"--baseline-tree", "Verify a legacy skill digest using this directory; update matching rows in the selected statefile only."}, dryRun, {"--yes", "Authorize the disclosed conversion or recovery without a terminal prompt."}, {"--json", "Emit one schema-versioned JSON document; requires --dry-run or --yes."}},
			[]helpRow{{"", "The default conversion covers the whole reachable registry cohort; another owner's unresolved evidence can block it."}, {"", "Lookup candidates do not replace recorded locators, re-key owners, or bypass qualification. Recovery uses the recorded selection, not new --reference candidates."}, {"", "Execution requires terminal stdin/stdout/stderr or --yes. --dry-run and --yes are mutually exclusive."}, {"", "Installed outputs and host packages are unchanged. This command does not relocate default-user State authority."}},
			[]string{"daem migrate metadata --dry-run", "daem migrate metadata --yes", "daem migrate metadata --recover --dry-run"}, cliDocumentReference),
		"list": groupPage("daem list", "enumerate declarations or output ownership", []helpRow{
			{"resources", "Declared resources and their stable keys."},
			{"outputs", "Managed outputs and conflicting live destinations."},
			{"paths", "Agent paths, config files, and delegated routes."},
		}, "Bare list is navigation only; select one inventory basis."),
		"probe": groupPage("daem probe", "run an explicitly authorized active check", []helpRow{
			{"mcp-server", "Launch one locked MCP command and test runtime dimensions."},
		}, "A bare probe never executes. Runtime effects require terminal stdin/stdout/stderr or --yes."),
		"refresh": groupPage("daem refresh", "refresh explicitly selected host state", []helpRow{
			{"extension", "Refresh one exact declared and locked extension relation."},
		}, "A bare refresh never executes. Runtime effects require terminal stdin/stdout/stderr or --yes."),

		"init": leaf("daem init", "daem init [--manifest <path>] [--force] [--dry-run] [--json|--verbose]", "create a starter manifest", nil,
			[]helpRow{workspace, {"--force", "Replace a regular file after entry-identity revalidation."}, dryRun, jsonOutput, verbose},
			[]helpRow{{"", "Without --manifest, create ./daem.toml; never fall back to the user manifest."}, {"", "Writes by default. --dry-run previews the exact destination and content."}},
			[]string{"daem init", "daem init --manifest ~/.config/daem/daem.toml"}, cliDocumentReference),
		"import": leaf("daem import", "daem import --target <target> [--target <target> ...] [options]", "build desired state from existing agent files", nil,
			[]helpRow{workspace, target, scope, {"--source-dir <path>", "Destination for copied instruction sources."}, {"--merge", "Merge into an existing selected manifest instead of creating a new one."}, dryRun, diff, jsonOutputWithDiff, verbose},
			[]helpRow{{"", "At least one --target is required. Import targets: " + context.ImportTargets + "."}, {"", "Extensions are imported only when daem can recover their exact install source; other observed extensions are reported and skipped."}, {"", "Without --manifest, non-merge import creates ./daem.toml; --merge uses existing-workspace selection."}, {"", "To capture selected values from a configuration file, use daem import agent-config <id>."}},
			[]string{"daem import --target codex", "daem import --target codex --target claude-code --dry-run --diff"}, cliDocumentReference),
		"import agent-config": leaf("daem import agent-config", "daem import agent-config <id> [--update-source | --target <target> --scope <scope> --config-path <path>] [options]", "capture selected settings from one configuration file into a local source", nil,
			[]helpRow{workspace, {"--update-source", "Update only existing declared source keys; missing values release keys."}, {"--target <target>", "One coding agent for initial capture."}, {"--scope <scope>", "Initial capture: a scope supported by the selected agent."}, {"--config-path <path>", "Initial file path relative to the agent's configuration root."}, {"--key <pointer>", "RFC 6901 selector; repeatable. Initial objects expand to atomic leaves."}, {"--ownership keys|document", "Initial keys (default) or explicit raw whole-document capture."}, {"--syntax <grammar>", "Initial profile-supported grammar override."}, {"--source-dir <path>", "Initial local source directory (default: manifest-name.d)."}, {"--merge", "Required for initial capture into an existing manifest."}, {"--source <path>", "Update into a new local source and switch reference; never overwrite a destination."}, dryRun, diff, jsonOutputWithDiff, verbose, {"--yes --expect-plan <fingerprint>", "Approve the named-file and plaintext-risk disclosure from the reviewed dry-run."}},
			[]helpRow{{"", "Only source/declaration artifacts change; host files, lock, state and ownership records do not."}, {"", "In-place updates edit a named source file, including its other readers. Only known selected-manifest readers are listed."}, {"", "Pending capture publication is previewed/recovered instead of starting a new capture. Recovery is terminal; review another dry-run afterward."}},
			[]string{"daem import agent-config pi-ui --target pi --scope global --config-path settings.json --key /quietStartup --merge --dry-run --diff", "daem import agent-config pi-ui --update-source --dry-run --json"}, cliDocumentReference),
		"lock": leaf("daem lock", "daem lock [--manifest <path>] [--dry-run] [--json|--verbose]", "synchronize the manifest and working inputs with the lockfile", nil,
			[]helpRow{workspace, dryRun, jsonOutput, verbose},
			[]helpRow{{"", "The lockfile is always daem.lock.toml beside the selected manifest."}, {"", "Keep existing version choices for unchanged sources. Use update to advance them."}, {"", "Preview uses the files as they stand without checking or clearing the workspace's local recovery records. A write checks recovery separately."}},
			[]string{"daem lock", "daem lock --dry-run --verbose"}, cliDocumentReference),
		"update": leaf("daem update", "daem update [<kind> <id>|<kind>/<id>] [--manifest <path>] [--dry-run] [--json|--verbose]", "write new source versions to the lockfile without applying them", nil,
			[]helpRow{workspace, dryRun, jsonOutput, verbose}, updateNotes,
			[]string{"daem update --dry-run", "daem update skill/review"}, cliDocumentReference),
		"outdated": leaf("daem outdated", "daem outdated [<kind> <id>|<kind>/<id>] [--manifest <path>] [--check] [--json|--verbose]", "preview the same source choices as update --dry-run", nil,
			[]helpRow{workspace, check, jsonOutput, verbose}, updateNotes,
			[]string{"daem outdated --check"}, cliDocumentReference),
		"status": leaf("daem status", "daem status [--manifest <path>] [--target <target> ...] [--check] [--diff] [--json|--verbose]", "compare desired, locked, managed, and live state", nil,
			[]helpRow{workspace, target, check, {"--diff", "Show observed managed differences (human output only)."}, jsonOutput, verbose},
			[]helpRow{{"", "Omitted --target inspects every effective target represented by desired state."}},
			[]string{"daem status", "daem status --target codex --check --json"}, cliDocumentReference),
		"version": leaf("daem version", "daem version [--json]", "show this executable's embedded build identity", nil,
			[]helpRow{{"--json", "Emit the schema-versioned executable identity document."}},
			[]helpRow{{"", "This command is offline, reads no workspace, and is available on every buildable platform."}},
			[]string{"daem version", "daem version --json"}, cliDocumentReference),
		"apply": leaf("daem apply", "daem apply [--manifest <path>] [--target <target> ...] [options]", "reconcile the locked environment", nil,
			[]helpRow{workspace, target, {"--ignore", "Leave conflicting outputs unchanged and apply independent work."}, {"--only <kind/name>", "Select an instruction, skill, or agent-config output; repeatable."}, {"--key <pointer>", "Select exact keys of one named agent-config (RFC 6901); repeatable."}, {"--expect-plan <fingerprint>", "Bind --only and --yes to the reviewed JSON preview."}, {"--manage-existing", "Record exact-match unmanaged outputs or eligible external carriers as managed."}, dryRun, yes, diff, jsonOutputWithDiff, verbose},
			[]helpRow{{"", "Bare apply requires terminal stdin/stdout/stderr, discloses effects to stdout, then prompts on stderr."}, {"", "Non-interactive apply requires --yes. --json requires --dry-run or --yes."}, {"", "Confirmed apply can clear verified recovery records that only need cleanup, then checks the apply plan again. Preview only reports the cleanup."}, {"", "All admitted host and delegated routes are ordinary selected apply work."}, {"", "After extension install or removal, apply rereads order. New managed/foreign precedence changes require fresh interactive confirmation."}},
			[]string{"daem apply --dry-run --diff", "daem apply --target codex --yes --json", "daem apply --target pi --only instruction/project --dry-run"}, cliDocumentReference),
		"recover": leaf("daem recover", "daem recover [--manifest <path>] [[--legacy-user-state] [--baseline-tree <dir>]|--declarations|--release-output-ownership] [--dry-run|--yes] [--json|--verbose]", "settle one interrupted operation or release output ownership after state loss", nil,
			[]helpRow{workspace, {"--declarations", "Settle only the selected manifest and default lockfile transaction."}, {"--legacy-user-state", "Select the default user manifest's former local state for apply recovery."}, {"--release-output-ownership", "If the selected state file is missing, release its settled output ownership without changing host files."}, {"--baseline-tree", "Read a directory to verify a legacy skill digest in the active journal."}, dryRun, yes, jsonOutput, verbose},
			[]helpRow{{"", "Bare recover requires terminal stdin/stdout/stderr and confirms after stdout disclosure."}, {"", "Non-interactive recovery requires --yes. --json requires --dry-run or --yes."}, {"", "Cleanup-only recovery never reads or mutates host, statefile, or ownership data."}},
			[]string{"daem recover --dry-run", "daem recover --declarations --dry-run", "daem recover --release-output-ownership --dry-run"}, cliDocumentReference),
		"doctor": leaf("daem doctor", "daem doctor [--manifest <path>] [--target <target> ...|--all-targets] [--json|--verbose]", "check passive environment prerequisites", nil,
			[]helpRow{workspace, target, {"--all-targets", "Check every supported target; mutually exclusive with --target."}, jsonOutput, verbose},
			[]helpRow{{"", "With no selectors, use manifest targets when available; otherwise check all supported target environments."}, {"", "Doctor never launches host CLIs, package managers, plugins, MCP servers, credential helpers, or network probes."}},
			[]string{"daem doctor", "daem doctor --all-targets --verbose"}, cliDocumentReference),
	}

	addAuthoringPages(pages, workspace, target, scope, dryRun, diff, jsonOutputWithDiff, verbose, manifestDocumentReference)
	addRemovalPages(pages, workspace, target, scope, dryRun, diff, jsonOutputWithDiff, verbose, manifestDocumentReference)
	addInventoryPages(pages, workspace, target, jsonOutput, verbose, cliDocumentReference)
	pages["add mcp-server"] = leaf("daem add mcp-server", "daem add mcp-server <name> <command> [--arg <value> ...] [options]", "add a standalone stdio MCP server and refresh the lockfile",
		[]helpRow{{"<name>", "Stable MCP server name."}, {"<command>", "Portable executable token; shell command strings are rejected."}},
		[]helpRow{{"--arg <value>", "Ordered argv entry; repeat to preserve ordering and duplicates."}, {"--env-from <CHILD=SOURCE>", "Variable names, not values; repeat for each mapping. SOURCE uses [A-Z_][A-Z0-9_]*."}, workspace, mcpAuthoringTarget, mcpAuthoringScope, dryRun, diff, jsonOutputWithDiff, verbose},
		[]helpRow{
			{"", "Admitted target/scope pairs: " + context.MCPAuthoringPlacements + "."},
			{"", "Target omission succeeds only when the manifest identifies one admitted row."},
			{"", "For Pi, add writes the shared form without selecting a runtime. Existing Pi declarations keep their recorded form."},
			{"", "Only an existing legacy Adapter context can cause add to declare a missing pi-mcp-adapter provider."},
			{"", "Environment mappings follow the selected placement's rules. Repeating add requires the complete matching map; it does not edit existing servers."},
			{"", "Explicit backends and non-stdio transports are manifest-only. Writes by default."},
		},
		[]string{"daem add mcp-server context7 npx --arg -y --arg @upstash/context7-mcp", "daem add mcp-server local-mcp local-mcp-server --target codex --dry-run"}, manifestDocumentReference)
	pages["probe mcp-server"] = leaf("daem probe mcp-server", "daem probe mcp-server <name> [--manifest <path>] [--target <target>] [--scope <scope>] [options]", "launch one locked MCP command and test runtime dimensions",
		[]helpRow{{"<name>", "Locked MCP server name; target and scope are needed only when the name is ambiguous."}},
		[]helpRow{workspace, mcpProbeTarget, mcpProbeScope, {"--timeout <duration>", "Positive probe timeout such as 30s."}, dryRun, yes, jsonOutput, verbose},
		[]helpRow{{"", "Admitted target/scope pairs: " + context.MCPRuntimeProbePlacements + "."}, {"", "Bare probe requires terminal stdin/stdout/stderr and confirms after stdout disclosure."}, {"", "Non-interactive execution requires --yes."}, {"", "The probe is observational and never mutates manifest, lockfile, ownership, or host configuration."}},
		[]string{"daem probe mcp-server context7 --dry-run", "daem probe mcp-server context7 --target opencode --scope project --yes"}, cliDocumentReference)
	pages["refresh extension"] = leaf("daem refresh extension", "daem refresh extension <id> [--manifest <path>] [--target <target>] [--scope <scope>] [--timeout <duration>] [options]", "refresh one exact declared and locked extension relation",
		[]helpRow{{"<id>", "Exact declared extension id; no bulk or wildcard selection."}},
		[]helpRow{workspace, {"--target <target>", "Require the selected extension to use this exact target."}, {"--scope <scope>", "Require the selected extension to use this exact scope."}, {"--timeout <duration>", "Host-command timeout from 1s through 1h; default 10m."}, dryRun, yes, jsonOutput, verbose},
		[]helpRow{{"", "Refresh never rewrites the manifest, lockfile, or managed ownership."}, {"", "Bare execution requires terminal stdin/stdout/stderr and confirms after complete stdout disclosure."}, {"", "Non-interactive execution requires --yes. JSON mutation writes its authorization disclosure to stderr and one final result document to stdout."}, {"", "The timeout bounds only the delegated host process, not planning, confirmation, observation, or history persistence."}, {"", "A required observer must prove the exact relation before and after execution; an admitted no-observer route reports attempted_unverified."}},
		[]string{"daem refresh extension context7 --dry-run", "daem refresh extension formatter --target opencode --scope project --yes"}, cliDocumentReference)
	pages["attach extension"] = leaf("daem attach extension", "daem attach extension <id> ... --original-home <path> [--manifest <path>] [--dry-run [--json]]", "record the original Codex home of selected retained plugins",
		[]helpRow{{"<id>", "Exact id of a retained global Codex plugin record. Select one or more."}},
		[]helpRow{{"--original-home <path>", "Required. Relative paths start at the manifest directory."}, workspace, dryRun, {"--json", "Emit one JSON report for --dry-run."}},
		[]helpRow{{"", "No current declaration or lockfile entry is required."}, {"", "New attachments need an exact plugin entry and no unfinished work. A record already attached at that home is left unchanged. Confirm new attachments once in a terminal."}, {"", "Only management metadata changes. Future apply can manage or remove the selected plugins at the recorded home."}},
		[]string{"daem attach extension documents --original-home \"$HOME/.codex\" --dry-run"}, cliDocumentReference)
	operands := []helpRow{
		{"<kind>", "instruction, skill, hook, hook_asset, mcp-server, extension or agent-config."},
		{"<id> ...", "One or more literal IDs of that kind, or one kind/id reference. Put -- before an ID starting with '-'."},
	}
	key := helpRow{"--key <pointer>", "One non-root JSON Pointer for one key-owned agent-config. Omit for the whole resource."}
	policyOptions := []helpRow{workspace, target, scope, key, dryRun, diff, jsonOutputWithDiff, verbose}
	localOptions := []helpRow{workspace, target, scope, key, dryRun, yes, jsonOutput, verbose}
	const units = " <kind> <id> ... [--manifest <path>] [--target <target> ...] [--scope <scope>] [--key <pointer>]"
	const edit = units + " [--dry-run [--diff]] [--json|--verbose]"
	const handoff = units + " [--dry-run|--yes] [--json|--verbose]"
	policyRule := helpRow{"", "Writes policy by default. Preview with --dry-run. Neither local management nor installed content changes."}
	localRule := helpRow{"", "Select one installation per ID. Preview with --dry-run. Confirm writes in a terminal or use --yes. JSON requires --dry-run or --yes. No manifest, lock or installed content changes."}
	pages["unmanage"] = leaf("daem unmanage", "daem unmanage"+edit, "exclude resources from management and keep their recipes", operands, policyOptions,
		[]helpRow{policyRule, {"", "Unlike v0.7.2, this does not release an extension claim. Use release for local handoff or apply for reconciliation."}, {"", "Needs no source. If the lock cannot be narrowed safely, run daem lock before applying. Specify both --scope and --target for a missing recipe."}},
		[]string{"daem unmanage extension context7 --dry-run --diff", "daem unmanage agent-config preferences --key /model"}, cliDocumentReference)
	pages["manage"] = leaf("daem manage", "daem manage"+edit, "clear exclusions for supplied resources", operands, policyOptions,
		[]helpRow{policyRule, {"", "Requires a matching lock and the returning recipe. Use adopt for an existing match or apply for reconciliation."}},
		[]string{"daem manage skill oracle lint --target codex --dry-run", "daem manage agent-config preferences --key /model"}, cliDocumentReference)
	pages["adopt"] = leaf("daem adopt", "daem adopt"+handoff, "record eligible existing matches under local management", operands, localOptions,
		[]helpRow{localRule, {"", "Requires an active recipe and a current locked match. Later updates to a shared path can affect excluded readers. Use apply to create, update or join a managed installation."}},
		[]string{"daem adopt skill oracle lint --dry-run", "daem adopt instruction project --target codex --yes"}, cliDocumentReference)
	pages["release"] = leaf("daem release", "daem release"+handoff, "give up local management without removing installed content", operands, localOptions,
		[]helpRow{localRule, {"", "First exclude the resource with unmanage. No source or current lock is required. Without a manifest, only whole agent-config release from retained records is available."}, {"", "Use apply instead to drop one consumer of an installation that stays managed."}},
		[]string{"daem release extension context7 --dry-run", "daem release agent-config preferences --key /model --yes"}, cliDocumentReference)
	return pages
}

func addAuthoringPages(pages map[string]helpPage, workspace helpRow, target helpRow, scope helpRow, dryRun helpRow, diff helpRow, jsonOutput helpRow, verbose helpRow, reference string) {
	common := []helpRow{workspace, target, scope, dryRun, diff, jsonOutput, verbose}
	pages["add extension"] = leaf("daem add extension", "daem add extension <id> <source> [options]", "add a host-native extension row and refresh the lockfile",
		[]helpRow{{"<id>", "Stable resource id."}, {"<source>", "One opaque host source or marketplace locator validated for the selected target."}}, common,
		[]helpRow{{"", "Target omission succeeds only when manifest targets and source compatibility identify one admitted row."}, {"", "Writes by default. Source registries and host-specific policy remain manifest-only."}},
		[]string{"daem add extension context7 context7@market --target claude-code", "daem add extension formatter @acme/formatter --target opencode --dry-run --diff"}, reference)
	pages["add instruction"] = leaf("daem add instruction", "daem add instruction <name> <source> [options]", "add an instruction and refresh the lockfile",
		[]helpRow{{"<name>", "Stable instruction name."}, {"<source>", "Local file path or Git repository locator."}}, append([]helpRow{{"--path <repo-path>", "Instruction file within a Git repository."}, {"--ref <git-ref>", "Required for Git: strict branch, tag, or full object id."}}, common...),
		[]helpRow{{"", "Omitted target and scope preserve manifest inheritance."}, {"", "Git requires a file path via --path or owner/repo/path shorthand with --ref."}, {"", "S3 sources and target-specific rendering fields are manifest-only. Writes by default."}},
		[]string{"daem add instruction project ./instructions/AGENTS.md", "daem add instruction project acme/guidance --path AGENTS.md --ref main --dry-run"}, reference)
	pages["add hook"] = leaf("daem add hook", "daem add hook <name> <event> <command> [--matcher <matcher>] [--timeout <duration>] [options]", "add a lifecycle hook and refresh the lockfile",
		[]helpRow{{"<name>", "Stable hook name."}, {"<event>", "Canonical hook lifecycle event."}, {"<command>", "One opaque shell-command string."}}, append([]helpRow{{"--matcher <matcher>", "Optional hook matcher."}, {"--timeout <duration>", "Positive duration; must be representable as whole seconds."}}, common...),
		[]helpRow{{"", "Omitted target and scope preserve manifest inheritance."}, {"", "Status messages and target overrides are manifest-only. Writes by default."}},
		[]string{"daem add hook format PostToolUse 'make fmt'", "daem add hook test Stop 'go test ./...' --timeout 2m --dry-run"}, reference)
	pages["add agent-config"] = leaf("daem add agent-config", "daem add agent-config <id> <source> --target <target> --scope <scope> --config-path <path> [options]", "add an agent configuration declaration and refresh the lockfile",
		[]helpRow{{"<id>", "Unique agent configuration declaration ID."}, {"<source>", "Prepared local file, Git file, or S3 file object."}},
		[]helpRow{
			workspace,
			{"--target <target>", "Required: one coding agent, such as codex or pi."},
			{"--scope <scope>", "Required: project or global."},
			{"--config-path <path>", "Required: destination relative to the selected agent's configuration root."},
			{"--ownership <mode>", "Use keys (default) for selected values or document for a dedicated file."},
			{"--syntax <syntax>", "Configuration grammar; omit to use the target and path default."},
			{"--path <repo-path>", "Git file path; may be supplied by owner/repo/path instead."},
			{"--ref <git-ref>", "Required for Git: branch, tag, or full object ID."},
			{"--version-id <id>", "S3 object version ID."},
			{"--region <region>", "S3 region override."},
			dryRun, diff, jsonOutput, verbose,
		},
		[]helpRow{{"", "Only edits the manifest and lockfile. Use apply to change the agent's configuration."}, {"", "For an ID beginning with '-', put all options before --, followed by the ID and source."}},
		[]string{"daem add agent-config preferences ./prefs.toml --target codex --scope project --config-path config.toml --dry-run --diff"}, reference)
	pages["add skill"] = leaf("daem add skill", "daem add skill <source> [--path <repo-path>] [--ref <git-ref>] [--name <installed-name>] [options]", "add one skill and refresh the lockfile",
		[]helpRow{{"<source>", "Local path or Git repository locator."}}, append([]helpRow{{"--path <repo-path>", "Skill directory within a Git repository."}, {"--ref <git-ref>", "Strict branch, tag, or full object id."}, {"--name <installed-name>", "Target-visible installed directory name."}}, common...),
		[]helpRow{{"", "Omitted target and scope preserve manifest inheritance."}, {"", "Resource ids, install modes, repair policy, and advanced sources are manifest-only. Writes by default."}},
		[]string{"daem add skill ./skills/review", "daem add skill https://github.com/acme/skills.git --path review --ref v1.2.0 --dry-run"}, reference)
	pages["add skill-group"] = leaf("daem add skill-group", "daem add skill-group <source-root> --member <name> [--member <name> ...] [options]", "add selected skills from one source root and refresh the lockfile",
		[]helpRow{{"<source-root>", "Local root or Git repository locator."}, {"--member <name>", "Required skill member; repeat one token at a time. Duplicates collapse."}}, append([]helpRow{{"--path <repo-path>", "Group root within a Git repository."}, {"--ref <git-ref>", "Strict branch, tag, or full object id."}}, common...),
		[]helpRow{{"", "Selectors, install mode, and repair policy are manifest-only. Writes by default."}},
		[]string{"daem add skill-group ./skills --member review --member test", "daem add skill-group https://github.com/acme/skills.git --member review --ref v1.2.0 --dry-run"}, reference)
}

func addRemovalPages(pages map[string]helpPage, workspace helpRow, target helpRow, scope helpRow, dryRun helpRow, diff helpRow, jsonOutput helpRow, verbose helpRow, reference string) {
	common := []helpRow{workspace, target, scope, dryRun, diff, jsonOutput, verbose}
	pages["remove agent-config"] = leaf("daem remove agent-config", "daem remove agent-config <id> [--target <target>] [--scope <scope>] [options]", "remove an agent configuration declaration and refresh the lockfile",
		[]helpRow{{"<id>", "Exact agent_config.id in the manifest."}},
		[]helpRow{workspace, {"--target <target>", "Require this declaration to have the selected target."}, {"--scope <scope>", "Require this declaration to have the selected scope."}, dryRun, diff, jsonOutput, verbose},
		[]helpRow{{"", "Removes a whole declaration; no per-key removal. Writes by default."}, {"", "Use apply --dry-run to preview cleanup. To keep the agent's settings and release management, use unmanage agent-config and then release instead."}, {"", "For an ID beginning with '-', put all options before --, followed by the ID."}},
		[]string{"daem remove agent-config preferences --dry-run --diff"}, reference)
	resources := []struct {
		kind, operand, summary string
	}{
		{"extension", "<id>", "remove an extension row and refresh the lockfile"},
		{"instruction", "<name>", "remove an instruction and refresh the lockfile"},
		{"hook", "<name>", "remove a hook and refresh the lockfile"},
		{"mcp-server", "<name>", "remove an MCP server row and refresh the lockfile"},
		{"skill", "<resource-key>", "remove a skill or skill-group resource and refresh the lockfile"},
	}
	for _, resource := range resources {
		rules := []helpRow{{"", "Omitted target and scope remove the unique whole resource; ambiguous matches require enough selectors to identify one row."}}
		if resource.kind == "mcp-server" {
			rules = append(rules, helpRow{"", "Removing a Pi Adapter MCP row keeps its explicit pi-mcp-adapter package declaration; remove that extension separately. Native requires no provider package."})
		}
		rules = append(rules, helpRow{"", "Writes by default. Carrier uninstall effects remain apply work, not manifest authoring."})
		pages["remove "+resource.kind] = leaf("daem remove "+resource.kind, "daem remove "+resource.kind+" "+resource.operand+" [options]", resource.summary,
			[]helpRow{{resource.operand, "Stable key shown by daem list resources."}}, common,
			rules,
			[]string{"daem remove " + resource.kind + " example", "daem remove " + resource.kind + " example --target codex --dry-run --diff"}, reference)
	}
}

func addInventoryPages(pages map[string]helpPage, workspace helpRow, target helpRow, jsonOutput helpRow, verbose helpRow, reference string) {
	pages["list resources"] = leaf("daem list resources", "daem list resources [--manifest <path>] [--target <target> ...] [--json|--verbose]", "list declared resources and their stable keys", nil,
		[]helpRow{workspace, target, jsonOutput, verbose}, nil,
		[]string{"daem list resources", "daem list resources --target codex --json"}, reference)
	pages["list outputs"] = leaf("daem list outputs", "daem list outputs [--manifest <path>] [--target <target> ...] [--json|--verbose]", "list managed outputs and conflicting live destinations", nil,
		[]helpRow{workspace, target, jsonOutput, verbose},
		[]helpRow{{"", "This is an ownership inventory, not a convergence report; use daem status for planned reconciliation."}},
		[]string{"daem list outputs", "daem list outputs --target claude-code --verbose"}, reference)
	pages["list paths"] = leaf("daem list paths", "daem list paths [--manifest <path>] [--target <target> ...] [--json|--verbose]", "list agent paths, config files, and delegated routes", nil,
		[]helpRow{workspace, target, jsonOutput, verbose},
		[]helpRow{{"", "The inventory is static and read-only. Selected labels come from the manifest; no host files or commands are inspected."}},
		[]string{"daem list paths", "daem list paths --target codex --verbose"}, reference)
}

func groupPage(path string, summary string, children []helpRow, rule string) helpPage {
	examples := make([]string, 0, len(children))
	for _, child := range children {
		examples = append(examples, "daem help "+strings.TrimPrefix(path, "daem ")+" "+child.Label)
	}
	return helpPage{
		Path: path, Usage: path + " <resource>", Summary: summary,
		Sections: []helpSection{{Title: "Resources", Rows: children}, {Title: "Shared rules", Rows: []helpRow{{Text: rule}}}},
		Examples: examples, Reference: manifestDocumentReference,
	}
}

func leaf(path string, usage string, summary string, operands []helpRow, options []helpRow, rules []helpRow, examples []string, reference string) helpPage {
	sections := make([]helpSection, 0, 3)
	if len(operands) != 0 {
		sections = append(sections, helpSection{Title: "Operands", Rows: operands})
	}
	if len(options) != 0 {
		sections = append(sections, helpSection{Title: "Options", Rows: options})
	}
	if len(rules) != 0 {
		sections = append(sections, helpSection{Title: "Rules", Rows: rules})
	}
	return helpPage{Path: path, Usage: usage, Summary: summary, Sections: sections, Examples: examples, Reference: reference}
}
