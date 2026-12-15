# CLI protocol

## Purpose

Define command selection, interaction, output, and compatibility across daem CLI operations. The [command dispatcher](../../../internal/cli/run.go) and leaf parsers own exact accepted invocations. The [CLI Reference](../../../docs/cli.md) shows the forms and help topics. Command-specific result meanings are defined at their respective operations.

## Requirements

### Requirement: Resolve the named command before selecting its output mode

Daem SHALL support scoped help from the root, group, or leaf without selecting a workspace. Help is human output and takes precedence in its admitted forms. `--version` is an exact root alias with no additional arguments and no `-v` alias. A group with no selected leaf can show navigation help but does not perform an operation. There is no root `--json` prefix; an unknown or missing command route is a human usage error, not a leaf JSON result.

Selectors use one value per token, not comma lists. Repeated `--target`, `--scope`, and skill-group `--member` values collapse after validation. Ordered MCP `--arg` values are data, not a selection set. Execution filters the effective declared targets; it does not add authorization or broaden the declaration. A `--` separator allows an admitted literal operand without treating it as an option.

The current CLI has no top-level `plan`, `diff`, `install`, `uninstall`, `prune`, `snapshot`, `restore`, or `run` command. The supported routes are lock for synchronization, outdated/update for versioned sources, refresh for one host carrier, apply preview for plans and diffs, manifest/add/remove plus apply for desired presence, and recover for interrupted work. Daem does not wrap the agent runtime.

#### Scenario: Seek help without a workspace

- **WHEN** the caller requests `daem help apply` without a manifest
- **THEN** scoped human help succeeds without resolving workspace state

### Requirement: Select the source to advance

`update` and `outdated` SHALL take either no selection (all eligible choices), one public `kind/id`, or one `kind id` pair. Use `instruction`, `skill`, `hook_asset` or `agent-config`. Reject an unknown or ineligible named choice. Of these two commands, only `outdated` accepts `--check`.

#### Scenario: The selected source is a working file

- **WHEN** the user names a local file for update
- **THEN** refuse that selection and direct working edits to `lock`

### Requirement: Require the mode appropriate to the effect

Daem SHALL select authorization by command leaf. Read-only `list`, `outdated`, `status`, `doctor` and `version` reject `--dry-run` and `--yes`. Ordinary `init`, `import`, `add`, `remove`, `manage`, `unmanage`, `lock` and `update` default to writing, allow preview and reject `--yes`. Host, runtime and migration effects require explicit preview, terminal approval or an admitted noninteractive mode.

#### Scenario: Choose how to authorize a local operation

- **WHEN** the command is `adopt` or `release`
- **THEN** allow preview with `--dry-run` or execution with terminal approval or `--yes`
- **AND** reject `--expect-plan` and require `--dry-run` or `--yes` for JSON
- **AND** for noninteractive `import agent-config` or `replace agent-config` writes, require the reviewed `--expect-plan` instead of accepting `--yes` alone

#### Scenario: Confirm an effect interactively

- **WHEN** a command requests interactive approval
- **THEN** require terminal stdin, stdout and stderr and finish the disclosure on stdout before prompting on stderr
- **AND** accept only `y` or `yes` after trimming whitespace and folding case; EOF, interruption and output failure do not approve
- **AND** never prompt in JSON mode. An empty host/runtime plan or a completed state migration can skip the prompt. A bare completed migration repeat still needs three terminals or an explicit noninteractive mode.

#### Scenario: Redirect stdout on a bare effect command

- **WHEN** an effect command has no noninteractive authorization and its stdout is redirected
- **THEN** daem does not approve by moving the disclosure to another stream or by skipping confirmation

### Requirement: Keep presentation and executable authority separate

Presentation flags SHALL change disclosure, not selection, planning, authority or effects. JSON excludes `--verbose` and `--diff`; an admitted diff flag may accompany `--verbose`. For effect commands it requires `--dry-run`; `status --diff` is observational and does not take `--dry-run`. Each supporting leaf owns its choices, including selected native-value previews and metadata-only releases. Only `status` and `outdated` use `--check`; it affects the exit decision, not the ordinary result.

The human presentation retains relevant blockers, effects, destructive implications, uncertainty and actionable guidance. Relation no-ops do not describe every secondary host effect. Verbose adds bounded typed evidence and omits unprojectable or incomplete error detail rather than emitting arbitrary raw errors. The [presenter](../../../internal/cli/present) owns quoting, evidence limits, redaction and disclosure rules. Human syntax error locations use one-based line and column when available; unknown keys identify the authored expression using rune columns. Source or placement advice does not perform a repair. An environment failure during path/host-load identity resolution is not automatically invalid declaration input.

#### Scenario: Request a diff in a JSON result

- **WHEN** a supported leaf receives both `--json` and `--diff`
- **THEN** it refuses the conflicting presentations rather than merging a text diff into JSON

