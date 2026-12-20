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
| List resources; outputs; paths | 4; 9; 2 |
| Reconciliation plan (`status`, `apply`, `adopt` and `release` previews); `apply`, `adopt` and `release` results | 28; 33 |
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

#### Scenario: A completed apply preview reports a blocked configuration

- **WHEN** `apply --dry-run --json` can assess the work but a configuration conflict prevents execution
- **THEN** return the ordinary plan with `has_errors: true` and exit 1. Omit the approval fingerprint. Report a conflicting combination in `diagnostics` even when no single action explains it
- **AND** include `guidance` when there is configuration repair advice. Command entries contain the complete argument vector for a preview, including the manifest and affected keys where applicable. When the declaration is gone, offer a release preview instead of a replacement

### Requirement: Preserve stream and process outcomes

Daem SHALL keep stable ordinary results on stdout and human misuse diagnostics on stderr with empty stdout. Human operation failures before a result also use stderr; an effect command can already have displayed a preview. Exit 2 denotes misuse, exit 1 operation failure or a failed check, and successful or warning-only results exit 0. A long-running human command can show one transient line on terminal stderr; JSON, help, misuse, non-terminal stderr, and confirmation do not use it. Clear the line before stable presentation; duplicate completions do not advance counts twice. Progress write failure disables progress, not the operation. Stable delivery failure returns a failure without replacing an already nonzero command status or dumping a writer's raw error. A declined confirmation leaves its disclosure intact and fails; refresh also reports its cancelled outcome without launching the host.

The explicit `refresh extension --yes --json` exception writes complete authorization JSON to stderr before launching the host child and one final JSON result to stdout without repeated prose. The first `SIGINT`, `SIGTERM` or `SIGHUP` observed before exit status is fixed supplies exit 130, 143 or 129 respectively and starts cancellation. A later signal arms a delayed emergency exit to allow the ongoing TERM-to-KILL cleanup without replacing the first code. Context cancellation alone supplies no signal code. Confirmation-terminal EOF or read failure supplies no authorization and exits 1 when no signal code has been selected.

#### Scenario: Render explicit help instead of a missing-subcommand error

- **WHEN** the caller supplies `list --help`
- **THEN** help is written to stdout and exits 0; invoking a group without its required subcommand instead uses the misuse contract

### Requirement: Report hook script uses at the affected installation

Plan v27 and apply-result v33 SHALL include a top-level `hook_asset_uses` array. Compare the proposed snapshots and file work of each phase. Use the same comparison for human disclosure and approval. Keep `handoff.resources` limited to the request. Rows are neither additional actions nor receipts. Use `[]` for no changes, including a satisfied retry. This field does not apply to `cli_error`.

#### Scenario: Identify the installation and phase

- **WHEN** a phase proposes file work, acceptance, withdrawal or a change in management, target evidence, retention or a hook relationship at an installation managed on either side, or a handler gains or loses a confirmed substitution at an address with no managed file on either side
- **THEN** emit one object per phase and installation with `phase`, `resource_id` (for example `hook_asset/guard`), `scope`, `destination` (portable path), `file_work`, `withdraw_targets`, `before`, `after` and `hooks`. Compare the old and new destinations of a move separately
- **AND** use `release` for giving up management in the release phase and `reconcile` for adoption and ordinary reconciliation. Order release first, then sort within each phase by resource ID, scope and destination. Use ascending UTF-8 byte order for string keys and target sets
- **AND** use `null` for an unmanaged file side. On a managed side include Boolean `retain_installation` and the five target arrays [defined for inventory](../inspection-cli/spec.md#requirement-report-all-recorded-consumers-of-a-managed-hook-asset): `prepared_targets`, `legacy_targets`, `substitution_targets`, `referencing_targets` and `candidate_targets`. Keep all five even when empty. When both sides are null, include only handlers that gain or lose a confirmed substitution at that address. Dropping an unknown candidate alone cannot create a row. Never infer a file action from the presence of a row

#### Scenario: Distinguish entry, repair and use of an unchanged file

- **WHEN** the plan proposes to create an unmanaged file, take over a match or restore a missing managed file
- **THEN** set `file_work` to `{kind, dependency, request_targets, keep_if_deferred}`. Use `create`, `adopt` or `repair` respectively. List the nonempty, sorted, distinct targets of the qualified selected requests for this action, not the targets of surviving users
- **AND** use `independent` when the action could stand without a pending handler transition and `coupled` otherwise. A named hook takeover depends on that hook. Emit a repair row even if both snapshots compare equal. Report the [permitted response to deferral](#scenario-approve-the-file-action-separately-from-a-later-deferral) independently of this dependency
- **AND** use `file_work: null` for all other cases, including reuse, a change of evidence, retirement and release. Report physical removals in the ordinary path actions

#### Scenario: Approve the file action separately from a later deferral

- **WHEN** the plan reports a file action
- **THEN** set `keep_if_deferred` to `true` exactly when the plan offers to keep an independent action even if all its requesting handlers must wait and the invocation allows that deferral. This includes `apply --ignore` and an interactive apply that discloses the option and still requires consent to defer. A preview never grants that consent
- **AND** use `false` for coupled work, named handoffs, `status`, strict previews, noninteractive strict execution and cases with no such contingency. Put already known deferrals into the projected result directly
- **AND** for independent entry with no accepted request, derive `prepared_targets` from requalified `request_targets`. With at least one [acceptance](../hooks/spec.md#scenario-accept-a-request-for-a-prepared-file) in this phase no preparation remains. A repair or old substitution alone fulfills nothing. Never convert a blocked switch into independent entry

#### Scenario: Disclose withdrawal separately from fulfillment

- **WHEN** the plan can reduce prior preparation or legacy coverage
- **THEN** list in `withdraw_targets` only the sorted, distinct prior targets selected for [ordinary withdrawal](../hooks/spec.md#requirement-preserve-hook-and-asset-dependencies-during-deferral), including any withdrawal approved independently of a proposed acceptance. Use `[]` for none, including in a handoff. A target disappearing from `after` does not by itself request withdrawal
- **AND** bind the selection extent, prior evidence, proposed handler transitions and acceptances, withdrawal permissions, file action and allowed deferral behavior to approval. Recompute from `before` and the changes that can actually settle. Do not enumerate possible successor snapshots
- **AND** for example, if requests for both Codex and Claude Code would settle and `before.legacy_targets` contains both, `after.legacy_targets` is empty. With no withdrawals, deferring only Codex leaves Codex, deferring only Claude Code leaves Claude Code, and deferring both preserves both. Retaining evidence is not new work
- **AND** if both tools have a pending preparation and only Codex would settle, that first acceptance clears both parts. If Codex waits, keep both parts unless the user independently selected and approved withdrawal of the Claude Code part. In that case keep only Codex

#### Scenario: Report independent facts for a hook without exposing the command

- **WHEN** an installation qualifies for a row
- **THEN** if the file is managed on at least one side, include each handler whose substitution or reference changes here or whose request would settle here. Include unchanged positive and candidate relationships when the file enters or leaves management or a related handler is released. Otherwise omit unrelated handlers
- **AND** if neither file side is managed, use only the [confirmed substitution rule](#scenario-identify-the-installation-and-phase) instead. In either case include each qualifying hook once in `hooks` as `{resource_id, target, before, after, accepts_request}` with an ID such as `hook/check` and scope taken from the installation. Sort by resource ID then target. Use `[]` if none qualify
- **AND** use `null` for an unmanaged handler. For a managed handler use `{substitution, reference}`. Each value is `true` for a confirmed relationship, `false` for a ruled-out one or `null` when the evidence cannot decide it. Evaluate both even on an unmanaged file side. `substitution` reports an input verified for the current uninterrupted command, never a word’s ancestry. Changing a flag can leave a literal reference with no verified input. A verified reference can coexist with unknown older history. Bind the selected handler changes and their full evidence to approval even when no file row qualifies. Do not expose raw commands or rendered paths
- **AND** set `accepts_request` only for a selected explicit request proposed to settle with this handler and installation in this phase. Use `false` otherwise, including file-only handoff and unchanged supporting evidence. An acceptance can change preparation even when the two handler sides compare equal. The plan does not attest execution
- **AND** for a sole matching static operand, a verified different project gives `reference: false`, an unverifiable root gives `reference: null`. Either target can remain discoverable as a candidate. Even with `reference: false`, an old unresolved substitution remains `null` rather than `false`. If uncertainty blocks an effect, show the blocker instead of projecting success

#### Scenario: Releasing a possible reference changes deletion rights

- **WHEN** A’s recorded command has an unresolved reference and no verified input at this installation, B definitely uses it and only A is released
- **THEN** show A with `reference: null` before and no managed handler after, B with its unchanged evidence and the file with `retain_installation: true` after release. Explain before approval that A may still need the file and daem must leave it on disk when B moves on. Do not imply a verified use by A or a file write

#### Scenario: The same path leaves management and later returns

- **WHEN** A retains a substitution for `guard` but no longer requests it and the user takes back the script
- **THEN** show A with its unchanged evidence, `accepts_request: false` and the file’s `after: null`. On fresh file-only takeover, show A with the same evidence, `before: null` for the file and the new preparation. Do not include A in `handoff.resources` for either operation
- **AND** if A’s command changes and drops that substitution before any takeover, report both file sides and `file_work` as `null`. No managed output is implied

#### Scenario: An older command mentions an unmanaged address

- **WHEN** a user replaces an older command naming a different project’s `ghost` script with `echo ok` or removes the handler, and neither side has a managed file or a confirmed substitution at this address
- **THEN** do not emit a `hook_asset_uses` row for `ghost`. A possible suffix with unknown history cannot establish an installation. Report the handler change on its own surface. A change to a managed file’s candidate relationships still belongs in the comparison
- **AND** if A loses a confirmed substitution at another unmanaged address while B loses only a literal reference there, show only A on that file row. Both selected changes still participate in approval

#### Scenario: Adopt a literal handler without selecting the script

- **WHEN** a new managed hook will name a managed path that no longer appears in the manifest, lock or selected path actions
- **THEN** include the changed reference in the installation comparison and approval even if no target changes. A change to that comparison during confirmation requires a new plan. Do not report a file write

#### Scenario: A late conflict changes the remaining plan

- **WHEN** ordinary apply defers a hook, including after approval
- **THEN** project the plan after the deferrals known at reporting time. Restore the deferred handler’s previous contribution and evidence, and remove its proposed acceptances. Recompute surviving rows, including withdrawals, from that phase’s original evidence. Keep only work still qualified under the approved terms. Do not add a withdrawal, takeover or retirement to compensate for a deferred change
- **AND** report the deferral in `deferred_outputs`, with `late: true` for a late deferral. Do not revise an already settled release

#### Scenario: A release settles but reconciliation stops

- **WHEN** the release changes retention and the approved remainder would end management of the same script
- **THEN** report both planned steps, with the release’s `after` as the remainder’s `before`, even if that remainder never starts
- **AND** read `path_release.outcome` and `path_release.journal_retired` for the release. A `false` value for `path_release.remainder_attempted` means execution of the remainder did not begin. A `true` value means it began, not that every effect succeeded
- **AND** without a planned release, `path_release` is absent. In either case read the result with `has_errors`, `errors`, deferrals and the exit code. On failure do not infer which reconciliation effects committed from these rows