#### Scenario: A managed-output diff contains a recognized credential

- **WHEN** status, executable apply or selected replacement would display managed-output text or structured values containing a recognized credential
- **THEN** omit both raw file bodies under the [file disclosure rule](../inspection-cli/spec.md#requirement-bound-content-disclosure-in-diagnostic-comparisons), or mask sensitive fields and credential option/value pairs in the selected structured value. Preserve the observed comparison, apply's executable-plan boundary and its exit decision

#### Scenario: Inspect drift with a check exit code

- **WHEN** the operator runs `status --check --diff` on a workspace with a blocked managed output
- **THEN** it delivers its human diagnostic and returns the ordinary nonclean check result without constructing an executable plan

### Requirement: Preserve argument identity without disclosing unsafe input

Concrete next commands SHALL preserve the selected intent and reconstruct admitted POSIX argument vectors as single arguments, even for escaped controls. An unrepresentable or unsafe operand yields a template or instruction instead. Equivalent cwd selection can elide `--manifest`; explicit selection cannot be switched to implicit user fallback. Creation hints use creation selection. A reminder to rerun is not an exact replay of the entire command. Guidance is advice for the same directory, environment, and selection; it grants no execution authority, proof of prerequisites, or assurance that a retry is safe.

Dynamic text cannot introduce structure or diagnostic lines. Escape backslashes, control and format characters, and invalid UTF-8. Each dynamic human error detail is limited to 4,096 characters plus the truncation indicator when needed; withhold whole details that cannot be safely inspected. Syntax locations and repair guidance have independent bounds. Omit raw subprocess/protocol output and protected values where required. Rejected S3 URI and MCP transport values are not repeated; S3 diagnostics omit underlying URL parser errors. Redaction covers explicitly supplied secrets and supported credential syntax, not arbitrary unknown values or encodings.

#### Scenario: Manifest syntax contains a rejected credential-bearing S3 source

- **WHEN** the source URI fails admission
- **THEN** the error can identify the source field and cause without printing the URI or underlying URL parse text

### Requirement: Distinguish public references from stored identities

Public resource kinds and names SHALL retain the command-specific authoring/lookup vocabulary and literal resource name. `skill-group` is an authoring selector, its child inventory rows are skills, and `hook_asset` has no direct add/remove leaf. A public `kind/name` reference is not a guarantee every command accepts that resource. Stored entity, subject and inventory identities are opaque and are not CLI operands.

Native `key_path` arrays contain literal property names, unlike aggregate `content_path` strings. A host property containing `/` or `.` remains one segment when it is one key. Human grouping by declaration, target, scope and destination does not change JSON keys, projected action counts, or independent outcomes. With JSON selected, capture or replacement identifiers that cannot be disclosed exactly and safely cause refusal before effects rather than being returned with altered names. Human output follows the escaping and template rules above. Masked value displays are not used to compare or approve facts.

#### Scenario: A key contains a literal slash

- **WHEN** output addresses the key `a/b` under `ext`
- **THEN** its native address is `["ext", "a/b"]` as two literal segments, not a decomposition at the slash

### Requirement: Decode a complete result by its independent family version

The complete JSON response SHALL be one document on stdout: the ordinary result or, for an applicable pre-result failure, `cli_error`. Read it with the exit code. Inspect `result_type: "cli_error"` first; otherwise use the selected command's result family and check `schema_version`. Versions are independent across families. An ordinary result can have valid nonzero status and need not identify itself with `result_type` or `command`.

#### Scenario: Select the version for an ordinary result

- **WHEN** a client chooses a reader for the selected command
- **THEN** match the [version constants](../../../internal/contractversion/current.go) and [result presenters](../../../internal/cli/present) by family:

| Surface | Version |
| --- | ---: |
| `version`; `init` (independent) | 1 each |
| `add`, `remove`, ordinary `import`, `manage`, `unmanage` | 8 |
| `lock`, `outdated`, `update` | 7 |
| List resources; outputs; paths | 4; 8; 2 |
| Reconciliation plan (`status`, `apply`, `adopt` and `release` previews); `apply`, `adopt` and `release` results | 26; 32 |
| `replace agent-config` (key mode); `import agent-config` and its recovery | 2; 3 |
| Selected managed-output replacement, including `replace agent-config --whole-document` | 1 |
| `recover` | 14 |
| `migrate state`; `migrate metadata` (independent) | 1 each |
| `doctor`; `probe mcp-server`; `refresh extension` | 3; 1; 4 |
| `attach extension --dry-run` | 1 |
| Common pre-result error | 2 |

#### Scenario: A result changes between releases

- **WHEN** the type, nullability, presence or meaning of a consumer-visible field changes
- **THEN** advance that family’s version before release. Each binary emits only its current version. Same-version corrections restore the documented contract.
- **AND** new diagnostic codes with unchanged structure and meanings need no bump. Interpret unfamiliar codes by severity without assuming cleanliness.
- **AND** unsupported versions, unfamiliar operations and partial deliveries do not authorize a later write

#### Scenario: A dirty but otherwise valid status plan is checked

- **WHEN** `status --check --json` has a pending change without diagnostic errors
- **THEN** exit 1 can accompany an ordinary result with `check_clean: false` and `has_errors: false`

### Requirement: Report who shares a managed path

For instructions and skills, plan and apply JSON SHALL report the targets selected for a path separately from those requesting it and those recorded there before the operation. Each `uses` entry identifies a `target` with independent `selected`, `requested` and `recorded` flags. An `exclusion` describes the evidence tying an excluded target to that path. A move reported as one action keeps `previous_uses` for the old path. When separate actions describe a move, `move_sources` identifies the linked departures.

When a management release is planned, `actions` includes the release alongside any other work. The write result reports `path_release` separately: whether settlement was confirmed, whether the journal was retired and whether execution of the remaining work began. Neither a planned action nor a declared exclusion proves completion.

#### Scenario: The target filter selects one user of a shared file

- **WHEN** Codex and Pi request the same project instruction and only Codex has applied it
- **THEN** `status --target codex --json` reports one path with both requests and only Codex selected and recorded
- **AND** Pi’s pending enrollment does not make the Codex check fail

#### Scenario: Inspection cannot verify a locked source

- **WHEN** inspection can assess the plan but cannot acquire one instruction’s locked source
- **THEN** `status --check --json` returns a nonclean plan with that path blocked and independent actions still visible

#### Scenario: Management ends but the remaining work cannot start

- **WHEN** a release settles and rechecking the remaining work prevents execution
- **THEN** the write result reports `path_release.outcome: "settled"` and `remainder_attempted: false` even though the command fails

### Requirement: Keep known-leaf pre-result failures typed

A known leaf with JSON selected SHALL use [the common failure envelope](../../../internal/cli/present/cli_error.go) before choosing an ordinary family. The full leaf name excludes operands; `error.kind` classifies usage (2) or operation (1). The command, not the parser or workflow stage where the error arose, owns that classification. `message` is explanatory, not a stable code. Optional permission protection is observed only if that stage ran. `guidance` is a possibly empty array of notes, instructions and complete `daem` argv subject to the guidance rules above. A common failure says nothing about whether effects already happened.

Malformed arguments do not erase a later valid `--json`, but declared value slots remain data and an unconsumed `--` terminates recognition. For boolean flags, use the last valid binding; `version` uses its exact syntax. Neither unknown routes nor startup/signal failures are common CLI results. After ordinary family selection, a projection, disclosure or delivery failure does not get a replacement `cli_error`. Stdout can be absent or partial and stderr can carry a diagnostic. Do not infer effects or lack of effects from the missing result.

For admitted `apply --dry-run --json` and `apply --yes --json`, failure to prepare the ordinary JSON before execution, disclosure or any delivery attempt SHALL return one `cli_error` with `error.kind: "operation"` and exit 1. Valid blocked plans and failed or partial apply results keep their ordinary family. Apply reserves the ordinary family before entering execution or attempting delivery, even if execution makes no changes or the writer accepts no bytes.

#### Scenario: The manifest operand resembles an output flag

- **WHEN** `--manifest --json` binds `--json` as the manifest's value
- **THEN** the operand does not select a JSON failure result

### Requirement: Preserve stream and process outcomes

Daem SHALL keep stable ordinary results on stdout and human misuse diagnostics on stderr with empty stdout. Human operation failures before a result also use stderr; an effect command can already have displayed a preview. Exit 2 denotes misuse, exit 1 operation failure or a failed check, and successful or warning-only results exit 0. A long-running human command can show one transient line on terminal stderr; JSON, help, misuse, non-terminal stderr, and confirmation do not use it. Clear the line before stable presentation; duplicate completions do not advance counts twice. Progress write failure disables progress, not the operation. Stable delivery failure returns a failure without replacing an already nonzero command status or dumping a writer's raw error. A declined confirmation leaves its disclosure intact and fails; refresh also reports its cancelled outcome without launching the host.

The explicit `refresh extension --yes --json` exception writes complete authorization JSON to stderr before launching the host child and one final JSON result to stdout without repeated prose. The first `SIGINT`, `SIGTERM` or `SIGHUP` observed before exit status is fixed supplies exit 130, 143 or 129 respectively and starts cancellation. A later signal arms a delayed emergency exit to allow the ongoing TERM-to-KILL cleanup without replacing the first code. Context cancellation alone supplies no signal code. Confirmation-terminal EOF or read failure supplies no authorization and exits 1 when no signal code has been selected.

#### Scenario: Render explicit help instead of a missing-subcommand error

- **WHEN** the caller supplies `list --help`
- **THEN** help is written to stdout and exits 0; invoking a group without its required subcommand instead uses the misuse contract
