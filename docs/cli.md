# CLI Reference

Use this guide to find commands, flags and examples. The
[CLI protocol](../openspec/specs/cli-protocol/spec.md) defines command selection,
output and exit behavior. For a first project, see [Getting Started](getting-started.md).
To capture existing settings, start with [Use An Existing Environment](migration.md).

## Contents

- [Command lifecycle](#command-lifecycle)
- [Platform support](#platform-support)
- [Workspace selection and storage roots](#workspace-selection)
- [Target and scope selection](#shared-selection)
- [Preview, write, and confirmation modes](#execution-modes)
- [Output flags, flag inventory, and JSON versions](#presentation-flags)
- Commands: [`version`](#version), [`init`](#init), [`import`](#import),
  [`import agent-config`](#import-agent-config),
  [`add`](#add), [`remove`](#remove), [`unmanage`](#unmanage), [`manage`](#manage),
  [`attach extension`](#attach-extension), [`adopt`](#adopt), [`release`](#release),
  [`lock`](#lock), [`update`](#update), [`outdated`](#outdated), [`list`](#list), [`status`](#status),
  [`replace agent-config`](#replace-agent-config), [`apply`](#apply),
  [`recover`](#recover), [`migrate state`](#migrate-state),
  [`migrate metadata`](#migrate-metadata), [`doctor`](#doctor),
  [`probe mcp-server`](#probe-mcp-server), [`refresh extension`](#refresh-extension)
- [Authoring JSON](#authoring-json), [progress](#progress),
  [streams and exit codes](#streams-and-exit-codes),
  [deferred command names](#deferred-command-names)

## Command Lifecycle

| Stage | Command | Responsibility |
| --- | --- | --- |
| Start | `init` | Create a starter manifest. |
| Start | `import` | Build desired state from existing agent files. |
| Author | `add` | Add or extend one desired resource and refresh its lock result. |
| Author | `remove` | Narrow or remove one desired resource and refresh its lock result. |
| Author | `unmanage` | Exclude selected resources or a key from management without removing the recipe. |
| Author | `manage` | Clear exclusions for resources the recipe supplies. |
| Resolve | `lock` | Sync manifest and working changes while keeping matching locked versions. |
| Resolve | `update` | Advance one or all of the locked source versions. |
| Resolve | `outdated` | Check whether locked source identities can advance. |
| Inspect | `list` | Enumerate declarations or managed-output ownership. |
| Inspect | `status` | Compare desired, locked, managed, and live state. |
| Inspect | `version` | Show the running executable's embedded build identity. |
| Diagnose | `doctor` | Check passive environment prerequisites. |
| Diagnose | `probe` | Run one explicitly authorized active runtime check. |
| Operate | `refresh` | Refresh one exact declared and locked host extension relation. |
| Reconcile | `apply` | Reconcile the locked environment. |
| Reconcile | `recover` | Recover one operation or finish its retained journal cleanup. |
| Management authority | `adopt` | Take over selected existing matches without installing anything. |
| Management authority | `release` | Give up local management and keep installed content. |
| Management authority | `attach extension` | Record the original home of selected Codex plugins. |
| Management authority | `migrate state` | Move the default user manifest's legacy state authority or recover that migration. |
| Management metadata | `migrate metadata` | Convert recorded management formats or recover that conversion without reinstalling outputs. |

`help`, `-h`, `--help`, and `--version` are meta surfaces. Use
`daem help <command>` and `daem help <group> <resource>` for progressively
scoped help. `daem --version` is the human alias for `daem version`; it rejects
additional arguments and there is no `-v` alias.

## Platform Support

If a command reports a missing platform prerequisite, use `daem version` and
`daem doctor` (or `daem doctor --json`) to diagnose it. A warning about a build
outside official support does not itself block work. See [Platform Support](platforms.md)
for workflow prerequisites and the release matrix.

## Workspace Selection

`--manifest <path>` is the only public workspace-path selector. Relative paths
resolve from the current working directory. Valid filesystem whitespace and
control-bearing bytes are preserved as path identity; NUL is not a valid path
or argv byte. Human output escapes unusual bytes without changing the path used
by filesystem operations.

When omitted, manifest-backed commands check only:

1. `./daem.toml` in the current directory;
2. the OS user manifest when no cwd manifest exists.

On supported platforms the user manifest path is
`${XDG_CONFIG_HOME:-~/.config}/daem/daem.toml`. Parent directories are never
searched. Path-resolution code may describe a Windows root for diagnostics and
cross-builds, but Windows is not a supported product platform.

`init` and non-merge `import` are creation operations. Without an explicit
manifest they create `./daem.toml` rather than falling back to a user manifest.
`import --merge` uses normal existing-workspace selection.

The lockfile is always `daem.lock.toml` beside the selected manifest. State,
cache, recovery, and project-installation paths derive from that same selected
workspace. There is no independent public lockfile selector.

Existing manifests and lockfiles may be symlinks or selected through directory
aliases. Writes preserve the links and replace their regular-file referents;
relative sources and default storage still use the selected workspace, not the
referent's directory. Read-only generated targets are not copied elsewhere or
made writable automatically.

Implicit user-manifest selection does not establish a project root: project-scoped
resources are rejected with guidance to select a project manifest or declare
global scope. Explicit and cwd selection retain their existing placement policy;
sharing storage does not change placement admission.

### Daem Storage Roots

On supported Unix platforms, daem observes four XDG variables. An applicable,
non-empty value must be an absolute path. The `daem` directory is appended to
the configured root:

| Variable | Default daem path | When it applies | Owned content |
| --- | --- | --- | --- |
| `XDG_CONFIG_HOME` | `~/.config/daem` | Default user manifest | User manifest and adjacent lockfile |
| `XDG_STATE_HOME` | `~/.local/state/daem` | Default user manifest, in every selection mode | Statefile and recovery journals |
| `XDG_CACHE_HOME` | `~/.cache/daem` | Default user manifest, in every selection mode | Resolved source cache |
| `XDG_DATA_HOME` | `~/.local/share/daem` | Every selected workspace | Shared output-ownership and carrier-claim registries, global hook assets |

Selecting the default user manifest through `--manifest`, cwd discovery, or
fallback uses the same state, recovery and cache roots under unchanged HOME/XDG
settings. Existing manifest-local management must first be transferred with
[`migrate state`](#migrate-state). Directory aliases identify the same manifest
entry; a separate hardlink or final-file symlink entry is not a new spelling of
that entry.

An explicit or cwd-selected manifest other than the default user manifest keeps its state and recovery data
under `<manifest-root>/.daem` and its source cache under
`<manifest-root>/.daem/cache`; changing `XDG_STATE_HOME` or `XDG_CACHE_HOME`
does not relocate those project-local paths. `XDG_DATA_HOME` remains shared
across project and user workspaces because its registries coordinate global
ownership and carrier claims.

User-config lookup is limited to `daem.toml` and case-folded spellings that could
name it. When the default user address cannot be formed because
`XDG_CONFIG_HOME` is relative or the required HOME fallback is unavailable,
explicit, cwd and creation selection keep project-local storage; user fallback
still fails.

For a default-named manifest and a valid config address, identity-observation
errors still refuse: an inaccessible directory may hide an alias of the selected
manifest. Silently choosing project storage in that case is unsupported because
it could split one user's management authority.

Changing an applicable root selects a different storage namespace. In
particular, changing `XDG_CONFIG_HOME` selects a different implicit user
manifest and lockfile, while changing `XDG_STATE_HOME` can make prior
user-workspace managed state and recovery journals unavailable to the selected
operation. Changing `XDG_DATA_HOME` selects different shared registries and a
different global hook-asset store; the root itself does not grant authority.
`XDG_CACHE_HOME` changes reuse only; cache contents never grant ownership or
current-state authority.

### Host Configuration Paths

Host variables such as `CODEX_HOME` affect the paths used by particular host
integrations. They do not change daem's manifest, state, cache, or data roots.

- **Codex:** The manifest's [`codex_home`](manifest.md#codex-home) takes
  precedence over a nonempty `CODEX_HOME` and the default `~/.codex`. Daem
  uses that home for global configuration, Doctor's plugin inspection, and
  Codex commands it runs. Selecting another home neither moves managed files
  nor installs another copy of an unchanged managed plugin. If an older daem
  managed outputs at two homes, see [consolidating those outputs](troubleshooting.md#codex-outputs-are-recorded-at-different-homes).

- **Pi:** `PI_CODING_AGENT_DIR` selects the global `mcp.json` and the root for
  global [`agent_config`](manifest.md#agent-configuration), normally `~/.pi/agent`.
  Project MCP and agent configuration stay under `.pi/` next to the manifest.
  By default, global instructions still go to `~/.pi/agent/AGENTS.md` and
  global skills to `~/.pi/agent/skills/`.
- **OpenCode:** `OPENCODE_CONFIG` and `OPENCODE_CONFIG_DIR` do not redirect
  managed MCP or `agent_config` writes. Daem considers the directory named by
  `OPENCODE_CONFIG_DIR` when checking for native-file conflicts. Global
  `agent_config` uses `opencode/` under `XDG_CONFIG_HOME`, defaulting to
  `~/.config/opencode`. Global MCP, instructions, and default skill placement
  use home-relative paths under `~/.config/opencode`.
  When a plan includes global `opencode.json` through both MCP and
  `agent_config`, daem refuses it if the two routes resolve to different files.
- **Claude Code:** Global `agent_config` uses `CLAUDE_CONFIG_DIR`, or
  `~/.claude` if the variable is unset. Daem selects the profile the same way
  when it first manages global hooks, then follows the
  [recorded settings file](manifest.md#hooks) even if the variable changes.
  Global MCP targets `~/.claude.json`. Default global instruction and skill
  paths remain `~/.claude/CLAUDE.md` and `~/.claude/skills/`.

## Shared Selection

Accepted targets are `codex`, `claude-code`, `opencode`, `pi`, and
`antigravity-cli`. A target flag consumes one token and may be repeated:

```bash
daem status --target codex --target claude-code
```

Comma lists are rejected. Duplicate target, scope, and skill-group member
values collapse after validation. Ordered MCP `--arg` values are the exception:
order and duplicates are semantic and remain unchanged.

An execution selector never broadens desired state. It filters resources whose
normalized effective target set already includes the selected target.

## Execution Modes

Use `--dry-run` to inspect a change before making it. For example, `daem lock` or `daem update`
writes the lock immediately, while `daem apply` normally shows a plan and
asks first. Do not pipe `yes` into an interactive command: confirmation needs
terminal stdin, stdout and stderr. Use the command's noninteractive mode only
after reviewing the plan and checking what that mode authorizes. For
`import agent-config` and `replace agent-config`, pass `--expect-plan` from the
reviewed preview. [`recover --yes`](#recover) selects the current recovery
instead of binding the write to an earlier preview. The
[execution mode rules](../openspec/specs/cli-protocol/spec.md#requirement-require-the-mode-appropriate-to-the-effect)
cover read-only queries, operations that can skip a prompt, and JSON mode.

## Presentation Flags

- Default human output is concise and always retains blockers, selected
  effects, failures, destructive implications, uncertainty, and the nearest
  corrective action.
- Relation-action rows describe relation decisions, not every planned host
  effect. A no-op row means the relation itself needs no change.
  Observation-only rows include the reason; neither kind implies removal or
  verified runtime readiness.
- On POSIX platforms, concrete next commands are rendered from an argument
  vector so dynamic paths remain one shell argument. Control-bearing arguments
  use a terminal-safe POSIX reconstruction and still round-trip to the exact
  argv; arguments containing NUL cannot be represented and produce no concrete
  command. Commands containing placeholders such as `<target>` are templates,
  not concrete argv claims.
- Concrete manifest-scoped hints preserve the requested selection. Implicit
  requests may omit `--manifest` when the hinted command selects the same cwd or
  user manifest. Explicit requests may elide only equivalent cwd selection,
  never user-default fallback. Creation hints use creation rules. If selection
  cannot be confirmed, the hint keeps the requested selector. Run it from the
  same directory and environment; if discovery inputs change, recheck the
  selected workspace. Rerun reminders are not full command replays: keep your
  original operands and selection flags.
- Human-readable dynamic paths and errors escape backslashes, controls, format
  characters, and invalid UTF-8 bytes. Structural line breaks remain owned by
  the presenter, so dynamic values cannot forge another diagnostic or hint.
- Human error details apply the shared redaction policy. Each dynamic detail is
  limited to 4,096 Unicode characters, with a truncation marker when needed.
  Details too large for bounded inspection are withheld instead of printing a
  partial value. Syntax locations and repair guidance remain outside that
  detail budget. Common CLI failures use these same owned diagnostic views;
  ordinary result payloads and declaration-size admission limits are unchanged.
- `--verbose` adds bounded typed causal, provenance, path, and identity
  evidence. Error types without a bounded evidence projection are reported as
  omitted instead of invoking an arbitrary error formatter. Incomplete error
  evidence is withheld rather than printing a potentially unsafe prefix.
  Verbosity never changes selection, planning, authority, or mutation.
- `--json` selects one schema-versioned result document on stdout, including
  [common CLI failures](#common-cli-failures) before an ordinary result is ready.
  Failed delivery can leave stdout empty or partial; daem does not repair or
  replace that document.
- `--json` and `--verbose` are mutually exclusive.
- `status --diff` is read-only and does not take `--dry-run`. For authoring,
  replacement and apply commands that support `--diff`, use it with `--dry-run`.
  In both cases the diff is human output and cannot be combined with `--json`.
- `--verbose --diff` is allowed.
- `--check` exists only on `outdated` and `status`. It preserves normal output
  but returns non-zero when that command's clean predicate is false.

**Credential detection — NON-GOAL.** Redaction covers explicitly supplied secret
values and supported credential syntax; it does not guarantee detection of
unknown secret values or arbitrary encodings in free-form text. A complete
observation or a scanner no-match is not proof that text contains no secrets.
This does not relax command-specific non-disclosure guarantees for known secret
inputs. Rejected S3 URIs and MCP declaration transports report the source field
and rejection reason without echoing the rejected value. S3 diagnostics also
omit underlying URL parser errors.

### Input Error Guidance

TOML syntax errors include a one-based line and column when available. This is
where parsing stopped, which may be the end of the document rather than the
opening bracket or quote.

Unknown-key diagnostics include the start of the authored key expression when
available, using one-based lines and rune columns, and link to the
[manifest reference](manifest.md). Positions describe the manifest content being
validated.

Declaration read, validation and placement failures can include input-repair
guidance. Environment failures while resolving a local carrier source or host
load identity are not classified as invalid manifest or lockfile input; use
`--verbose` for bounded failure evidence.

Missing local sources include path-correction advice. Git instruction, skill,
and skill-group sources require an explicit branch, tag, or commit through `--ref`; local paths
do not need a remote reference. When a SKILL error offers `compat_repair = true`,
set it in the manifest to opt into mechanical repair. Other reported source
issues may need manual correction. Advice does not perform repairs or retry the
failed command.

### Command Flag Inventory

This table is the exhaustive long-form flag inventory for leaf commands.
Operands, `help`/`-h`/`--help`, and the root `--version` alias are not command
flags.

| Command | Accepted flags |
| --- | --- |
| `add extension` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--scope`, `--target`, `--verbose` |
| `add hook` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--matcher`, `--scope`, `--target`, `--timeout`, `--verbose` |
| `add agent-config` | `--config-path`, `--diff`, `--dry-run`, `--json`, `--manifest`, `--ownership`, `--path`, `--ref`, `--region`, `--scope`, `--syntax`, `--target`, `--verbose`, `--version-id` |
| `add instruction` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--path`, `--ref`, `--scope`, `--target`, `--verbose` |
| `add mcp-server` | `--arg`, `--diff`, `--dry-run`, `--env-from`, `--json`, `--manifest`, `--scope`, `--target`, `--verbose` |
| `add skill` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--name`, `--path`, `--ref`, `--scope`, `--target`, `--verbose` |
| `add skill-group` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--member`, `--path`, `--ref`, `--scope`, `--target`, `--verbose` |
| `adopt` | `--dry-run`, `--json`, `--key`, `--manifest`, `--scope`, `--target`, `--verbose`, `--yes` |
| `apply` | `--diff`, `--dry-run`, `--expect-plan`, `--ignore`, `--json`, `--key`, `--manage-existing`, `--manifest`, `--only`, `--target`, `--verbose`, `--yes` |
| `doctor` | `--all-targets`, `--json`, `--manifest`, `--target`, `--verbose` |
| `import` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--merge`, `--scope`, `--source-dir`, `--target`, `--verbose` |
| `import agent-config` | `--config-path`, `--diff`, `--dry-run`, `--expect-plan`, `--json`, `--key`, `--manifest`, `--merge`, `--ownership`, `--scope`, `--source`, `--source-dir`, `--syntax`, `--target`, `--update-source`, `--verbose`, `--yes` |
| `init` | `--dry-run`, `--force`, `--json`, `--manifest`, `--verbose` |
| `list outputs` | `--json`, `--manifest`, `--target`, `--verbose` |
| `list paths` | `--json`, `--manifest`, `--target`, `--verbose` |
| `list resources` | `--json`, `--manifest`, `--target`, `--verbose` |
| `lock` | `--dry-run`, `--json`, `--manifest`, `--verbose` |
| `manage` | `--diff`, `--dry-run`, `--json`, `--key`, `--manifest`, `--scope`, `--target`, `--verbose` |
| `outdated` | `--check`, `--json`, `--manifest`, `--verbose` |
| `probe mcp-server` | `--dry-run`, `--json`, `--manifest`, `--scope`, `--target`, `--timeout`, `--verbose`, `--yes` |
| `recover` | `--baseline-tree`, `--declarations`, `--dry-run`, `--json`, `--legacy-user-state`, `--manifest`, `--release-output-ownership`, `--verbose`, `--yes` |
| `migrate state` | `--dry-run`, `--json`, `--manifest`, `--recover`, `--yes` |
| `migrate metadata` | `--baseline-tree`, `--dry-run`, `--json`, `--manifest`, `--recover`, `--reference`, `--yes` |
| `attach extension` | `--dry-run`, `--json`, `--manifest`, `--original-home` |
| `refresh extension` | `--dry-run`, `--json`, `--manifest`, `--scope`, `--target`, `--timeout`, `--verbose`, `--yes` |
| `release` | `--dry-run`, `--json`, `--key`, `--manifest`, `--scope`, `--target`, `--verbose`, `--yes` |
| `remove extension` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--scope`, `--target`, `--verbose` |
| `remove hook` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--scope`, `--target`, `--verbose` |
| `remove agent-config` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--scope`, `--target`, `--verbose` |
| `remove instruction` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--scope`, `--target`, `--verbose` |
| `remove mcp-server` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--scope`, `--target`, `--verbose` |
| `remove skill` | `--diff`, `--dry-run`, `--json`, `--manifest`, `--scope`, `--target`, `--verbose` |
| `replace agent-config` | `--diff`, `--dry-run`, `--expect-plan`, `--json`, `--key`, `--manifest`, `--verbose`, `--whole-document`, `--yes` |
| `status` | `--check`, `--diff`, `--json`, `--manifest`, `--target`, `--verbose` |
| `unmanage` | `--diff`, `--dry-run`, `--json`, `--key`, `--manifest`, `--scope`, `--target`, `--verbose` |
| `update` | `--dry-run`, `--json`, `--manifest`, `--verbose` |
| `version` | `--json` |

### JSON Schema Contract

Read the exit status and the complete JSON response together. If `result_type`
is `"cli_error"`, check the [common failure](#common-cli-failures) version.
Otherwise use the result family for the command and flags you ran, then check
its `schema_version`. Ordinary results do not all have `result_type` or even
`command`: `migrate metadata`, for example, reports `mode` and `action`.
Versions in different rows are independent.

A nonzero exit can carry an ordinary result. For example, a pending change can
make `status --check --json` exit `1` with `check_clean: false` and
`has_errors: false`. A blocked `recover --dry-run --json` can return a recovery
plan with `has_errors: true` and exit `1`. Both `recover` and `migrate metadata`
can also report write errors in their own result families. If the response is
incomplete or you do not recognize the family, version or operation, do not use
it to start another write.

Use the [result-family version table](../openspec/specs/cli-protocol/spec.md#requirement-decode-a-complete-result-by-its-independent-family-version)
at the installed executable's tag or source revision.

When upgrading from v0.7.2, add separate readers for `import agent-config`,
`replace agent-config` and `migrate metadata`. None of these commands existed in
that release. In particular, the manifest-authoring `import` result does not
cover [`import agent-config` or its recovery](#retrying-import-agent-config).

Agent configuration key addresses use a `key_path` array of literal names
in lock comparisons, reconciliation actions/projections/previous state, apply
results, output inventory, capture and replacement. For example, `["ext", "a/b"]`
selects a property literally named `a/b`, and `[""]` selects an empty property
name. Legacy aggregate rows retain `content_path`; native rows do not encode
their names in that field.

Default human status, previews and apply results group native keys by declaration,
target, scope and destination. Each displayed key retains its action or status.
A blocked document names the keys preventing Apply without marking current
siblings as blocked. Grouping does not change JSON actions or output-entry counts.
Quoted dotted-path segments distinguish `ext."a/b"` and `"a.b"` from nested keys.
`--verbose` retains per-key detail.

`list outputs` version `6` adds `resource` and `key_path` to rows for individual
agent configuration keys. Other rows omit both fields. The machine `subject`,
optional `resource_id` and row counts are unchanged.

`import agent-config --json` and key-mode `replace agent-config --json` return exact
declaration names, file paths and key segments. If a result requires an
identifier that is not valid UTF-8 or that the credential policy would mask,
the command returns `cli_error` naming the field without printing its value.
This applies to dry-runs and happens before capture, replacement or recovery.
Use `--dry-run` without `--json` to inspect the human preview. If recovery is
pending, keep the files at their original paths until recovery finishes.
Ordinary names such as `credentials.json` and `api_key` are allowed; sensitive
setting values are still masked.

`doctor` version `3` and common CLI failure version `2` can report the same
[permission protection observation](#reading-permission-protection) as plans and
apply results. Each family emits its current version even when the field is absent.

The resource-name cutover replaces the v0.5.x envelopes for manifest authoring
(`6`), resource inventory (`2`), output inventory (`4`), agent location inventory
(`1`), reconciliation plans (`14`), apply results (`21`) and recovery (`9`).
Public resource names and references now use the authoring vocabulary below.
Each affected family emits its new version even for empty results or resources whose spelling
is unchanged. Command input syntax and persisted formats are unchanged.

Resource inventory version `4` adds `hook_asset` declaration rows. Their
`targets` field is the canonical union of declared hook-reference targets,
including an empty string for unreferenced assets, rather than a target set
declared on the asset. Every resource inventory emits version `4`, including
empty results; consumers of version `3` must update before interpreting it.

In v0.7.2, `recover` version `10` handled active journals and journal cleanup.
Version `11` added `permission_safety` and explicit `output_ownership_release`.
[Version `12`](#recover) adds `declaration_transaction` for `--declarations`.
A terminal journal write can still omit `authority_kind`.

Plan and apply results retain the MCP prerequisite dimensions and optional
`detail` when reporting [MCP status](#status), as well as managed Pi Git
pin-change actions and `pin_change` disclosure.

Plan version `17` and apply-result version `23` distinguish an unsupported MCP
effective observer from a supported observer whose evidence is unavailable.
Both use `state: "unobserved"`; `EFFECTIVE_OBSERVER_UNSUPPORTED` replaces the
previous `EFFECTIVE_STATE_UNOBSERVED` reason only for the unsupported case.
Consumers of the earlier versions must not interpret the new reason as an
observation failure or a claim that no shadowing definition exists.

Plan version `18` and apply-result version `24` add the optional
`native_narrowing_actions` array for document-to-key ownership transitions.
Each row identifies the declaration, target, scope, destination and desired key
count; zero keys explicitly means releasing whole-file ownership. Native values,
key selectors and source contents are omitted, with `values_omitted: true`.
These transitions are separate from projection `actions` and do not increase
the plan's projection `action_count`. A transition row describes planned intent,
not proof that a host write occurred. Ordinary results omit the array, but all
results use the new envelope version.

Plan version `19` and apply-result version `25` add the optional
`carrier_handoffs` object. Its `basis` is `plan_time_conditional_remainder`:
ordinary `relation_actions` and `carrier_absence_actions` retain the actual
before observations, while the handoff describes work admitted only after old
management is fully retired and fresh state is checked. A before relation may
therefore be blocked while the top-level `has_errors` is false.

`retirements[].before` uses the carrier-absence shape. Its new
`requested_outcome: "replaced"` distinguishes an old source from a deleted
declaration. Each `acquisitions[].conditional_after` uses the relation-action
shape; `requires_retirements` contains zero-based indexes into this object's
retirement array, not persistent identities. `conditional_order_actions` uses
the order-action shape. `conditional_carrier_adoption_actions` discloses the
after-acquisition adoption decisions, including blocked or passive decisions.
With `--manage-existing`, an ordinary blocked relation can be paired with an
eligible state-only adoption. The observations and risks remain conditional
plan evidence, not current host evidence or order consent. In write results,
adoption `claim_transition` and final provenance join actual claim receipts;
they can report a recorded claim even if a later operation fails.

Write results add actual `retirements[].settled`, `requalified` and
`apply_complete` booleans. The first records each old claim's completed
retirement; false includes an unconfirmed registry commit. The second records
a successful fresh replan, and the last records successful completion under the
new source's existing assurance contract. In particular,
an Antigravity non-selector can complete as `attempted_unverified`, without a
verified new claim. These booleans are absent from read-only previews. A partial
failure can leave settled retirements with `apply_complete: false`; host-route
attempts retain their execution order. A retry after all old management has
already been released can be an ordinary acquisition with no handoff object.
All plan/apply results emit the new versions, even without a handoff.

Plan version `20` and apply-result version `26` add the optional
`recovery_cleanup` array. It lists verified recovery records in cleanup order:
`kind` is `journal_retirement` for an already-retired journal or
`declaration_pair` for a completed update of the selected manifest and lockfile.
Preview rows contain only `kind`. Write rows also contain `outcome`:

| `outcome` | Meaning |
| --- | --- |
| `not_attempted` | This step did not start. |
| `retired` | The record no longer blocks writes. A later step or final garbage collection can still fail. |
| `still_fenced` | This step did not clear the recovery barrier. |
| `unconfirmed` | The command could not establish the result. Preserve any remaining evidence. |

An earlier row can report `retired` even when apply returns an error and
`action_count` is zero. The action count, error phase and rollback outcome
describe normal apply work; inspect `recovery_cleanup` separately. `status`
and ordinary apply omit the array but use the new envelope versions.

For global Claude Code hooks, plan v21 and apply result v27 add `resolved_path`
to action rows. It names the absolute settings file daem selected. `destination`
and `projection.config_path` keep the portable spelling `~/.claude/settings.json`.
Output inventory v7 makes the same distinction between `resolved_path` and `path`.

Plan v22 and apply result v28 set `removes_additional_entries: true` on actions
that replace or remove a copied skill directory, whether or not extra files are
present. For an unchanged skill, `live_hash` identifies the verified shipped
contents. Before a replacement or removal, daem checks the whole old directory,
including files it did not ship.

In output inventory v8, a managed skill's recorded `hash` covers its shipped
contents. An ownership-blocked row can likewise report the verified shipped
contents without reading files outside that set. Unmanaged directories are
still checked as a whole.

Plan v27 and apply result v33 add [`hook_asset_uses`](#reading-script-changes).
Output inventory v9 separates [the five roles of a managed script](#list).
Update readers of `targets`: an unresolved match can select a row without
adding a confirmed user to it.

In plan v28, a blocked `apply --dry-run --json` returns the plan and exits `1`
if daem could assess the work. Check `diagnostics` as well as `actions`: two
changes can conflict even when each would work alone. When `guidance` includes
a command, its `argv` previews a repair for the affected settings. Review that
preview before deciding whether to apply the repair.

Consumers must first distinguish `result_type: "cli_error"` from the expected
ordinary command envelope, inspect that family's `schema_version`, and reject
unsupported versions before interpreting its other fields. A consumer must not
infer compatibility from a version used by another family or command.

Every consumer-visible field addition, removal, rename, type or nullability
change, or semantic reinterpretation requires a version increment before
release. A same-version correction may only restore the documented shape and
meaning. Each daem binary emits one current version per envelope; it does not
negotiate or emit legacy variants. Until a command explicitly documents a
multi-version policy, consumers must update for a new version rather than
silently accepting it. Released version changes belong in release notes.

Diagnostic `code` values are an open set of identifiers. A supported envelope
version can gain new diagnostic codes without a schema increment. Handle an
unknown code according to its `severity`; do not assume that a documented or
previously observed list is exhaustive. This does not change the command's
exit-code, `has_errors`, or `check_clean` contract. Changing an existing code's
meaning or the diagnostic field structure still requires a version increment.

### Resource Names And Identifiers

Public resource classifications usually match the authoring CLI token:
`instruction`, `skill`, `hook`, `mcp-server`, `extension`, and `agent-config`.
In the manifest, use `[[agent_config]]`. Authoring a group uses `skill-group`;
inventory members remain `skill`. `hook_asset` keeps its TOML spelling and has
no direct add/remove command. A resource kind need not be supported by every
command.

Public `resource_id` values and human resource references use `kind/name`, such
as `instruction/project` or `mcp-server/context7`. The name remains literal,
including any slash, colon, percent sign or words such as `instructions`.
For commands that support the resource kind, prefer the separate `resource.kind`
and `resource.name` fields, or `list resources`' `kind` and `key`, rather than
splitting a reference. When a row has only `resource_id`, keep that public
reference intact. A `hook_asset` kind/key identifies its declaration, not an
add/remove operand.

Canonical `entity_id`, `subject_id` and output inventory `subject` values are
opaque identities, not command operands. For an agent configuration key, use
`key_path`: `["a/b"]` and `["a", "b"]` select different properties. Do not derive a
missing resource name or key from a subject. The opaque identifiers retain
their existing grammar and may contain `instructions` or `mcp_server`. Other
`kind` fields may describe an action, subject role, source or artifact rather
than a resource. TOML keys, embedded manifest blocks, diagnostic quotations of
source/schema syntax, and summary field names also retain their own spelling.

When migrating from v0.5.x, accept the new family version and update comparisons
against public resource names/references. Do not rename manifest keys, rewrite
stored IDs or change valid command inputs.

### Common CLI Failures

When a known leaf command selects JSON but fails before choosing an ordinary
result, it returns the `cli_error` family instead of an empty stdout plus human
error text. For example, `daem status --unknown --json` returns exit `2` with:

```json
{
  "schema_version": 2,
  "result_type": "cli_error",
  "command": "status",
  "error": {
    "kind": "usage",
    "message": "flag provided but not defined: -unknown"
  },
  "guidance": [
    {"kind": "command", "argv": ["daem", "help", "status"]}
  ]
}
```

`command` is the complete leaf name in the [flag inventory](#command-flag-inventory),
without `daem` or resource operands: for example, `add agent-config` or
`probe mcp-server`. Ordinary results follow their own command schemas.

`error.kind` is `usage` for CLI usage failures (exit `2`) and `operation` for
operation failures (exit `1`). A failure can include a
[permission protection observation](#reading-permission-protection) if the
command got far enough to check. Classification belongs
to the command, not the parsing or workflow stage where an error was found.
`error.message` is the owning diagnostic's primary cause, not a machine-stable
reason code.

`guidance` is always an array, possibly empty. Each entry has one form:

| `kind` | Fields | Meaning |
| --- | --- | --- |
| `note` | nonempty `message` | Context or bounded diagnostic evidence |
| `instruction` | nonempty `message` | Manual work, a template or a syntax example |
| `command` | complete `argv`, optional `message` | An argument vector beginning with `daem`; the message describes its purpose |

Guidance preserves the relevant basic-mode repair view, not every verbose path
or the full ordinary result model. Import failures retain every admitted
action-required skip, compact benign rows and explicitly report an exhausted
skip budget. Recover's no-journal planning failure keeps its path-neutral scope
and continuing-fence advice. A command remains manual advice if its required
context cannot be represented or disclosed safely. An argv is not authorization
to execute it, proof of prerequisites, or a promise that retry is safe. Run it
with the same directory/environment and preserve any stated selection context.

Existing valid invocation grammar is unchanged. For a malformed invocation,
format recovery can recognize a later `--json` after an unknown flag or unbound
operand. Declared values stay data: `--manifest --json` or MCP `--arg --json`
does not select JSON. An unconsumed `--` ends option recognition. For commands
using boolean flag syntax, the last valid JSON binding wins; an invalid binding
does not undo an earlier valid one. `version` retains its exact `--json` form.
Help retains its existing precedence and human output. `probe mcp-server` and
`refresh extension` report a missing name/id when an option occupies that slot;
options before the required name/id do not become a new successful syntax.

There is no root `--json` prefix. Unknown commands, unknown subjects and missing
command routes remain human usage errors. Startup failures and OS signals are
not common CLI results. Once an ordinary family is chosen, its failed or blocked
result remains in that family; projection, disclosure and output faults do not
produce a replacement `cli_error`, even when no stdout bytes were delivered.

If `apply --dry-run --json` or `apply --yes --json` fails while preparing JSON,
before entering execution or attempting delivery, it returns one
`cli_error` with `error.kind: "operation"` and exit `1`. A blocked plan or a
partial apply result still uses its ordinary schema. After apply enters execution,
it reports output failures on stderr without a replacement document, even if
execution did not change anything.

The common family makes no claim about effects: a command can fail after writes
but before returning its ordinary result. Existing signal exit identities and
[JSON stream exceptions](#json-stream-exceptions) still apply.

## `version`

`daem version` is an offline executable-identity query. It does not select a
manifest, inspect the environment, access the network, invoke a host CLI, or
require platform admission. `daem --version` emits the same one-line human
form. `daem version` accepts only `--json`, `--help`, or `-h`; the alias accepts
no arguments.

Human output is one stable line containing the embedded module version, full
revision, source state, Go toolchain, and `GOOS/GOARCH`. Missing build facts are
printed as `unknown`; a development or pseudo-version is preserved rather than
promoted to an official release version.

Version JSON schema version is `1` and has exactly these fields:

```text
schema_version version revision revision_time source_state vcs
go_version goos goarch
```

`revision_time` is source revision provenance, not a wall-clock build time.
Embedded facts identify the executable but do not prove that CI passed, that an
artifact came from a trusted publisher, or that a checksum or signature was
verified.

## `init`

```bash
daem init [--manifest <path>] [--force] [--dry-run] [--json|--verbose]
```

`init` creates a minimal manifest and writes by default. `--force` authorizes
replacement of an existing regular referent after revalidation. For a manifest
symlink, it overwrites the linked-to file and preserves the link. The old content
need not be a valid manifest. Init never creates a lockfile, statefile, cache,
recovery journal, or host file.

Default human output names the action, destination, and nearest next command.
`--verbose` adds the exact starter content. Init JSON schema version is `1` and
contains `command`, `mode`, `action`, `manifest_path`, and `content`.

## `import`

```bash
daem import --target <target> [--target <target> ...] [--manifest <path>]
  [--scope <scope> ...] [--source-dir <path>] [--merge]
  [--dry-run] [--diff] [--json|--verbose]
```

At least one target is required. Import observes supported live instruction,
skill, hook, standalone MCP, and source-exact extension forms and writes a new
or explicitly merged manifest plus copied source material. It never writes the
lockfile, statefile, managed host outputs, carrier claims, cache, or recovery
journal.

`--source-dir` defaults to `<manifest-basename>.d` beside the selected manifest.
A relative source directory must stay within the manifest directory and may not
be `.daem`, contain the manifest, or overlap daem-managed metadata.

Without `--merge`, the selected manifest must not exist. With `--merge`, it
must exist and decode as a valid current manifest before live resources are
scanned. Conflicts fail before mutation. Write-mode merge conflicts still
render admitted skip rows, including every actionable skip and its next action,
before the dry-run conflict hint. JSON and `--dry-run` human output already
include those rows in the completed plan. Unsupported or lossy live forms are
reported as skipped instead of being imported approximately.

Imported instruction files must be stable regular files no larger than 128
MiB. Import follows the selected path's parent directories but does not follow
a final symlink. Hook JSON files must be stable regular files no larger than 4
MiB and contain one UTF-8 JSON value with unique object keys and at most 64
levels of nesting. Standalone MCP config files must also be stable regular
files no larger than the selected MCP codec's 4 MiB document limit. These byte
rules are the same ones used when daem observes, applies, and recovers the
corresponding managed document. Files that violate an import boundary are
reported with a stable skip reason; no partial resource is produced from the
rejected file.

Skill import may resolve a top-level directory symlink, records its absolute
route, and rejects nested symlinks; root `SKILL.md` must be regular. Each tree
admits at most 100,000 entries, 64 descendant-directory levels and 4 GiB of
regular-file bytes in planning and staging. The containing skills root does not
consume a tree depth level. Source-identity observation and final freshness
checks each admit at most 400,000 entries and 16 GiB; neither widens per-tree
limits. Distinct duplicate/conflict routes count toward observation even when
later skipped; listed names still count on a nested-symlink exit. Shared routes
are hashed once.

A planning pass retains at most 100,000 immediate names across new distinct
resolved roots, 32 MiB of aggregate name bytes and 4,096 bytes per name. Reuse
does not recharge those names but revalidates exact inventory and live-root
bindings on reuse, after revision capture and before publication. Root/alias
changes abort, not return a partial preview. Every route contributing to a
merged import remains freshness evidence; the representative route supplies
bytes. Entry, kind, executable-mode or other identity changes during copying
prevent publication. Files are streamed; `SKILL.md` remains limited to 1 MiB and
extension inventories retain their host observer's bounded evidence through
publication.

**Skill exclusion freshness — NON-GOAL.** A missing or non-directory discovery
root, or a child excluded by eligibility checks such as a missing regular
`SKILL.md` or a nested symlink, records the classification observed during that
pass. Import does not promise that these excluded inputs remain absent or
ineligible until preview completion or manifest publication, nor that discovery
is an atomic snapshot of all configured roots. Rerun import to reconsider
inputs that became eligible. Such exclusions grant no publication authority.

This boundary does not relax freshness for imported sources, contributing
routes, captured root inventories and alias bindings, or evidence retained for
merge decisions, including merge no-ops. Existing limits, cancellation,
operational-error handling and skip diagnostics also remain unchanged. The
maintainer has selected this boundary rather than universal exclusion
freshness; reopen it only if the owning product contract changes or an excluded
fact is used as authority for publication or a merge decision.

Import refuses preview and write modes while an interrupted apply journal is
active, before scanning live agent files. Run `daem recover --dry-run` first.

Default output shows target/scope totals, resources, destination, next commands
and skip counts: `action_required` needs a live-source or authoring decision,
`unsupported` is outside this version's support, and `informational` is expected
discovery/deduplication noise. Every admitted actionable skip has a next action.
One planning pass admits at most 4,096 skip rows and 256 KiB of aggregate
dynamic diagnostics; a `detail` over 4,096 bytes becomes a whole-value digest
and byte count. Ordinary producer failure/cancellation discards that producer's
rows. Aggregate exhaustion instead aborts before plan/write. Human mode prints
the bounded retained rows once with a diagnostic-budget marker on stderr. JSON
returns a common CLI failure with the basic retained view and omission advice,
not an ordinary import plan.

Unsupported/informational skips are compacted by target/reason. `--verbose`
shows every admitted per-path skip in success and no-resource failure, plus
clean scan/resource/merge rows for successful plans. Write-mode merge conflicts
print the same skips before the dry-run hint. JSON retains all admitted typed
rows with target, scope, category and optional stable action hint. Successful
import writes point to lock preview, then `apply --manage-existing --dry-run`
after lock: import itself never registers outputs or recommends `--yes`.

Extension import covers Codex global, Claude Code project/global, OpenCode
project/global, and Pi project/global exact source rows. Generated ids are
deterministic, existing exact declarations retain their ids, and merge
preserves existing manifest bytes and relative order. Conflicting ids,
duplicate host load identities, or contradictory native and manifest order
fail before mutation. Antigravity installed state does not retain enough source
provenance to reconstruct a declaration, so those rows are reported as
`source_provenance_unrecoverable` skips.

## `import agent-config`

Capture explicitly selected values from one physically stored native document
into a local source. It does not collect defaults or effective layered settings,
resolve environment references, run commands, or discover generic settings during
ordinary `import`.

```bash
# Initial capture; add --merge only when the selected manifest already exists.
daem import agent-config pi-ui --target pi --scope global \
  --config-path settings.json --key /quietStartup --key /tuiMode \
  --source-dir ./daem.d --dry-run --diff

# Existing declaration: use only its declared source membership.
daem import agent-config pi-ui --update-source --dry-run --json
```

Initial capture requires one target and scope, a `--config-path` relative to the
agent's configuration root, and either one or more RFC 6901 `--key` selectors or
explicit `--ownership document`. A selected object expands into its current
atomic leaves; arrays, nulls and nested empty objects remain atomic. Missing
initial values fail the complete operation. Whole-document capture preserves raw
bytes under the destination's admitted grammar. The preview omits arbitrary
whole-file contents.
Initial capture creates a new id and a new local file under
`<source-dir>/agent-config/`; it never overwrites a source destination. Without
`--source-dir`, the directory is the manifest's basename with `.d` instead of its
extension. To merge an initial capture into a manifest with an existing
nonempty inline `agent_config` array, convert it to `[[agent_config]]` blocks
first. Initial-only placement and source-directory flags cannot accompany
`--update-source`.

An update selects the existing source's declared keys; optional `--key` selectors
may narrow that selection, not acquire host siblings. Missing managed values are
removed from the source, including newly empty structural parents. Unselected
source values and comments remain intact. A missing whole document instead
previews declaration retirement and leaves its old source file untouched.

Capture edits a **named source file**, not a resource-private copy. The preview
shows its exact path and referent, known affected references in the selected
manifest, and warns that other manifests or programs may also read it. It does
not enumerate every reader or establish exclusive ownership. To isolate an
update, specify `--source NEW_LOCAL_SOURCE`; that destination must not exist and
the declaration switches to it. Only writable local vendor sources may be
updated; Git, S3 and cache material are not edited.

Literal values, including credentials, may be saved as plaintext or committed
to version control. Selected values are masked for display, but storage retains
the original values; masking is not a secret-free certification. Approval and
stale checks use actual data before masking. Interactive writes require terminal
stdin, stdout and stderr. For noninteractive writes, review `--dry-run --json`,
then repeat the same request with `--yes --expect-plan FINGERPRINT`, using its
`fingerprint`. A changed plan requires another review. `--diff` requires
`--dry-run` and shows selected values only, not unrelated source or manifest data.

Only source/declaration artifacts change. Capture does not change host files,
regenerate the lock, register ownership, or apply settings. After initial capture,
run `lock`, `apply --manage-existing --dry-run`, then `apply --manage-existing`.
After an update, run `lock`, `apply --dry-run`, then ordinary `apply`. Inspect the
printed manifest-scoped commands. If the manifest operand cannot be disclosed,
the next step asks you to use the same manifest instead of printing the command.
When [switching a changed file from whole-file to key ownership](manifest.md#whole-files-and-ownership-changes),
capture replaces the selected values in the source; it does not save the old
desired values for automatic restoration. Finish switching ownership before
making further changes to the desired values.

Capture and recovery both return `command: "import agent-config"`. In JSON
schema 3, `operation` identifies the work; `mode` tells whether it ran:

| `operation` | Preview `mode` | Successful write `mode` | What it does |
| --- | --- | --- | --- |
| `capture` | `dry-run` | `captured` | Creates a local source and declaration, updates an existing capture, or retires the declaration. |
| `recovery` | `dry-run` | `recovered` | Settles the recorded source/declaration transaction and exits without reading new host values. |

In a capture result, `declaration` is the name accepted by the command.
`source` names the selected local source, and `referent` names the file it
resolves to; these differ when the source is a symlink. `known_references[]`
identifies readers in the selected manifest by `resource` and `path`.
`resource` can be a position such as `skill_group[0]`, not a command operand.
Each `keys[]` row has a `key_path` array, `before_present` and `after_present`, and
display values `before` and `after` for the selected setting. Use the presence
flags to distinguish a missing value from a masked one. Different values can
have the same masked display; do not use the masking text to compare or approve
values. Whole-document capture returns `keys: []` and omits the file contents.
`next_steps` lists suggested commands or instructions. A recovery result reports
`manifest`, `source`, `referent`, `known_references` and `recovery` instead of
selected keys.

### Retrying `import agent-config`

If an approved write fails or you lose its response, **do not resend the
write**. Keep the same working directory, environment, manifest, source and
selectors. Replace `--yes --expect-plan FINGERPRINT` with `--dry-run --json`.
Proceed only if that invocation exits `0` with a complete `import agent-config`
schema 3 result and `mode: "dry-run"`. Then read `operation`:

- **`operation: "recovery"`:** Review the named files and `recovery` direction.
  `finalize` keeps the completed writes; `rollback` restores the previous state.
  To approve that recovery, use *its* `fingerprint` with `--yes --expect-plan`.
  The command rechecks the evidence under lock and runs only the recovery. Stop
  there. After `finalize`, review the usual lock and apply steps above if you
  intend to deploy the changes. After `rollback`, preview a new capture only if
  you still want one.
- **`operation: "capture"`:** Stop the retry and compare the current manifest
  and source with the changes you intended. Even an identical fingerprint does
  not tell you whether the earlier write completed. A new capture needs its own
  review and approval.

Stop if there is no usable preview, you cannot identify the operation, or a
recovery does not specify `finalize` or `rollback`. A `cli_error` does not tell
you whether the earlier write completed. Do not add `--merge` or
`--update-source` to make the retry succeed.

Recovery refuses unrelated pending work. It requires matching evidence and a
source that the request or current declaration identifies independently of the
marker. If only temporary files remain without a valid marker,
[preserve them for inspection](troubleshooting.md#manifest-metadata-update-was-interrupted).

When switching sources or retiring a declaration, daem keeps any blank lines
and standalone comments after the edited block. It can also finish an interrupted
switch or retirement from a version that removed those lines, if the transaction
uses a version 4 marker. Finish pending capture recovery before downgrading:
older versions may reject the edit that preserves those lines.

## `add`

```bash
daem add extension <id> <source> [options]
daem add instruction <name> <source> [options]
daem add hook <name> <event> <command> [--matcher <matcher>]
  [--timeout <duration>] [options]
daem add agent-config <id> <source> --target <target> --scope <scope>
  --config-path <path> [--ownership keys|document] [--syntax <syntax>] [options]
daem add mcp-server <name> <command> [--arg <value> ...] [options]
daem add skill <source> [--path <repo-path>] [--ref <git-ref>]
  [--name <installed-name>] [options]
daem add skill-group <source-root> --member <name>
  [--member <name> ...] [--path <repo-path>] [--ref <git-ref>] [options]
```

Every leaf accepts `--manifest`, repeated `--target`, applicable `--scope`,
`--dry-run`, `--diff`, `--json`, and `--verbose`. Add writes by default. It
builds and validates a prospective manifest and lockfile, then commits both
together. A prospective validation failure leaves both files unchanged.

Repeating an already-satisfied add succeeds without an extra flag. It reports
`change: unchanged`, not a duplicate warning. The declaration identity and
requested settings must match, and its effective targets must cover the
request. Scope and target omission rules vary by resource. An unchanged result retains all declaration bytes,
including manifest-only settings. A different source, identity, or conflicting requested setting
remains an error, not an overwrite request.
Adding targets to a matching explicit target list remains a real change.
Broadening inherited targets still requires a manual manifest edit.

An unchanged declaration still goes through full prospective lock validation.
Write mode may rewrite equal manifest bytes and create or refresh the lockfile;
`unchanged` is not a promise of no I/O, no source resolution, or an already-fresh
lock. Unavailable sources and other validation or transaction failures still
fail the command. Dry-run does not write either file or persistent source cache.

Common authoring is intentionally curated:

| Resource | CLI owns | Manifest owns |
| --- | --- | --- |
| Extension | id, one opaque carrier-native source, target, scope | carrier spelling and lifecycle/contribution policy |
| Instruction | name, local/Git source, Git file path/ref, target, scope | S3 source and target-specific placement |
| Hook | name, event, command, matcher, timeout, target, scope | status text, target overrides, assets, non-command handlers |
| Host configuration | ID, prepared local/Git/S3 file, target, scope, host path, ownership, syntax | the same declaration fields; target profiles define placement and reservations |
| MCP server | name, portable command, ordered args, env refs with uppercase source names, target, scope | exact absolute command path, other env source-name spellings, remote transport, auth, cwd, tool policy |
| Skill | source, Git path/ref, installed name, target, scope | resource id, install mode, repair and source policy |
| Skill group | source root, exact members, Git path/ref, target, scope | selectors, install mode, repair and per-member policy |

### `add agent-config`

```sh
daem add agent-config preferences ./prefs.toml --target codex --scope project \
  --config-path config.toml --dry-run --diff
```

Supply a prepared source file separate from the destination, manifest, and
lockfile. Set one target and one scope. `--config-path` selects the destination
relative to the [agent's configuration root](manifest.md#agent-configuration).
The default ownership is `keys`: every selected value in the source is managed.
Choose `--ownership document` for a dedicated file. Omit `--syntax` to use the
target and path default.

- **Local file:** A relative operand is relative to the invocation directory.
  A project source under the manifest directory is stored as a relative path;
  a global local source is stored as an absolute path. Prefix a name such as
  `prefs:v2.toml` with `./` to distinguish it from an SSH locator.
- **Git file:** Supply `--ref <ref>` and `--path <repo-path>`, or use
  `owner/repo/path` with `--ref` instead of a separate `--path`. Here `--path`
  selects the source file, not the destination. An absolute local repository
  path is also accepted with Git options.
- **S3 file object:** Use `s3://bucket/key`, with optional `--version-id` and
  `--region`. Use the normal external AWS credential configuration.

Add accepts both `[[agent_config]]` blocks and existing inline arrays. The same
ID with the same source and settings preserves the declaration and still
refreshes the lock. A different source, placement, ownership, or syntax choice
under that ID is an error. Add never captures or changes the host file. After
writing the declaration, preview with `daem apply --dry-run` before applying.
If an ID begins with `-`, put all flags before `--`, then give the ID and source.

### Other add resources

Git instructions require an explicit `--ref` and a repository file path:

```bash
daem add instruction project acme/guidance --path instructions/AGENTS.md --ref main
```

`acme/guidance/instructions/AGENTS.md --ref main` is equivalent shorthand; do
not combine an embedded path with `--path`. Without Git options, ordinary paths
remain local file sources. Directory and link sources are rejected during lock
preflight. S3 instruction sources remain manifest-only.

Hook `<command>` is one opaque shell-command string. Hook timeout is a positive
duration such as `30s` or `2m` and must be exactly representable as whole
seconds. MCP `<command>` is one portable executable token, not a shell command;
`--arg` preserves argv order and duplicates. Exact machine-local MCP
executables use the manifest-only `command = { path = "/absolute/path" }`
form; `daem import` also emits that form for supported host entries with an
absolute command.

MCP `--env-from CHILD=SOURCE` declares a child-to-host environment-variable
reference; repeat it for each mapping. Both sides are names, not values.
`SOURCE` must match `[A-Z_][A-Z0-9_]*`; it is never converted to uppercase or
looked up during authoring. `CHILD` retains the manifest's name rules, and
the selected target/scope must admit the mapping. This CLI-only convention
does not restrict mixed-case source names in the manifest or accepted imports.
Use the variable's name literally, not its shell-expanded value. An uppercase
string can still be a secret, so this convention is not credential detection.

Repeating MCP add requires the complete matching environment map, independently
of flag order. Added, removed, changed or omitted mappings conflict with an
existing declaration; add does not merge them. To change an existing server,
edit the manifest, inspect `daem lock --dry-run`, then run `daem lock`.
Remove/re-add does not preserve manual-only fields.

Inputs refused by the `--env-from` name check, and MCP add's argument-shape
and binding errors, omit submitted values from human and JSON diagnostics.
Names that pass the check can appear in later placement or duplicate-mapping
diagnostics. This is not a guarantee that all misplaced input disappears:
`--arg` accepts literal data that can be stored and displayed, and a value
accepted as a `--manifest` path can appear in later path diagnostics. Output
suppression does not erase shell history, process arguments or external records.

For example, preview adding a Pi server to the project:

```sh
daem add mcp-server demo node --arg server.js --env-from TOKEN=DEMO_TOKEN \
  --target pi --scope project --dry-run --diff
```

Use `--scope global` for the Pi agent root. For the first or any later
server, add writes just the binding and updates the adjacent lock as usual.
It checks [active Pi names](manifest.md#mcp-servers) before editing. It does
not run Pi, choose a reader or add an extension. If daem already manages
older Pi entries, [upgrade them](install.md#upgrading-pi-mcp) before adding
to the same file.

Extension source is one opaque operand validated against the selected target's
supported carrier row. Registry and host-source spelling are not separate CLI
ontologies. Global carrier mutation always requires explicit global scope.

Skill Git refs accept a strict branch, tag, or full 40/64-hex object id. Root
skills may omit `--path` or use `.`. Skill groups list exact direct children
with repeated `--member`; discovery selectors and regex/glob behavior remain
manifest-only. A named group's authoring identity is its exact member set,
independent of member order. Repeating that group can be unchanged or merge
explicit targets. Add does not split overlapping groups, regroup direct skill
declarations, or edit selector-backed membership; those edits remain manual.

Default output names the semantic resource change plus manifest and lock
outcomes, including an unchanged lockfile. It omits the full prospective TOML
and source internals. `--verbose` adds bounded normalized and lock evidence; `--diff` owns
the exact manifest delta. An empty delta is reported as
`manifest diff: unchanged` rather than a context-only diff.

## `remove`

```bash
daem remove extension <id> [options]
daem remove instruction <name> [options]
daem remove hook <name> [options]
daem remove agent-config <id> [--target <target>] [--scope <scope>] [options]
daem remove mcp-server <name> [options]
daem remove skill <resource-key> [options]
```

Every leaf accepts the same shared authoring options as add. Remove writes by
default and transactionally refreshes the lockfile. Use keys from
`daem list resources`, or read `agent_config.id` in the manifest for an
agent configuration. A missing resource or a selection matching no declaration
is an error, including repeated removal. When the manifest supplies an exact
name under other selectors, a case variant, or a name one character edit away,
stderr includes up to three available-selection command hints. Hints use actual declaration keys and
scope/target values; they do not change or execute the removal request.

Omitted target and scope selectors remove one unambiguous whole resource.
Selectors narrow or disambiguate; they do not inherit add defaults. Removing
the last selected target removes the declaration. A partial target removal from
a multi-member skill group is rejected because its target set is shared; split
the group in the manifest first.

Remove changes desired and locked state only. Host file deletion, config
binding removal, and supported route effects are later apply work. It never
means unconditional carrier uninstall, package/cache cleanup, credential
deletion, trust reset, or contribution-level mutation.

`remove agent-config` removes the complete declaration from a block or inline
array. `--target` and `--scope` assert its effective placement; they do not
select part of a declaration. If an ID begins with `-`, put the flags before
`--`, then give the ID. The removed source need not still exist unless
another declaration uses it. All remaining sources must resolve for the new lock.

The result identifies whether the removed declaration specified keys or a
whole file. Preview actual cleanup with `daem apply --dry-run`: cleanup follows
retained management, which can differ from the last declaration edit. Apply
removes managed keys and keeps unrelated settings, or removes an unchanged
managed dedicated file.
If [drift blocks cleanup](troubleshooting.md#agent-configuration-removal-is-blocked),
inspect the changed keys or file before deleting anything. To keep the host
values or file and release management, use
[`unmanage`](#unmanage) followed by [`release`](#release) instead of applying the removal.

Removing a Pi MCP row leaves extension declarations alone. A later apply
uses the recorded file format and ownership to remove the managed entry,
including its options, without running Pi. Another definition may take
effect. Daem neither selects a fallback nor removes a package on the server's
behalf. To keep the entry, [exclude it](#unmanage) instead.

For extension rows, removal expresses desired relation absence. Manual deletion
of the same row followed by `lock` produces the same later status/apply
semantics. If durable state proves that daem manages the exact relation, a
later supported apply plan may remove it through the disclosed host-native or
direct-config route. If that authority is absent, ambiguous, stale, or
unsupported, apply blocks without mutating visible host state.

Confirmed apply may remove a daem-managed selector-shaped Antigravity relation
only after fresh residual correlation and the last-daem-known-consumer check. It
invokes `agy plugin uninstall <plugin>`, never the marketplace selector, and
settles only when both the selected import row and plugin directory are freshly
absent. Partial or uncertain outcomes retain claim and pending state for retry;
already-absent state retires without invocation. See [host
integrations](host-integrations.md) for the remaining scope and non-claims.

Pi package rows currently admit this later apply step for project and explicit
global scope. Project removal invokes `pi remove <source> -l`; global removal
invokes `pi remove <source>`. Daem retires the exact claim only after fresh
settings-row absence plus scoped npm/Git artifact absence or unchanged local
source content. Partial removal retains recovery state for a later fresh
verification and does not authorize unrelated package, cache, trust, session,
or local-source deletion.

## `unmanage`

Use `unmanage` when the installation should stay but daem should stop managing
it. The command writes an [exclusion](manifest.md#management-exclusions) and
keeps the recipe. **It does not give up any local claim.** Use
[`release`](#release) to do that here, or review `daem apply --dry-run` to
reconcile the whole workspace. Other workspaces using the same manifest
keep their records until they act on the change.

For example, to take over the `model` setting yourself while leaving the
other keys under management:

```sh
daem unmanage agent-config preferences --key /model --dry-run --diff
daem unmanage agent-config preferences --key /model
daem release agent-config preferences --key /model --dry-run
daem release agent-config preferences --key /model --yes
```

**Upgrading from v0.7.2:** `unmanage extension` used to combine a declaration
edit and a local release. To keep an extension installed, use
`daem unmanage extension docs` followed by `daem release extension docs`.
Update scripts that depended on the old exit status or JSON before running them.
See [interrupted transactions](troubleshooting.md#manifest-metadata-update-was-interrupted)
if a previous write did not finish.

### Selecting resources

All four commands accept `<kind> <id>...` or a single `kind/id` reference.
Kinds are `instruction`, `skill`, `hook`, `hook_asset`, `mcp-server`,
`extension` and `agent-config`. Use the names of individual skills, including
members of a group. IDs are literal: `daem unmanage skill hook lint` selects
two skills. Put options before `--` for an ID starting with a dash.

Use `--manifest` to select a workspace and `--scope` or repeated `--target`
to narrow the selection. Hook assets have no target. Specify one `--key`
with one key-owned agent configuration to select an exact non-root JSON
Pointer. Without it, the selection covers the resource, not just the keys
that happen to exist today. If a placement is ambiguous, narrow it before
retrying. Daem checks the entire selection before offering a change.

If Codex and Pi share a skill tree, excluding Pi alone still lets daem
create, adopt with consent, or update it for Codex. Pi can see those changes.
Exclude both targets to give up that tree, or use separate supported locations.

`unmanage` can narrow a matching lock without fetching sources. If the recipe
is already gone, give the exact scope and target, for example
`daem unmanage extension docs --target codex --scope global`. If the command
leaves a missing or stale lock alone, run `daem lock` before applying.
Local release does not require that step.

You can exclude an older Pi name such as `my.demo` without renaming it or
excluding a separate Codex recipe. Exclude or release a Pi package separately
from the server. If dropping a package would leave a dangling reference in an
old lock, `unmanage` writes the exclusion but leaves the lock for `daem lock`.

## `manage`

Clear an exclusion when you want to manage the resource again. Daem needs
a matching lock and a recipe that supplies the selection. It restores the
active lock entries using retained version choices where available. It does
not capture local values. Like `unmanage`, it writes by default. Use
`--dry-run` to preview and add `--diff` to see the manifest edit.

```sh
daem manage agent-config preferences --key /model --dry-run
daem manage agent-config preferences --key /model
daem adopt agent-config preferences --key /model --dry-run
```

If you never released the installation, its management can continue.
Otherwise, [adopt](#adopt) an eligible match or review the ordinary apply
plan. Restoring a Pi server requires a valid [active name set](manifest.md#mcp-servers)
across both scopes before the edit.

To lift a whole-configuration exclusion, omit `--key`. This keeps separate
key exclusions. Lifting a single key under a whole exclusion would
also expose other keys, so daem refuses it.

## `attach extension`

Use `attach extension` when daem already manages a Codex plugin but the
record predates Codex home tracking. Specify the original home where you
installed or adopted it, and name each record by its extension ID. The IDs
refer to existing records for the selected workspace, even if you have
already removed the declarations and regenerated the lockfile.

```bash
daem attach extension documents --original-home "$HOME/.codex" --dry-run
daem attach extension documents --original-home "$HOME/.codex"
```

In this example, `documents` was managed at the default Codex home. Supply
the actual original home if it was different. Relative paths start at the
manifest directory; `CODEX_HOME` does not select the attachment location.

The preview names each plugin and reports whether its exact entry exists in
that home's `config.toml`. A cache without that entry does not qualify. If
any new attachment lacks exact evidence or has unfinished work, daem will
not write the selection. A record already attached at that home is left
unchanged and does not block the others. A record at a different home cannot
be moved with this command. If inspection fails, check the supplied path
and configuration before retrying.

To write, review the records and the observed home in a terminal and confirm
once. If every record is already attached at that home, there is nothing to
confirm. Recording a home lets future apply runs manage or remove those
plugins when that home is selected. The command does not run Codex or change
plugin files, the manifest, the lockfile, or pending work. To give up
management instead, [exclude the extension](#unmanage) and [release it](#release).

`--dry-run --json` emits attachment schema version `1`. The report includes
`original_home`, `observed_home` when resolved, and a `records` array with
the extension IDs, exact plugin names, and a per-record `observation` and
`decision`. Decisions are `record_home`, `already_attached`, `different_home`,
`unfinished_work`, or `no_exact_evidence`. An ineligible selection returns
`eligible: false` and exits `1`.

## `adopt`

Bring existing matches under local management. The [resource selection](#selecting-resources)
must resolve to one installation per ID. The command needs an active recipe,
a current lock and an exact, eligible match. It checks the selected resources
and required dependencies without running host commands. It cannot install
missing content, replace a different value, or change the scope of ownership.

For example, after an import and lock, you can adopt just two of the existing
skills. Other matching skills stay unmanaged:

```sh
daem adopt skill oracle lint --dry-run --json
daem adopt skill oracle lint --yes --json
```

Naming a resource consents to adoption. You still need to approve the change.
An unowned hook handler needs that consent even if daem already manages a
sibling in the same file. If the handler requests a script, daem can adopt
a matching file with it or reuse an already managed match. You can also
adopt the script first. Doing so does not adopt any handler. Select
`hook_asset` by name without `--target` for either handoff.

To create or update content, add a consumer to a shared skill or instruction,
or change ownership from keys to a whole file, review [`apply`](#apply) instead.

## `release`

Give up local management without removing the installation. First
[exclude the selection](#unmanage). Removing the recipe alone requests
removal, not release. Daem checks its own records and claims even if the
source is gone, the lock is stale or the installed value has changed.
If the manifest itself is absent, only a whole `agent-config` can be
released from retained records. An unreadable manifest still blocks release.

```sh
daem release extension docs --dry-run
daem release extension docs --yes
```

`daem release skill debug` checks group patterns without reading the
group's source. Suppose your records show only Codex using
`.agents/skills/debug`, its recipe is gone, and an Antigravity CLI group
could install `debug` there. If you excluded Codex, daem warns and lets
you release the directory. If you excluded only Antigravity CLI, daem
refuses: the pattern alone can't prove the group includes `debug`.

If you want daem to keep managing the directory when the group needs it,
run `daem lock` and `daem apply --dry-run` **before releasing it**. With
a matching tree, ordinary apply can switch users in place if the group
includes `debug`, or release the directory if it doesn't.

If you release first and the group later supplies `debug`, lock again.
While Codex stays excluded, use `daem adopt skill debug --target antigravity-cli`
to bring the matching tree back under management. `apply --manage-existing`
isn't enough for this ID.

Releasing a hook leaves its handler in place. If it was the last managed user
of a script, daem hands the file back too. If another managed hook uses it,
daem keeps managing it but will leave this copy on disk when that last user
leaves. If the records cannot establish whether to hand back the file,
daem stops. You can explicitly exclude and release the script itself
without releasing its handlers.

Use ordinary apply to drop just one consumer of a shared skill or instruction
that stays managed. Releasing an extension cannot cancel a pending Pi pin change.

### Approval and results

Neither local command edits the manifest, lock or installed content. Both
accept the same [selectors](#selecting-resources). Preview with `--dry-run`.
For writes, confirm in a terminal or use `--yes`. With `--json`, specify
either `--dry-run` or `--yes`. **`--yes` approves the current request**, not
an earlier preview. Neither command accepts `--expect-plan`, `--only`,
`--manage-existing` or `--ignore`. Daem rechecks the selection and the
direction of the change under the write leases.

JSON previews use reconciliation plan version `28` and writes use apply
result version `33`. The `command` field identifies the operation. The `handoff`
object lists the requested `resources`, any `targets`, `scope` or `key` you
specified, and `change_required`. An `adopt` preview reports the selected
`lockfile`. A `release` preview omits it because release does not read the lock.

A retry may have no work left. Check the write outcome before assuming that
management changed. If the release outcome is uncertain, inspect
`daem recover --dry-run` in the original workspace before retrying.
Recovery does not start later work.

### Reading script changes

`hook_asset_uses` compares the proposed changes at each script destination.
A move can have two rows. A release comes before reconciliation. Each
phase starts from the previous phase's proposed result. An unchanged retry
returns `[]`. These rows don't add to `action_count` or expand the request.

- `before` and `after` are `null` for an unmanaged file. Otherwise they show
  the same target lists as `list outputs` and whether daem must leave this
  copy in place (`retain_installation`).
- In `hooks`, a null side means daem does not manage the handler. For a
  managed handler, `substitution` records whether daem verified the script
  as an input to this command. `reference` says whether the recorded command
  points at this installation. Either answer can be `null` if unknown.
  `accepts_request` identifies a request that would be fulfilled now.
- `file_work` describes creation, adoption or repair. It lists the requesting
  targets and whether the work depends on a handler change. Check
  `keep_if_deferred` to see if file work can go ahead even if all those
  handlers must wait. For reuse, handback or removal this field is `null`.
  Check the path actions for removal.
- `withdraw_targets` lists the parts of a preparation or older record selected
  for withdrawal even if no request is fulfilled. For example, if accepting
  Codex would clear a two-tool preparation but Codex is deferred, the other
  part stays unless its withdrawal was approved separately.

A write can stop after release. Check `path_release.outcome` and
`path_release.remainder_attempted`, as well as errors and `deferred_outputs`.
A planned row does not tell you that a write succeeded.

## Authoring JSON

Init uses schema `1`. Add, remove, import, manage and unmanage share version `8` of the
[manifest-authoring JSON family](#json-schema-contract) with these common fields:

| Field | Meaning |
| --- | --- |
| `command`, `mode`, `operation` | operation identity and dry-run/write mode |
| `manifest_path`, optional `source_dir` | selected durable destinations |
| optional `lockfile` | adjacent lock path and would-write/written/unchanged status |
| `resource_count`, `change_count`, `changes` | addressed resources, change-row count, and typed change rows |
| add `unchanged` | optional array of already-satisfied `{kind, name}` resource identities |
| `has_errors`, optional `warnings` | result classification |
| `manage` and `unmanage` | `policy` (`proposed`, `written` or `unchanged`), `selected`, optional `placements`, `needs_lock` and `next_step`. Both `management` and `host` are `unchanged`. |
| import `summary`, `scans`, `skipped`, `merge_results` | exhaustive observation and merge rows |

For an already-satisfied add, `resource_count` is `1`, `change_count` is `0`,
`changes` is `[]`, and `unchanged` contains the addressed resource. It has no
prospective manifest block and does not generate a duplicate warning. Its
`lockfile.status` independently reports `would_write`, `written`, or
`unchanged`. Adding one new Pi server produces one declaration change.
`manifest_block` shows the actual TOML edit, with no `backend` or package
selection.

For policy edits, `selected` lists the addressed units, including any exact
`key` pointer. `changes` lists the edits, and `change_count` is its length.
A lock can be `unchanged` while `needs_lock` is true. For shared paths,
`placements` distinguishes all declared `consumers` from the targets still
`managed` by the recipe. These are not claims about the local installation.
Resource names and references follow
[Resource Names And Identifiers](#resource-names-and-identifiers).
Consumers must explicitly accept the current manifest-authoring version in the
[version table](#json-schema-contract).

Each import `skipped` row contains exact `target`, `scope`, `live_path`, and
stable `reason` code values plus one stable `category`. Optional `detail`
contains at most 4,096 bytes of non-authoritative diagnostic context and never
changes classification. `action_hint` is present only for `action_required`
rows and is a machine code rather than human next-action prose. Codex inline
Hook snapshot failures retain the same specific symlink, non-regular, size, or
changed-during-read reason used by standalone Hook snapshots. MCP canonical
invalidity and provider-lossy documents are actionable repair reasons; unknown
or untyped MCP projection codes become `mcp_projection_unclassified` and remain
actionable. Unknown future reason codes default to `action_required` so default
human output cannot silently compact them.

Imported extension changes use `resource.kind = "extension"` and include the
exact `carrier`, `target`, and `scope`. A source identity proven public by the
carrier grammar is emitted unchanged. A local or opaque source is replaced by
a deterministic `redacted:sha256:...` value and sets `source_redacted = true`.
Credential-bearing extension sources are rejected at manifest and import
ingress, so no output mode prints their values. Import summary rows include an
`extensions` count; scan rows identify their resource kind so extension
inventory evidence is not reported as a skill scan.

Projection-specific import merge rows include a canonical `subject_id` in
`kind/namespace/key` form. It distinguishes rows that share an aggregate
`resource_id`, such as project and global MCP projections with the same server
name. Aggregate-level merge rows omit `subject_id`.

Human next-command prose is deliberately absent from the current authoring
envelope. JSON CLI misuse or failure before an ordinary result uses the separate
[common CLI failure family](#common-cli-failures), including basic repair guidance.
An import conflict has a valid result envelope, so it emits JSON with
`has_errors: true` and exits `1`.

## `lock`

```bash
daem lock [--manifest <path>] [--dry-run] [--json|--verbose]
```

Lock parses and normalizes the whole manifest, resolves and validates lockable
sources, expands skill-group selectors, computes replayable skill repairs when
authorized, and writes `daem.lock.toml` beside the selected manifest by default.
New locks use [schema 9](install.md#lockfile-schema-9).

`lock` reads local files and mutable S3 objects again. It keeps the recorded
Git commit or immutable S3 version for a resource whose source still matches.
If that version is unavailable, the command fails rather than switching to
the latest one. A new source needs a new resolution. The same rules apply
when `add` or `remove` regenerates the lockfile.

To move to a newer version of a branch, tag or versioned object, use
[`update`](#update).
A lock write can reuse [a cached full Git commit pin](manifest.md#sources)
without contacting the remote.

`--dry-run` resolves sources from the selected manifest and compares with the
lockfile as it stands when a comparison is available. It does not check or
clear the selected workspace's local recovery records. Source resolution uses
a temporary cache and leaves the persistent cache and lockfile unchanged.
Legacy user-state and shared metadata checks still apply. A successful preview
does not mean `daem lock` can write. Working files and sources that need a
new resolution can change between preview and write.

Before writing, `lock` can clear an interrupted update's recovery record if the
record covers only the selected manifest and its default lockfile and both
files already match the recorded result. It verifies the files and the record
before removing the record, then resolves sources for the requested lock write.
If an already-retired apply journal blocks that cleanup, the same lock write
can clear its verified remnants first. A lock write that has no pending
manifest/lockfile update leaves journal recovery alone.
See [interrupted manifest updates](troubleshooting.md#manifest-metadata-update-was-interrupted)
if the recorded files do not match or an active journal blocks cleanup.

If the first non-comment, nonblank line identifies lockfile schema 7, 8 or 9
but the TOML body is damaged, `lock` can rebuild the entire file from the
current manifest and sources. Preview the rebuild with `--dry-run`. The file
must remain the one that was checked, and its destination must not overlap the
manifest or a local source. Unknown or newer versions, unreadable files, and
valid TOML with unrecognized lock contents are preserved. `apply`, `status`,
`outdated`, `update`, and commands that edit the manifest and lock together do not rebuild
a damaged lock.

Default output says that no changes were applied to agents before it lists
lockfile changes. The list uses `+` for added resources, `-` for removed
resources and `~` for resources that remain locked but changed:

```text
Lockfile changes:
  ~ skill/notes
      targets (project): claude-code, codex -> codex
  - instruction/project
      file source: project
      targets: codex (project)
```

The arrow also shows target changes within a shared placement when the placement
itself is unchanged. If another placement still covers a target, removing a
placement does not show that target as lost. The list identifies distinct
placements when their targets and scopes overlap. Source-only facts have no
target. Changes to the desired extension order are listed separately. When
the old lock cannot be compared, daem explains why instead of listing additions
or removals.

The fields describe locked inputs, not predicted writes. For example,
`source fingerprint: changed` refers to the content hash, which includes
executable status. It can change even when the normalized instruction output
is already current. After writing a lockfile, follow the preview hint to see
what `apply` would do.

When both locks record a direct resolution of their source, the default
summary lists the source change without a separate `derivation` reason.
It keeps the derivation reason for changes involving a recorded transform.

The `destination path` reason appears only on an `agent_config` resource
row. It reports a change to the recorded target path without printing
either path, and appears alongside any source changes. Syntax or ownership
changes at the same path do not get this reason.

`--verbose` lists lock entries by change status, including unchanged entries,
and includes complete consumer sets, placement IDs, safe subject references,
bounded resolution details and before/after order members. Its `changed=`
field distinguishes source identity, resolved revision, file or directory
kind, content hash, and other changes to the locked contract. A changed
agent configuration destination is `agent_config_destination` in this list.
If no named reason applies to a changed entry, the reason is `locked_contract`
(`locked contract` in the default view).

## `update`

```bash
daem update [<kind> <id> | <kind>/<id>] [--manifest <path>] [--dry-run] [--json|--verbose]
```

Use `update` to follow Git branches and tags or to fetch the latest version
of an S3 object with no declared `version_id` and an immutable version in the
lockfile. With no argument it checks all such sources. It leaves local files,
mutable objects and explicitly pinned versions out of the update. To change a
fixed version, edit the manifest and run [`lock`](#lock).

For example, if `skill/notes` and `instruction/project` both follow `main`,
these commands update only the skill, then show the proposed host changes:

```bash
daem update skill/notes --dry-run
daem update skill notes
daem apply --dry-run
```

You can select a `skill`, `instruction`, `hook_asset` or `agent-config` by ID.
A skill selected by `include` shares a revision with the other matches in its
group. If moving it would also select another member, including a new one,
daem names the other skill and stops. Run `daem update --dry-run` to review
the full update before deciding whether to update all sources.

`update` requires a readable lockfile that matches the manifest. If you edited
the manifest, synchronize it first. `update` writes the lockfile without
prompting and leaves agent files alone. It resolves the selected sources
again at write time, so a branch can move after your preview.

## `outdated`

```bash
daem outdated [<kind> <id> | <kind>/<id>] [--manifest <path>] [--check] [--json|--verbose]
```

`outdated` previews the same versions as `update --dry-run`. For example,
`daem outdated skill/notes` checks the branch or tag for that skill. Use
`daem lock --dry-run` instead to check local file or manifest changes.
Both source update previews use temporary caches. Neither preview nor an
update write clears [interrupted declaration updates](troubleshooting.md#manifest-metadata-update-was-interrupted).
Resolve those first, even if the files already match the completed edit.

`--check` preserves the output and exits `1` if a selected version would
change. An operation error also exits `1`; with `--json`, check for
`cli_error` before treating the result as a comparison.

### Lock comparison JSON

`lock`, `update` and `outdated` use JSON schema version `7`. The result includes
command and mode, the manifest and lockfile paths, and `entry_counts` for
the candidate subjects and order constraints. `previous_status` tells you
whether the old lock was comparable:

| `previous_status` | Meaning |
| --- | --- |
| `comparable` | The previous lock was read and compared. |
| `missing` | There was no previous lockfile; the comparison uses an empty baseline. |
| `legacy` | `lock` can replace a schema 3–6 lock without reporting a comparison. |
| `damaged` | `lock` can rebuild a schema 7, 8 or 9 lock with damaged TOML. |

For `legacy` and `damaged`, `has_changes`, `change_counts`, `order_change_counts`,
`subject_changes`, `order_constraint_changes` and `skill_listing_changes` are
`null`. `update` and `outdated` require `comparable` and can compare a valid
schema 6 lock. A format upgrade alone does not set `has_changes`.

For comparable locks, `order_constraint_changes` includes the old and new
extension order for each changed class. Each `skill_listing_changes` entry
identifies a group by its `declaration` fingerprint and gives the `before`
and `after` revisions. A group revision can change even when no active
resource changes, so use `has_changes` rather than counting changed subjects.

For MCP entries in `subject_changes`, the `before` and `after` objects use
`realization.adapter_contract_version` to identify the file format, not an
installed package version. Both Pi scopes
use `pi-shared-mcp-stdio-v1`. The older `pi-native-mcp-stdio-v1` and
`pi-mcp-adapter-stdio-v1` describe earlier records. These are not manifest
values. A change of format can require a [relock](install.md#upgrading-pi-mcp)
even with unchanged TOML.

Carrier-derived subject names, source namespaces, relation keys, managed
instance keys, and host-load identities are emitted unchanged only when the
carrier grammar proves them public. Otherwise they use deterministic
`redacted:sha256:...` values and their adjacent `*_redacted` marker is true.
Managed-path realizations include `exact_permission_mode` when and only when
their permission policy is `exact`; the optional field representation preserves
an explicit mode `0`. For hook assets that field describes how a new file is
created. It does not require an installed asset to keep that mode. Full safe
source ids and hashes are automation evidence and remain in JSON.

## `list`

```bash
daem list resources [--manifest <path>] [--target <target> ...]
  [--json|--verbose]
daem list outputs [--manifest <path>] [--target <target> ...]
  [--json|--verbose]
daem list paths [--manifest <path>] [--target <target> ...]
  [--json|--verbose]
```

Bare `list` is navigation only. `list resources` reads and normalizes the
manifest without requiring a lockfile or resolving source files. It prints
supported resource rows with their kind, stable declaration key, install name,
target set, and scope. Host configuration declarations are not listed; find
their IDs in the manifest.
Basic rows also show known explicit group membership, such as
`group="skill_group[0]"`; ungrouped rows omit
that field. The index is a declaration-position marker, not a stable group ID
or command operand. Members remain `skill` resources and use their own remove
keys. Shared group membership can explain why a partial-target removal requires
[splitting the group first](#remove). Listing does not resolve source selectors
to discover more membership. `--verbose` adds source summaries and includes the
group field even when its value is `"-"`.

Hook assets appear once per declaration, after hooks and before MCP servers,
with `kind=hook_asset` and `install="-"`. Their `targets` is the full union of
declared targets of hooks that reference them, in the existing supported-target
order, not proof of supported execution or an installed output. Referenced
assets require overlap with a target filter, without narrowing the displayed
union. Unreferenced assets have `targets=""` and remain visible under every valid
target selection. Omitting the filter and explicitly selecting the same target
set produce the same inventory.

There is no `add hook_asset` or `remove hook_asset` command. Edit the
[asset declaration and its hook references](manifest.md#hook-assets), then
validate the change with `daem lock --dry-run` before writing the lockfile.

`list outputs` shows what this workspace manages and what it currently
requests. It does not list every setting on the host. For MCP servers, hook
handlers and individual configuration keys, read the three sections as follows:

- `managed` lists local management records, even if the live setting has
  changed or disappeared. `unmanage` excludes a setting from future requests.
  The record stays here until local management ends.
- `unmanaged` lists requested settings that daem can verify are present and
  outside management. A match requires current lock information for that
  setting. An old lock cannot bring an excluded setting back into the list.
- `blocked` gives the ownership reason and limited details about the owner
  or conflict. A conflict can affect a recorded setting, so you may see it
  in both `managed` and `blocked`.

`--target` limits the report. It does not hide a conflict with another
target. For example, if Pi manages an MCP entry in a file that OpenCode
also uses, `daem list outputs --target opencode` still reports a conflict
on a request for the same key. If the claim remains but daem cannot tell
whether the Pi record accounts for it, you may see
`ownership_observation_missing`. Check the configured directories and
symbolic links before assuming a record was lost.

`unmanaged` tells you what daem found, not whether it can adopt the setting.
For example, if `PI_CODING_AGENT_DIR` points to the project's `.pi` directory,
a matching MCP server can appear here. To adopt it, daem requires separate
project and global locations.

If you switch the same `agent_config` at the same path from `document` to
`keys` and run `daem lock`, the file stays in `managed` until you apply the
change. Its keys are already covered. After a successful switch, the listing
shows the managed keys instead. In the other direction, managing some keys
does not mean daem manages the whole file.

For example, in a project where daem manages the `context7` server from
[the Pi example](../examples/pi-project-mcp-stdio.toml), these commands
stop managing the entry but leave it in `.pi/mcp.json`. The `--yes` flag
confirms the release without prompting.

```sh
daem unmanage mcp-server context7 --target pi --scope project
daem list outputs --target pi
daem release mcp-server context7 --target pi --scope project --yes
daem list outputs --target pi
```

The first listing still shows `context7` as managed, even if you run
`daem lock` before listing. The second omits it because the project
neither manages nor requests it.

Hooks in the same file can share a name across sections. Suppose you
change a hook's command in the manifest and update the lock. If the file
contains both the recorded handler and its uniquely identifiable replacement,
the old handler can appear in `managed` and the new one in `unmanaged`
under the same name. If only the replacement remains, it could be an edit
to the managed handler. In that case daem withholds the `unmanaged` row.
It matches the event, matcher and full handler options, not the declaration
name or position in the file.

The command reads local records, ownership claims and selected files without
refreshing sources or probing delegated routes, runtime health or extension
order. Use `status` to see the plan. Rows for individual settings omit the
hash of the shared file. Target filters select rows without shortening a
shared path's `targets` list. List commands never truncate rows.

For a managed hook asset, `targets` combines four lists. A tool can appear
in several:

- `prepared_targets`: the file was installed or adopted for these tools but
  no handler has yet accepted that preparation.
- `legacy_targets`: older records name the tool but do not say why.
- `substitution_targets`: daem verified the script as a command input.
- `referencing_targets`: a recorded command refers to this installation.

A fifth list, `candidate_targets`, makes possible matches discoverable. A
target filter also searches this list, but a candidate alone does not add
a user to `targets`. Without a filter you can see a managed file even when
all five lists are empty. Adding a hook to the manifest alone changes none
of these lists. If the lock names a replacement, daem checks ownership at
the old and new paths separately.

If the current lock does not provide a matching asset path for a selected
hook, `list outputs` still shows recorded outputs and observable ownership
conflicts. It cannot verify whether the affected hook is present in the
settings file. The text output suggests running `daem lock` for the selected
manifest.

`list paths` prints a static target -> scope -> resource tree. It includes
project and global locations even before the manifest declares resources:

- instruction and skill write, discovery, and runtime directories;
- hook config files, or an unsupported row when that target has no hook route;
- daem's private hook-asset store;
- MCP config files, or an unsupported row;
- delegated extension install, refresh, and remove routes.

Human tree headings are descriptive prose, such as `MCP servers` or `hook assets`.
JSON `resource` values use the [public kind tokens](#resource-names-and-identifiers)
instead; headings are not command operands.

Resource families select their destinations differently:

| Resource | What selects the destination |
| --- | --- |
| Instructions | The target default, or a supported target-specific `render_to`. |
| Skills and skill groups | The target default, or a supported target-specific `install_to`; the skill name is appended below that root. |
| Hooks | The target and scope select a config file. For [global Claude Code hooks](manifest.md#hooks), `apply` keeps the settings file chosen at first installation. |
| Hook assets | Daem's [asset store for the selected scope](manifest.md#hook-assets). |
| MCP servers | The target and scope select one fixed supported config file. |
| Extensions | The target, scope, and source select delegated host routes rather than a daem write path. |

There is no generic destination override. A resource-specific selector changes
only the dimension that resource owns; it cannot turn a discovery path,
runtime path, config file, private store, or delegated route into another kind
of destination.

`selected` marks the write path, config file, or delegated route chosen by the
manifest. `default` marks a target profile's default write path. Alternative
discovery and runtime directories explain where a host can find resources; they
do not grant daem permission to write there. An explicit skill `install_to`
selects an admitted alternative. A requested but unrecognized root is reported
as unsupported and never becomes path authority.

The inventory comes from daem's validated target catalogs plus manifest
selection facts. It does not inspect host files, execute host commands, or
report whether a path exists. To see the actual file for global Claude Code
hooks, run `daem apply --dry-run`, or `daem list outputs` for installed hooks.
Use `list paths --verbose` for realization, catalog source,
selection source, and request details.

For skills, `doctor`, `status`, and `apply` (including dry-run) additionally
check the exact same-name child at other modeled discovery roots for the
selected target and scope. A retained-copy warning means that path exists and
the current command does not plan to migrate or remove it. The warning does not
claim which copy the host will load, does not grant ownership, and never
deletes or adopts the other copy.

The [version table](#json-schema-contract) lists the current JSON version for
each list family. In `list resources` JSON, extension source identities use
the same carrier disclosure rule as lock output and set `source_redacted` when
the value is replaced. `list outputs` JSON has separate `managed`, `unmanaged`,
and `blocked` arrays and counts. Rows retain their canonical `subject` and
complete `targets` consumer set while reporting the correlated resource identity
when one exists.
In all three arrays, an individual agent configuration key has a `key_path`
array of literal names and no `content_path`. For MCP servers and hooks, only
unmanaged and blocked rows include `content_path`. Aggregate rows have an
empty `hash` because daem does not own the whole document.
Both commands include every selected row.

`list paths` JSON uses a flat `locations` array. Every
row contains `target`, `scope`, `resource`, `kind`, `realization`, `role`,
`selected`, `requested`, `default`, `selection_source`, and `source`. A row has
exactly one applicable payload: `path`, delegated `route` plus `operation`, or
unsupported `reason` plus optional `detail`. The JSON ordering matches the
human tree.

## `status`

```bash
daem status [--manifest <path>] [--target <target> ...] [--check]
  [--diff] [--json|--verbose]
```

Status is read-only. It reports convergence across desired resources, exact
lock identity, managed-state ownership, current host observations, modeled
relation observations, and retained historical attempt diagnostics.

If `main` advances after you run `daem lock`, `daem status --check` can still
pass: it checks the installation against the locked commit. `daem apply` uses
that same commit. Neither switches to the tip of `main` if the commit is
unavailable. Use [`daem outdated`](#outdated) to see if the branch has moved.

With a [schema 9 lock](install.md#lockfile-schema-9) and `ownership = "keys"`,
`status` and ordinary `apply` check the values they need from a local file
or an S3 object without an immutable version. Suppose you lock `model` and
then add `timeout` to the source. If `model` still has the same value,
`status --check` can pass and `apply` leaves `timeout` alone. Use
`daem lock --dry-run` to see new keys, even if the last lock selected none.
Older locks still require an exact source match.

Default status rows name the resource, target and scope, then show the observed
state or pending work. For example, `instruction/project  codex (project)` may
show `output: pending (missing output)`. `apply` uses the same resource and
location notation to show what it would do or what completed. `--check` changes
the exit status, not the report. Use `--verbose` for per-subject evidence.

If you change both the [ownership mode](manifest.md#whole-files-and-ownership-changes)
and the location of a configuration, `status` reports the conflict even when
you select only one target. An empty key set can leave no action to display.
In that case, look in `diagnostics` for the selected configuration. The blocked
change still makes `check_clean` false and `status --check` exits with code 1.

If daem cannot read the source for a managed setting, `status` marks the
setting as blocked and still reports independent work, such as the project
instruction. This also applies to a setting you removed from the source and
relocked but have not yet removed from the host. Restore access to the source
and check again. If the setting has returned, use `daem lock --dry-run` to
review the change before relocking.

Use `daem status --diff` to compare the host with the current lock, even when
drift blocks apply. The installed baseline tells you whether the host changed,
the desired output changed, both changed, or no installation was recorded.
An instruction can show a text diff; a copied skill lists changed shipped
members, not the user's other files. In shared settings, only an identifiable,
owned contribution is eligible for display. A managed file replaced by a
symlink appears as a blocked row: daem does not read the link target.
If either file contains recognized credential syntax or cannot be safely
inspected, status reports the difference without showing either file's contents.
A valid report still exits zero unless `--check` finds the selection non-clean.

Read-only means no managed configuration or state mutation. For Pi MCP,
status checks the selected file and ownership without running Pi. An
[upgrade](install.md#upgrading-pi-mcp) can show pending management work even
when the file needs no edit. Until it settles, `status --check` fails. A
blocked Pi document does not hide independent results.

In `mcp_statuses`, each Pi row uses `adapter_contract_version` for the
[file format](#lock-comparison-json). In `host_dimensions`, both
`host_prerequisite` and `provider_prerequisite` are `not_applicable`.
The row omits `current_provider_version`. `effective_shadowing` is
`unobserved` with reason `EFFECTIVE_OBSERVER_UNSUPPORTED`: daem doesn't
predict which definition Pi loads. Use [`doctor`](#doctor) to investigate
a reader problem.

Default output groups each resource's selected placement or shared consumer
set with its output/configuration transition and associated MCP observations.
Ordinary plan blocks and successful output-result rows are ordered by public
`kind/name` reference, then target, then scope. Target order follows the supported
target catalog; shared outputs use their earliest consumer in that order without
changing the displayed consumer set. Equal keys retain their relative order.
Rows with only a `subject=` fallback follow named resources in their existing
order. This is display order, not execution order: JSON arrays, extension
precedence sequences, and attempt history keep their existing order.

The header counts **output entries**: one managed-path decision, including a
shared output, or one aggregate subject. Two MCP servers in one configuration
document therefore count as two entries, not two files. `current`, `pending`,
and `blocked` partition these configuration decisions; pending excludes blocked
entries. Delegated command plans are separate and may remain when every
configuration entry is current.

Every planned mutation, blocker, drift, unsupported/ambiguous class,
binding-removal result, and uncertain host-route class remains visible. Routine
no-op rows are omitted unless an associated observation, command plan, or blocked
configuration document needs their context. State/content paths, internal
reason fields, hashes, route ids, and exhaustive evidence arrays remain
verbose-only.
`--verbose` expands every ordinary row with bounded causal fields; MCP rows
retain their canonical subject alongside the public resource reference.
Routine MCP facts include adopted ownership, unshadowed configuration, a
matching successful command attempt, and no recorded matching attempt. These
are omitted from basic output, as is structurally unsupported effective
observation. Genuine unobserved effective state, conflicts, stale/failed/blocked
attempts and selected command plans remain visible. Omission does not claim
runtime readiness; `--verbose` and JSON retain the individual facts.

Extension plans keep separate relation-action, carrier-adoption, carrier-absence,
and extension-order sections. Relation and carrier rows use the declared
`resource="extension/<id>"` established by the carrier contract, not the host
package name. A private source does not hide that declaration ID; source and
structural-subject disclosure remain independent. Rows without an established
declaration identity retain a safely disclosed `subject=`;
verbose rows retain the canonical subject alongside the resource reference.
A nonempty section always reports its total;
default output adds `(N unchanged)` instead of repeating no-op relation rows,
already-current carrier claims, absence decisions that retain a claim, and exact order
rows. Admitted bounded same-subject no-ops follow the same rule as exact-source
no-ops. Other decisions, including blockers, observe-only rows, pending claims,
removal verification, and conditional or normalization order, remain visible.
`--verbose` and JSON retain every individual fact. The same presentation applies
to apply previews and preflight refusals.

Ordinary `status` returns success for a valid report, even if work is pending.
Use `status --check` when pending work should fail the check. In JSON, inspect
`check_clean` separately from `has_errors`: pending changes can make the first
false without setting the second, and an error-grade diagnostic alone does not
make the observed outputs non-clean. `apply --dry-run` has no `check_clean`
field. See the [status contract](../openspec/specs/inspection-cli/spec.md#requirement-report-status-and-check-cleanliness-independently)
for the full predicate. Neither field authorizes an apply.

Suppose Codex and Pi both request `AGENTS.md`, but you have run only
`daem apply --target codex --yes`. If the file is current and there is no
other work, `daem status --target codex --check` succeeds. The shared row
lists both requests and shows that only Codex was recorded. For Pi,
`daem status --target pi --check` exits 1: daem still needs to record Pi’s
use of the file. It need not create the file again.

If daem cannot read an installed instruction or skill, or cannot acquire
its locked source, `status` can still show independent work. The affected
path is blocked (`missing_live_observation`), not a missing output to create.
`--check` exits 1. For example, if a locked Git commit is unavailable,
daem cannot use the current branch tip in its place.

Suppose you set `PI_CODING_AGENT_DIR` to the project's `.pi` directory.
Pi's global and project MCP settings now point to the same `mcp.json`.
If you manage a server in either scope, `daem status` reports the conflict
and exits 0. It still shows independent work, such as an OpenCode server.
`daem status --target pi --check` reports the conflict and exits 1.
`daem status --target opencode` checks only OpenCode.

Use `status --verbose` or `status --json` to see why daem blocked a setting.
`destination_conflict` means the destination violates a rule, such as the
separation of Pi's two scopes. `missing_live_observation` means daem could
not verify the location or another required fact. Neither `--ignore` nor
`--manage-existing` overrides these checks. A matching Pi entry can still
appear in `list outputs` as unmanaged: reading it does not require permission
to adopt it.

If a configuration file cannot be opened for reading or a directory takes
its place, `status` reports which settings it could not check. Other targets
still get their own results. `list outputs` omits matches it cannot verify.
Both commands still report a conflicting claim on the file or key.
For example, a claim on `model`
blocks another workspace's request for `model`, even with `apply --ignore`.
A request for `timeout` in the same file can have a separate read error.
Use `status --check` in scripts to catch either problem.

If `.pi/mcp.json` is a directory, you can still inspect an
independent OpenCode setting. Applying both targets fails before writing,
even with `--ignore`. Select OpenCode alone to apply just its settings.

If the selected Codex home or plugin configuration cannot be inspected, status
can still report other targets. A retained plugin claim means daem kept its
management record; when it cannot verify the selected plugin, `--check` exits
with code 1.

### Reading permission protection

`status`, `apply --dry-run`, confirmed `apply`, `doctor` and common CLI errors
can report `permission_protection` for the owner of the selected state file,
independently of `--target`.

| Field or `observation` | How to read it |
| --- | --- |
| Field omitted | Either the inventory was checked and clear, or it was never checked. An early argument error or a `doctor` report that could not resolve paths can omit it. |
| `observed` | Pending records were found. Each `observed_records[]` entry gives the `invocation`, its `phase`, and the logical `documents[].destinations[]`. `next_step` suggests `recover --dry-run` with the same manifest; it does not authorize recovery. |
| `unavailable` | An attempted check failed. `reason` describes why; the inventory is unknown, not empty. |
| `unsupported` | The platform does not support this observation. No inventory was established. |

Use `check_clean` in a valid status result to decide whether the configuration
passes `--check`. A pending protection record makes the check non-clean, but a
no-op or an apply that affects unrelated files can still succeed. To see what
can be recovered, use [permission-only recovery](troubleshooting.md#permission-only-recovery).

## `replace agent-config`

Use this command to set selected native configuration keys to their locked
declaration values, either when first taking over a different existing value or
after a managed key has changed. Ordinary `apply` still refuses those conflicts;
`--manage-existing` remains exact-match adoption, not replacement.

With the [example agent configuration declaration](manifest.md#agent-configuration):

```bash
daem replace agent-config codex-preferences --key /tui/notifications --dry-run
daem replace agent-config codex-preferences --key /tui/notifications
```

The first command is read-only. The second requires terminal stdin/stdout/stderr,
shows the selected current and declared values, and asks once. No extension CLI
runs, and other resources and unselected keys are not applied. Without `--key`,
the command selects the declaration's current atomic key set. Repeat `--key` to
narrow it using RFC 6901 pointers. Selecting an object selects only its currently
declared atomic descendants, not future or undeclared children. Array elements
cannot be selected independently.

To restore a dedicated file already under whole-document ownership, use
`--whole-document` instead of `--key`. This restores the entire locked file,
including comments and formatting, at its recorded location. A declaration that
owns only keys cannot overwrite the file. Neither form changes ownership mode
or moves recorded ownership to another host, scope or file.
Replacement also checks the resolved file for reserved keys, scope restrictions,
and overlapping management, just as `apply` does.

For noninteractive execution, first inspect `--dry-run --json`. Copy its opaque
`fingerprint` into `--expect-plan` and execute with both `--yes` and
`--expect-plan`. Bare `--yes` is refused. With `--whole-document`, the file's
contents must still match the preview, including comments and formatting.

In key mode, the declaration, source, selected values, management claims, and
the file's owner, group, kind and special mode bits must still match the approved
plan. Changing ordinary read, write or execute permissions does not require a
fresh preview; the replacement keeps the current permissions.
Execution rereads unselected values, comments and formatting so it can preserve
edits made since the preview. Replacing the inode alone does not invalidate
consent when the path and the approved facts still match.

The key-mode JSON envelope is schema version 2 with `command = "replace agent-config"`,
`mode` (`dry-run` or `executed`), `fingerprint`, `declaration` (the literal name
accepted by the command), `action_count` and `keys`. Each key has a literal-name
`key_path` array, `file` (the selected host path, which may be a symlink), `action`
(`create`, `recreate`, `adopt`, `takeover`, `replace`, `record`, or `current`),
`current_present`, optional `current`, and `desired`. Read `current_present`
for presence. Value strings use host syntax unless masked for sensitivity or
size. Matching display strings need not mean matching values; use the preview's
`fingerprint` for approval. `action_count` counts selected state or host mutations;
already-current keys do not count. `record` refreshes stale management state when
the host value already matches the declaration without rewriting that value.
`--diff` adds a selected-value diff to human dry-run output; it cannot be
combined with `--json`.

With `--whole-document`, JSON uses schema version 1. Its `outputs` array
reports the file, its targets, its relation to the installed baseline, and the
planned action without including file contents. For a text comparison, use
`--dry-run --diff`; it follows the same disclosure rules as `status --diff`.

If replacement leaves an Apply journal, run `daem recover --dry-run` with the
same manifest selection, then [approve recovery](troubleshooting.md#approving-a-recovery-plan)
instead of rerunning `replace agent-config`. Before state commit, rollback
restores the selected value from immediately before replacement, not an older
managed baseline. After commit, recovery finalizes without replaying host writes.
Unknown third values block recovery. A successful replacement does not retain
an undo backup. See [interruption troubleshooting](troubleshooting.md#apply-was-interrupted).

## `apply`

```bash
daem apply [--manifest <path>] [--target <target> ...]
  [--ignore | --only <kind/name> ... [--key <pointer> ...] [--expect-plan <fingerprint>]]
  [--manage-existing] [--dry-run|--yes]
  [--diff] [--json|--verbose]
```

`apply --dry-run` reports every selected mutation, blocker, delegated/host
route, destructive implication, and uncertain postcondition without performing
those mutations or routes. Both the plan and the write result can include the
owner's [permission protection observation](#reading-permission-protection).
A Pi MCP entry needs no preliminary package operation. An independently
selected package still has its own checks and can block the selected plan.
Preflight does not promise rollback for a later delegated failure after
effects begin.

In a terminal, `apply` can offer to leave conflicting outputs alone and apply
the independent work. For example, if you changed the Pi theme in the host,
you can leave it alone and update project instructions. The preview lists both
the changes and the conflicts. If daem finds a new conflict while rechecking
before the first host effect, or between a completed host command and the
writes that follow it, it asks again if the remaining work can proceed
independently. Choosing to ignore later conflicts skips that question for the
rest of the invocation. Stopping at a later prompt leaves completed work in
place.

Use `daem apply --ignore --yes` to make that choice without prompts, or
`daem apply --ignore --dry-run --json` to see what would be applied and
deferred. Deferred values and their management records stay in place.
If a host command fails a settings check, apply reports the failure and
keeps the attempt in the result. `--ignore` only defers conflicts in work
daem has not started.
`--yes` on its own keeps strict apply behavior. A successful run can have
zero changes and deferred outputs; use `status --check` to check whether
everything is current.

Daem can no longer defer a switch between an atomic key such as `/tree`
and a nested key such as `/tree/child`. In either direction, `apply`
refuses the entire request before making changes, even with `--ignore`.
To apply an independent instruction first, select it separately with
`daem apply --only instruction/project` if its name is `project`.

To switch keys by deleting the old value, omit both keys from the source,
run `daem lock`, then review and apply the removal without `--key`.
Check the file before adding the new key: removing the last child can
leave an empty table that still occupies the parent. Once the destination
is free, add the new key, lock again and apply. Use the same two steps
to move a managed key to another file. `status --diff` shows both files
if you request the move in one step.

For Pi MCP, deferring a removal also defers any insertion that needs it to
[avoid a name collision](host-integrations.md#what-changes-in-the-file).
When upgrading older records, a deferred conflict on one upgrade or old
retirement holds all those changes in the same file, even retirement of an
already absent entry. This also applies to conflicts found during rechecks.
An invalid declaration or [unsupported combination](install.md#upgrading-pi-mcp)
cannot be deferred.

Use `--only` to apply a declared `instruction`, `skill`, or `agent-config`
output. Repeat it to select more than one resource. Use `--target` to resolve a
resource with multiple placements. When selecting one key-owned `agent-config`,
repeat `--key` to name exact atomic keys as RFC 6901 pointers. For example:

```bash
daem apply --target pi --only instruction/project --dry-run
daem apply --only agent-config/preferences --key /tui/notifications --yes
```

For a declared instruction or skill, `--only` counts both requested paths
and paths where daem still records a selected target. Suppose you switch
from Codex at `AGENTS.md` to Claude Code at `CLAUDE.md` and run `daem lock`.
While both paths need work, `--only instruction/project` is ambiguous.
Add `--target codex` to preview the departure alone, or omit `--only` to
preview the whole transition. If a move requires both ends, selecting just
one cannot authorize it.

An explicit selection leaves other outputs and their management records in
place, even for independently editable keys in the same settings file. If you
select an entire key-owned configuration, the preview also lists removals
for keys you took out of its source at that target and scope. To move a
configuration to a different target or scope, or to change its ownership mode,
preview a full apply. Named selection does not select carrier or delegate work
or release management while keeping a key. Use
`status --check` to check convergence for the workspace or requested targets;
success for named apply work leaves any unselected drift visible there.

If your Codex settings and project instructions use separate sources,
`daem apply --only instruction/project` can still update `AGENTS.md` while
the settings source is unavailable. If you select both, daem needs both
sources before it writes either output. And if the settings use `AGENTS.md`
itself as their source, daem refuses to overwrite it even when you select
only the instruction.

To bind unattended execution to a specific reviewed selection, preview it with
`--only ... --dry-run --json`, then pass the returned `fingerprint` with the same
selection, `--yes`, and `--expect-plan`. A change to the selected effects or
their authority requires a fresh preview. Editing an independent, unselected
key does not by itself invalidate approval. A preview that is blocked or needs
recovery cleanup does not issue a fingerprint. A blocked preview reports why
the selected work cannot proceed. Named previews and write results identify the
subset with `selection: "named"`; use `status` for diagnostics about other work.

Approval also covers who shares a selected file or directory. If you preview
`--only instruction/project --target codex` and then add Pi at the same
`AGENTS.md` and relock, preview again. Adding a separate `GEMINI.md` alone
does not invalidate that approval. Repeating or reordering the same target
filters does not change the selection.

In the default preview, rows name what daem will do and where. An extension
install names the host that will run it. An ownership-record update explicitly
leaves the managed files alone. A conditional extension-order check is a
separate row because it concerns the sequence as a whole, not one extension.
Review the warnings and any blockers before confirming.

If you delete a managed file or an entry in a shared configuration and then
remove its declaration, apply can clear its management record without
recreating or deleting host content. It checks that the output is still
absent at its recorded location. The last managed consumer or contribution
releases the corresponding claim; other consumers keep theirs. Status shows
the outstanding retirement until apply settles it. This does not uninstall
host packages or prove that a host process has stopped using a configuration.

If only cleanup remains for an already-retired apply journal or a completed
update of the selected manifest and default lockfile, `apply --dry-run` reports
that cleanup before the planned actions. Confirmed apply clears the verified
records in journal-first order, then checks the plan again before making normal
apply changes. It asks for confirmation even if cleanup is the only work. If
the plan changes or cleanup fails, apply stops; any record already cleared
stays cleared. Preview again before retrying. An active journal, an unfinished
declaration update, or recovery evidence that cannot be verified still requires
the [owning recovery command](troubleshooting.md#manifest-metadata-update-was-interrupted).

For a managed extension source handoff, the preview discloses removal followed
by a fresh replan and conditional acquisition. It does not promise an atomic
replacement, cache retention or rollback of completed removal. Admitted Pi Git
pin changes retain their in-place route. See
[managed source handoffs](host-integrations.md#managed-source-handoffs) for
supported boundaries, source swaps, retry and ownership-preserving alternatives.

New script records and verified hook inputs require State v22 (v23 with a
recorded statefile location). Older target lists remain readable without a
rewrite. They do not prove which handler requested the file. Use a version
that understands these records for recovery too: new script journal entries
record the affected tools separately from verified command inputs.

Before a non-no-op apply, daem may upgrade management metadata without changing
managed content. This maintenance has its own transaction and may finish even
if the requested apply is later refused. If conversion cannot be qualified,
apply continues in the existing format under its usual ownership and recovery
checks; an unfinished metadata transaction still requires recovery. Read-only
planning and no-op apply do not start conversion. Older daem versions may refuse
the new formats; see [metadata migration](#migrate-metadata). An apply invocation
that first clears recovery records skips this separate conversion and can use
existing readable metadata formats for its normal work.

When a plan replaces or removes a [copied skill](manifest.md#skills), it warns
that files added to the installation directory will also be removed. An
unchanged skill directory is left alone.

Human plans keep a resource's own configuration transition separate from a
blocked shared document. An unchanged server can therefore have a blocked
command prerequisite because another entry conflicts in the same document.
Command plans show their planner disposition: in a dry-run they are skipped,
even when a prerequisite is also blocked. Their command, arguments, and
environment-reference bindings remain disclosed. Passive observations and
previous-attempt evidence do not become current execution outcomes or authority.

Writing MCP config does not require the values named by `from_env`. If an
admitted Claude Code project MCP command is scheduled, apply checks its
sources at launch. A missing source yields a `missing_env_ref` delegate
attempt without starting the server or undoing already committed configuration.

For locked Pi and OpenCode extension order, apply settles required carrier
changes first, re-reads the selected host files, and plans from that fresh
state. Pi package order is treated as runtime precedence. OpenCode plugin-array
order is configuration order only. If the fresh plan introduces managed versus
foreign precedence changes that were absent from the disclosed plan,
interactive apply discloses those new risks and asks again. Non-interactive
`--yes` stops instead of expanding consent. A declined or failed second
confirmation leaves completed carrier work intact, performs no order write,
and does not start later delegates.

Before either the initial or renewed prompt, each precedence-risk row identifies
the managed relation subject, the foreign host-load identity, and whether the
managed row moves from before to after that foreign row or from after to before
it. Confirmation authorizes exactly those bounded relations; a count alone is
never treated as informed consent. Credential-free package identities are shown
verbatim. An identity containing URL credentials, query or secret-assignment
material, a local path, or more than 256 bytes is replaced by a deterministic
`redacted:sha256:<digest>` label. JSON reports the same label and sets
`foreign_identity_redacted` without changing the exact identity used for
planning, comparison, or authorization.

`--manage-existing` registers eligible exact-match unmanaged outputs as managed.
Whole-file matches must satisfy their required metadata before registration.
For shared config, a matching contribution can still require replacing the
document to correct its file mode; review the disclosed actions before applying.
This changes future deletion authority, so it is never implicit and never
imports source material. It cannot transfer a path already owned by a different
managed subject, even when the current bytes match exactly.

The same flag can acquire one state-only claim for an already declared, locked,
source-exact external carrier relation. Current support covers Claude Code
project/global, Codex global, OpenCode project/global, and exact stored-source
Pi project/global rows. Dry-run discloses the selected owner and claim store,
`explicitly_adopted_observed` provenance, later omission/removal meaning,
route-coupled removed and retained effects, non-claims, and the fact that
ambient consumers are not proven. Adoption itself invokes no host command.

Plain status/apply suggests the manage-existing dry-run only for
`present_unclaimed`. `present_unclaimed_ineligible` reports the first lifecycle
blocker without a success hint. Name-only, normalized-only, source-inexact,
shadowed, stale, unavailable, ambiguous, or conflicting rows cannot acquire a
claim. Antigravity CLI external rows remain source-inexact because current host
state does not retain their declared marketplace source.

`apply --dry-run --diff` groups file previews by physical file: singular `target`
for one consumer or the complete canonical `targets` for a shared file. Pi MCP
entry changes appear in the action list, outside the file diff count. Collection
allows up to 4 MiB of combined current and desired content per file, 16 MiB per
operation, and 4,096 managed-path decisions. It marks omitted content and reports
the count of uninspected decisions if the decision limit is reached.
Collection and rendering honor cancellation. Managed file previews use the
[same disclosure rule as `status --diff`](#status). Structured settings
comparisons mask sensitive fields and credential option/value pairs. Review
local output before sharing it; a fingerprint is an approval token, not a way
to conceal a guessable value.

The [current rendering budget](../openspec/specs/effect-commands/spec.md#requirement-preview-the-complete-selected-apply-work)
limits text comparison separately from the content limits. When rendering
exceeds its budget, the report marks affected files and counts textual diffs
omitted after the report-wide budget runs out.

Apply also rejects any host mutation path that equals, contains, or is contained
by a local source consumed by the same manifest. Such an operation would mutate
its own locked input and could not remain reproducible on the next run.

Default previews, refusals and results use the same resource, target and scope
notation as `status`. Results distinguish completed file or configuration
changes, updates to daem's records, and observations after host commands. If
an extension is already absent, apply reports retiring its management record
separately from removing it on the host. It shows confirmed record retirements
even if a later removal or replacement fails. An extension found after an install command is an
observation of presence, not a check of runtime readiness. Identical managed
changes for different targets can share one row. Distinct placements for the
same target and individual configuration keys retain their own rows. Blocked work,
uncertainty, and partial results remain visible.

`--verbose` includes the `output results: N output entries` count, evidence,
and bounded paths. A shared managed path counts once; individual contributions
in one configuration document count separately. Use `--json` to consume typed
actions, order outcomes, and host attempts. Raw subprocess output and secret
values are never printed. Redaction checks both captured and display-normalized
spellings.

Status and apply-dry-run JSON use the
[reconciliation-plan family](#json-schema-contract). The document contains
the derived lockfile status, lock-only resources, typed actions, delegated
actions, relation actions, physical extension-order actions, carrier-adoption
actions, carrier-absence actions, `host_route_attempts` history, diagnostics, MCP
status dimensions, and `has_errors`. Each `relation_order_actions` row names
one independently mutable physical sequence, its logical class, desired and
observed managed members, foreign-row count, current revision, runtime meaning,
and any typed `foreign_precedence_change` risks. OpenCode rows describe config
order only; Pi rows describe runtime precedence. A carrier install or removal
that must settle first is reported as `conditional_after_carrier_change`
instead of an executable order mutation.

In plan v25 and apply result v31, an instruction or skill action lists
`uses` by target. Read the flags independently: `selected` matches the
target filter, `requested` means the target currently asks daem to manage
this path, and `recorded` describes local management before the operation.
A move can include `previous_uses` for its old path or `move_sources`
linking a new path to separate departure actions.

For [management exclusions](manifest.md#management-exclusions), `status`
reports `path_exclusions`. It lists
selected declarations, even when no work remains. On a path, `exclusion`
can identify a matching recipe (`here`), a recorded use (`recorded`), or
a target whose destination is unknown (`possible`). If an existing match
has `requires_explicit_adoption: true`, `--manage-existing` cannot take
it over. A `release` action with reason `excluded` ends management without
removing the file or directory.

In `actions`, retiring an already absent managed path, Hook contribution or
MCP entry uses `kind: "record"` and `reason: "removed_from_manifest"`. Managed
agent configuration keys retain their `kind: "delete"` classification for
removal from management even if the key is already absent. Moving an
absent dedicated file within one agent uses `kind: "update"` with the old
placement in `previous_state`. Moving across agents reports the old record
separately with `kind: "record"` and `reason: "state_stale"`. Human output
distinguishes retiring management from deleting a file.

For `effective_shadowing`, `state: "unobserved"` with reason
`EFFECTIVE_OBSERVER_UNSUPPORTED` means the catalog does not provide an
effective-config observer for that placement. Pi reports this pair for both
scopes. `EFFECTIVE_STATE_UNOBSERVED` instead means a supported observer could
not obtain current evidence. Neither reason means the binding is unshadowed.

Relation-order `detail` is path-neutral prose derived from typed reasons or
outcomes; raw evidence is verbose-only. Local or opaque source namespaces,
references, subject keys, order identities, and carrier keys use deterministic
`redacted:sha256:<digest>` labels with corresponding `*_redacted=true` JSON
fields. Credential-free non-local identities remain exact only when the carrier
grammar proves their identity. Source-derived `carrier_subject.name` follows the
same projection and sets `name_redacted=true`; removing `./` does not make a
project-relative source public.

Each delegated action exposes `packages` as the canonical package inputs daem
can derive from the preserved runner argv. The set can be partial when argv
uses opaque or unknown runner syntax. `pin_policy = "pinned"` applies only when
every execution-relevant package input is explicitly represented and exact;
one floating or opaque input makes the action-level policy `floating`. The
command and `args` remain the exact execution identity and are never
reconstructed from this diagnostic package projection.

Extension-order planning rejects, rather than truncates, any physical sequence
over 4,096 rows, desired or observed managed membership over 1,024 rows, or
projection with more than 16,384 possible managed/foreign precedence pairs.
These checks run before pair enumeration and never grant mutation authority
after a limit failure.

Carrier-adoption rows expose the exact relation evidence, lifecycle blocker or
eligibility, selected claim store, install/removal route identities, bounded
effects and non-claims, and `claim_transition`. An eligible dry-run uses
`would_record`. A successful explicit adoption uses `recorded`. When an exact
pending install already owns the same transition, success instead uses
`completed_by_install_recovery`; `final_claim_provenance` then reports
`installed_observed_transition` rather than implying explicit adoption. A
failure before any durable commit or delegated host-command boundary uses
`not_recorded`. Once one of those effects was attempted, a later error preserves
`recorded` or `completed_by_install_recovery` for each confirmed durable result
returned by the commit boundary. A possible successor after an indeterminate
registry commit is not a confirmed receipt; actions without a confirmed result use
`unknown_after_error`. Run `daem status` to resolve any remaining unknown action
instead of inferring it from the error alone.

Carrier-absence rows expose `execution = "host_route"` for delegated removal,
`execution = "direct_config"` for an exact host-config edit,
`execution = "observation_only"` for pending settlement, and
`execution = "state_only"` for already-absent claim retirement.

`apply --yes --json` uses the [apply-result family](#json-schema-contract):
executed action count, statefile path, bounded delegated attempts and
`host_route_attempts`, typed errors,
carrier-adoption transitions and final claim provenance, carrier-absence
outcomes, physical `relation_order_results`, and `has_errors`. Each order result
gives target, scope, class, physical sequence, `exact` / `converged` / `failed`
/ `not_attempted`, whether changed, and failure detail when present. Earlier
document success may survive later failure: no cross-document rollback is
promised. Retry reobserves every selected sequence and continues idempotently.
For errors while preparing JSON, see [Common CLI Failures](#common-cli-failures).

For a planned release, read `path_release` in the write result before
inferring what ran from `actions`. Its `outcome` is `not_attempted`,
`unconfirmed`, or `settled`. `journal_retired` reports whether daem
retired the recovery journal. `remainder_attempted` tells you whether
execution of the remaining work began. A release can settle even if
a later check prevents that work from starting.

When apply leaves conflicts unresolved, plan and result JSON use
`selection: "ready"` and report them in `deferred_outputs`, separate from
`actions` and execution errors. Each row identifies the output and reason.
A deferred instruction or skill keeps the same usage and move details as
an action, including any requirement for explicit adoption.
`late: true` marks a conflict deferred after the initial plan.

Apply no longer returns the `mcp_environment_unavailable` preflight error used
in v0.7.2. Config-only work can proceed without the source. If a source is
missing at delegate launch, the result reports `delegate_attempt_failed` with a
`missing_env_ref` attempt; earlier configuration writes may already be committed.

Reconciliation-ready planning failures and execution failures may also include
`mcp_statuses`. These are passive facts collected during planning, not a fresh
observation of the post-failure host state or proof of runtime readiness.
Successful apply results omit this field; run `status` for current observations.

In plan and confirmed-apply JSON, `host_route_attempts` is omitted when empty.
Its bounded records are history-only diagnostics, not proof of current
convergence or permission to skip a future apply.

Known mutation codes include `stale_snapshot`, `stale_plan`, `mutation_contended`,
`mutation_cancelled`, `interrupted_apply`, `interrupted_apply_file_set_fence`,
`journal_cleanup_incomplete`, `journal_cleanup_file_set_fence`,
`interrupted_file_set_transaction`, `file_set_evidence_invalid`,
`abandoned_file_set_residue`, `file_set_fence_census_limit`, and
`file_set_access_unprovable`. `recovery_cleanup_failed` reports a failed cleanup
without a more specific cause such as cancellation or a changed plan. Typed
`recovery_barrier` preserves journal and file-set axes independently, with
`unknown` for an unclassified peer. Active
recovery differs from cleanup-only authority. Published markers, markerless
residue and census overflow are continuing fences; invalid evidence or
unprovable StateDir access needs repair/restored access before apply or recover.
These are not `apply_refused`; never delete reserved names to bypass them.

For normal apply, `phase` and `outcome` distinguish pre-effect refusal,
incomplete effects and complete compensation. Messages come only from typed
facts, not internal error strings. `rolled_back` requires compensation for
every attempted effect; an effect outside the journal keeps the result
`incomplete`. Ordinary JSON retains its closed detail; common CLI errors
separate the primary cause from repair guidance over the same classified facts.
Verbose evidence is bounded and sanitized. Projection, diff,
confirmation, diagnostic and output failures retain this boundary.

Before planning completes, human diagnostics for the selected manifest and
lockfile can include their escaped input errors, syntax locations and shared
repair guidance. Before an ordinary JSON result is selected, these appear in
the [common CLI failure](#common-cli-failures). Cancellation and recovery
barriers still take precedence. Unknown internal errors retain the closed
detail, and no reconciliation summary is shown before a plan exists.

Input-remediation commands use the selected manifest path, including without
`--verbose`. A missing lockfile may direct lock creation. For damage to an
existing lockfile, see [Lockfile Is Damaged](troubleshooting.md#lockfile-is-damaged)
for when `lock --dry-run` can preview a rebuild. Repair guidance does not
perform the operation or bypass its admission.

Host-route attempt rows include the exact operation and bounded
`effect_postconditions` requirement/state summaries when the route couples
additional removal effects. They contain no raw host output, secret,
machine-local path, or current authority.

Attempts are historical diagnostics, not proof of artifact identity,
package/cache convergence, readiness, trust, contribution ownership, cleanup
authority or future skip authority. `workdir_authority` means the selected
project path no longer names the retained root around an attempt. The route
never redirects to a replacement cwd, but may already have started from the
captured root; apply fails without convergence or a final attempt write through
the replacement. This is not a sandbox for other host effects.

Process facts remain independent: timeout followed by authority loss retains
`timed_out = true` and `attempt_reason = "timeout"` with overall reason
`workdir_authority`. Delegate rows use `process_reason` and
`workdir_authority_failed`; later authority failure never overwrites timeout,
cancellation, signal or exit facts.

## `recover`

```bash
daem recover [--manifest <path>] [[--legacy-user-state] [--baseline-tree <dir>]|--declarations|--release-output-ownership] [--dry-run|--yes] [--json|--verbose]
```

The default mode recovers an interrupted journal, finishes retained journal
cleanup, or handles pending permission recovery. The manifest selects
the state and recovery paths; journal recovery does not load desired resources
from the manifest or lockfile. Without `--dry-run` or `--yes`, `recover` shows
the current plan for [terminal confirmation](#execution-modes). `--yes`
selects and executes currently eligible work under the supplied options. It
has no `--expect-plan`: the work may differ from an earlier preview even if
the kind is unchanged. See
[Approving a recovery plan](troubleshooting.md#approving-a-recovery-plan).

For a journal from a nondefault Codex home, supply that original directory to
recovery, for example `CODEX_HOME=/path/to/original-codex-home daem recover --dry-run`.
Use the same location when you authorize recovery. The current manifest's
`codex_home` does not redirect the journal.

Apply-journal recovery leaves independent metadata transactions alone. See
[interrupted manifest updates](troubleshooting.md#manifest-metadata-update-was-interrupted)
to choose the command. Preserve private residue that has no recovery record;
retrying does not clear it.

### Recovering an interrupted declaration edit

Run `daem recover --declarations --dry-run` from the same workspace. If the
write used `--manifest`, pass the same option and path. The preview checks
the selected manifest and its default `daem.lock.toml`, including their
symlink targets. It shows whether recovery would restore a partial write
or just clear the record of a completed write. If the interrupted write
created a lockfile where there was none, rollback removes it.

Keep `--declarations` and the same manifest selection when you confirm
recovery. It stops after settling the record without rerunning `add` or
`remove`, resolving sources, or regenerating the lock. Run the edit again only
if you still want it. A new `add` or `remove` can also settle a pending
transaction within its write scope before preparing the newly requested edit.

If no qualifying declaration record exists, the command exits unsuccessfully
without selecting another recovery. `--declarations` cannot be combined with `--legacy-user-state`,
`--baseline-tree`, or `--release-output-ownership`.

### Other recovery modes

If recovery cannot verify a skill against an older journal after its executable
bits changed, run `daem recover --baseline-tree <dir> --dry-run` with a copy
of the original tree. Daem checks its digest against the journal and reads the
files to restore from the journal's backups. Keep `--baseline-tree` when you
confirm recovery.

`--legacy-user-state` selects only the default user manifest's former local
apply-journal root, before state migration. It is not an arbitrary state-path
selector and cannot bypass a canonical migration fence or a retired source.
See [legacy recovery selection](../openspec/specs/metadata-migration/spec.md#requirement-settle-only-the-recorded-user-state-transfer-or-selected-legacy-apply)
for the separate route for an interrupted legacy authoring transaction.

If the state file is missing and no matching backup is available, preview
`daem recover --release-output-ownership --dry-run`. The option is separate
from journal and permission recovery and cannot be combined with
`--legacy-user-state`. The preview covers all settled output ownership for
the selected state file, including records from other manifests that share it.
Once confirmed, release removes only those records, leaving installed files
and host settings in place. The command refuses if the state file is present,
ownership cannot be matched, or recovery is pending. See
[State File Is Missing](troubleshooting.md#state-file-is-missing) before
releasing ownership.

| Classification | Meaning |
| --- | --- |
| `clean_before` | Host paths, state, and ownership are all at the pre-operation state; only journal cleanup remains. |
| `clean_after` | Host paths, state, and ownership all match the committed post-operation state; only journal cleanup remains. |
| `needs_rollback` | The interrupted operation can be restored to its pre-operation state from verified journal evidence. |
| `needs_finalize` | Host paths and state are committed, but prepared ownership claims still need finalization. |
| `release_only` | Settle an interrupted management release from its own journal. Installed data stays in place. |
| `retained_cleanup_residue` | The active journal is already retired; only its exact correlated retirement residue and control remain to be finalized. |
| `blocked` | Current evidence cannot be safely reconciled with either legal operation state. |

For a common management release, `settle_management_release` tells you whether
daem will keep managing the selected outputs or finish releasing them. Neither
outcome changes installed files. In `recover` JSON v14, `actions[].controls`
identifies each file by `role` and `path`. A different resolved path appears as
`referent`. Recovery withholds both paths if either cannot be displayed safely.

With a v29 journal, the `state` control shows one of three actions:

- `confirm`: verify the expected file or its recorded absence without writing.
- `recreate`: create a missing `state.json` at mode `0600` from the journal.
  Before the release commits, daem restores the original bytes. After commit,
  it restores the released state. If the file was retained, both use the same bytes.
- `undo`: replace the exact uncommitted change with the original bytes, keeping
  the existing file permissions.

Recovery stops if another file appears before recreation. Preview again with
`daem recover --dry-run`. Once the journal moves out of active recovery, only
cleanup remains. You can no longer use it to restore `state.json`.

With a v28 journal, pending rollback or finalization can list `manifest`,
`default-lock` and `state`. The action is `restore` if rollback may need to
restore the file, or `confirm` if recovery only checks it. Once that transaction
settles, `controls` is omitted. Recovery leaves later manifest and lockfile
edits alone.

Active-journal recovery revalidates guarded observations, backup identity,
candidate fingerprint, and the complete lease set before writing. Cleanup-only
recovery acquires and revalidates only its recovery root, retirement control,
residue, and final GC name; it does not inspect or mutate host destinations,
statefile, ownership registry, manifest, or lockfile. Both forms recheck the
plan under their leases. Blocked or stale recovery retains evidence and writes
nothing.

Retired-journal cleanup and eligible active-journal recovery take precedence over
permission recovery. When journal recovery leaves protection pending, preview
again to see the next eligible action. After execution, read the actual recovery
kind and phase before another write; stop if the work differs from what you
expected or the result is unclear.

Before an active journal is retired, recovery reconciles every persisted removal
intent, including entries outside a selected subset. If blocked, it reports the
logical destination and typed namespace, residue, cleanup-stage, or durability
reason without private sibling paths. Incomplete promotion, cleanup, or absence
confirmation is `cleanup_action_failed` with the selected action; raw filesystem
errors remain internal.

Active recovery output shows classification, operation identity, every action,
destination/content subject, blocker and limitation. Default output omits backup
paths/hashes and journal layout; `--verbose` adds operation directory, backup
facts, reasons and action detail. Cleanup-only output shows
`retained_cleanup_residue`, `finalize_journal_cleanup`, operation identity and
the no-host/state/ownership limitation, never private control/residue/GC paths
even in verbose mode. Pre-1.0 `.daem-tombstone-<32 lowercase hex>` evidence is
blocked before plan disclosure, neither inspected nor migrated; other
reserved-namespace names are blocked as malformed.

Permission-only recovery uses `authority_kind = "permission_safety"` instead of
a journal classification. Its JSON contains `protections`, each with an invocation,
armed/bound `phase`, `settlement` (`pending`, `cleared` or `unknown`) and per-document
`targets`. Targets report the logical `destination`, `state`, safe typed `reason`
when blocked, and `observed_access_expansion` for this recovery only. That flag
does not describe earlier exposure. Dry-run has `phase = "planned"`; execution
uses `completed`, `pending` or `unknown`. Even if all records were cleared and
`phase` is `completed`, a final validation or lease-release error can set
`has_errors: true`. Check that flag and the exit status for the whole command;
`protections[].settlement` describes each record. Partial containment and failed
publication return nonzero.
See [Permission-Only Recovery](troubleshooting.md#permission-only-recovery)
for selection and confirmation steps.

Output ownership release uses `authority_kind = "output_ownership_release"`.
Its `output_ownership_release` object reports `claim_count`, `binding_count`,
`recorded_manifests` and `locations`. `manifest` identifies the selected
manifest when displayable; `withheld_manifest_count` and
`withheld_location_count` account for references that cannot be shown. The
counts describe recorded ownership, not files changed. `phase` is `planned`,
`nothing_to_release`, `released`, `refused`, or `unconfirmed`. An `unconfirmed`
write exits unsuccessfully but may already have changed the ownership registry.
Preserve the files and records and inspect a new preview before trying again.
If `phase` is `released` and `has_errors` is true, the release took effect but
follow-up work failed. Do not replay the release. Planning failures before a
release is disclosed use `cli_error`.

Declaration recovery uses `authority_kind = "declaration_transaction"`.
The `action` is `rollback` (restore the before-state) or `finalize` (clear
the record without rewriting the files). It is included for `planned` and
`completed` results. `removes_lockfile: true` is present only when that
rollback removes a lockfile created by the interrupted write. A selected
write can be `refused` before settlement, or
`unconfirmed` if recovery may already have changed the files or record.
After `unconfirmed`, preserve the files and inspect a fresh preview. If
`completed` has `has_errors: true`, settlement finished but lease release
failed. Planning refusals use `cli_error`.

Both `--dry-run --json` and `--yes --json` use the
[recovery family](#json-schema-contract). Read `authority_kind`, `phase` and
`has_errors` together. `errors[]` is not a common list of reason codes:
permission recovery can return codes, while ownership release can return a
message for the operator. Stop on an unknown kind or phase rather than guessing
whether it is safe to retry. The phases below belong to `recover`, not to
[`import agent-config`](#retrying-import-agent-config) or [`migrate metadata --recover`](#migrate-metadata).

Journal dry-run results and write attempts rejected before execution use `planned`.
After execution begins, a
freshly reclassified active journal uses `active_authority_retained`; a
freshly reclassified cleanup-only continuation uses
`cleanup_authority_retained`. These retained phases declare `authority_kind`
as `active_journal` or `journal_cleanup` and preserve only that fresh current
classification and retry authority. Active-journal output in these phases
includes its operation directory and typed action facts: resource-owned actions report
`resource` and singular `target`, while subject-owned managed paths report
`subject`, the complete `targets` consumer set, and `content_kind` without
inventing a primary target. Entity-backed projection subjects also report the
correlated resource identity for user-facing attribution.

For journal recovery, successful write results use `completed`. A failure after
durable authority retirement uses `authority_retired`. If post-execution
inventory cannot classify whether active, cleanup-only, or no authority remains,
the result uses `authority_unknown`, exposes no retry plan, and instructs the
operator to preserve recovery evidence. Terminal and unknown results retain
only the path-neutral operation id, phase, error status, empty action and
cleanup-obligation arrays, and a continuing file-set fence when one remains.
Only these three journal write phases (`mode: "write"`) omit `authority_kind`.
They also omit `operation_dir`, `classification` and the pre-execution plan
because none describes work you can retry. If the kind is absent in another
phase, do not infer a recovery action.

Recovery reports `continuing_file_set_fence` for a separate published marker,
markerless residue, census limit, invalid evidence, or unprovable StateDir
access. `unknown` means the boundary was observed but could not be classified.
A marker or cleanup seal matched to the selected management-release journal
belongs to that recovery action. If a separate fence is reported, journal
completion does not clear it.

A cleanup action error is projected only when fresh cleanup-only authority
remains. `authority_unknown` and `authority_retired` take precedence over the
action from the pre-execution plan. A post-retirement validation error remains
an error with `phase = "authority_retired"` and no retry action.

Active-journal output separately reports `cleanup_obligation_count` and
`cleanup_obligations`. Each obligation contains only its logical scope and
destination, readiness, selected action, typed reason, and path-neutral detail.
This discloses residue promotion, partial cleanup continuation, durable absence
confirmation, and namespace or slot blockers without exposing the private
residue and cleanup-stage names. Execution re-observes the same facts before
performing any cleanup effect.

Planned or retained cleanup-only output contains the operation id, its cleanup
classification, and exactly one action whose only field is
`kind = "finalize_journal_cleanup"`. It reports zero cleanup obligations and
omits `operation_dir` and all resource, subject, target, scope, destination,
content, backup, and detail fields instead of emitting synthetic empty
active-plan placeholders. Terminal cleanup output follows the common terminal
shape described above.

Cleanup failures use the same path-neutral semantic error in human/JSON output.
While fresh authority remains, the error names the action and `phase=execution`,
not retirement paths or wrapped filesystem errors. After semantic retirement, GC
failure reports hidden residue and `phase = "authority_retired"` without the
former action name. It remains a command failure, but no recovery action remains
and later commands are not blocked.

## `migrate state`

```bash
daem migrate state [--manifest <path>] [--recover] [--dry-run|--yes] [--json]
```

Transfer the default user manifest's former local state authority to its XDG
state location without changing installed outputs or invoking host packages.
This is not arbitrary workspace relocation or migration between changed
HOME/XDG settings. Use `--manifest` when cwd would select another manifest.

```bash
daem migrate state --dry-run
daem migrate state --yes
```

The preview lists the source and destination statefiles and both shared
registries. Execution requires the normal three-stream confirmation or `--yes`;
`--dry-run` neither writes nor acquires mutation leases. `--dry-run` and `--yes`
are mutually exclusive; JSON requires one of them. A completed migration can be
repeated as `already_migrated` without another transfer.

An interrupted migration must be inspected with `migrate state --recover
--dry-run` and executed with `migrate state --recover --yes`. Its disclosed
`rollback` or `finalize` action applies only to that migration's exact metadata
set. It does not recover unrelated authoring transactions or apply journals.
See the [migration spec](../openspec/specs/metadata-migration/spec.md) for
retained evidence, cache behavior, refusals and legacy recovery.

JSON uses `schema_version = 1`, `mode` (`dry-run` or `write`), `action`,
`manifest_path`, `source_statefile`, `destination_statefile`,
`output_registry_path` and `carrier_registry_path`. Transfer and repeat results
also report `output_claims`, `carrier_claims`, `managed_paths` and
`managed_aggregates`; recovery omits these counts rather than inventing zeros.
Transfer actions are `migrate`, `migrated` and `already_migrated`; recovery actions
are `rollback` and `finalize`. An execution error retains the disclosed action
and adds `error`; that action is not evidence of completion or a fresh recovery
plan. Re-preview current evidence before retrying.

Exit status is `0` for a successful preview, migration, recovery or completed
repeat, `1` for refusal/execution failure, and `2` for invalid arguments or
missing non-interactive authorization. With JSON selected, planning errors use
the common CLI failure family rather than a migration result. No legacy
management to transfer is a refusal, not a new empty state.

## `migrate metadata`

```bash
daem migrate metadata [--manifest <path>] [--reference <path> ...|--recover|--baseline-tree <dir>]
  [--dry-run|--yes] [--json]
```

Preview or convert the selected State and the shared registries' reachable
management metadata together. This records filesystem access locations alongside
comparison identities. It does not change the manifest, lockfile, installed
outputs or host packages, and does not relocate user State or repair ownership
conflicts. A converted format requires a daem version that understands it.

```bash
daem migrate metadata --dry-run
daem migrate metadata --yes
```

Preview is read-only. Execution uses terminal confirmation or `--yes` and checks
the plan again before publication. The disclosed State and target lists describe
the whole checked transaction scope, not just files to rewrite. Already-converted
files can be unchanged, and absent files remain absent.

Use `--baseline-tree <dir>` if daem cannot verify an older copied skill whose
statefile records a digest but no file list. Supply a copy of the previously
installed release. Daem checks its digest, then records the shipped paths for
matching skills, even if their declarations have been removed. Neither the
supplied copy nor the installed files change. For an interrupted apply, supply
the directory to `recover` instead.

Some legacy identities lack a provable access location. `--reference` supplies a
lookup path that you assert belonged to a recorded identity; repeat the option
for multiple paths. The preview shows both your input and its observed spelling.
Daem checks the current identity match, but this does not prove that the path was
the historical location. This input cannot replace a recorded locator or change
an owner's identity. An unresolved participating record can prevent this explicit
conversion; the refusal is not permission to delete management metadata.

An interrupted conversion can affect other workspaces using the same data
directory. Inspect it with `daem migrate metadata --recover --dry-run`, then
authorize the disclosed recovery with `daem migrate metadata --recover --yes`.
Recovery uses the recorded original selection, even when `--manifest` selects a
different workspace sharing that data directory. Keep the original HOME/XDG
environment. `--recover` cannot be combined with new `--reference` inputs.
Unpublished preparation and already-retired transaction directories do not
block normal commands. A published active transaction still requires recovery.
Recovery confirms the terminal files, retires the whole evidence
directory, then attempts cleanup; an interrupted cleanup does not reactivate the
transaction.

Successful conversion or recovery confirms terminal metadata and retirement, not
removal of every inactive artifact. Automatic collection is best-effort; use
`--recover --dry-run` to inspect any remaining cleanup work.

When no active transaction exists, `--recover` can instead disclose a `cleanup`
action for recognized inactive metadata directories. The same dry-run and
confirmation rules apply. Cleanup does not read or change conversion targets.
Unrecognized or changed artifacts are preserved; bounded cleanup may defer work
without blocking normal commands. Repeating completed recovery or cleanup
reports `none` without writing. Invalid active evidence is never bypassed as
cleanup.
Large inventories can require repeated cleanup batches. A batch does not claim
to have inspected every directory entry. `migrate metadata --recover`, including
its preview, needs the [workspace recovery implementation](../openspec/specs/platform-and-distribution/spec.md#requirement-separate-platform-admission-from-buildability).

JSON uses `schema_version = 1`, `mode`, `action`, `manifest_path`, `data_dir`,
`statefiles` and `targets`. `manifest_path` identifies the original selection in
recovery; `targets` includes unchanged and absent namespaces. Supplied paths add
`reference_assertions`, each with `input_path`, `identity_key`, `witness` and
`observed_path`. Conversion reports `convert`, `converted` or `already_converted`;
recovery reports `rollback`, `finalize`, `cleanup` or `none`. Cleanup lists its
directories in `cleanup_targets`; `cleanup_deferred` reports skipped or
uninspected work and is not a claim that all inactive metadata was collected.
An execution failure retains the
planned action and adds `error`; it is not a successful conversion result.
Planning failures use the common CLI error envelope. Successful previews,
execution and no-op repeats exit `0`; refusals and execution failures exit `1`; invalid arguments or
missing non-interactive authorization exit `2`. JSON requires `--dry-run` or
`--yes`, which are mutually exclusive.

## `doctor`

```bash
daem doctor [--manifest <path>]
  [--target <target> ...|--all-targets] [--json|--verbose]
```

With a manifest and no target selector, doctor checks only effective targets
and declared resource capabilities. Without a manifest, it can run general
diagnostics. `--all-targets` is mutually exclusive with `--target`.

Doctor is passive. It never launches host CLIs, package managers, plugins, MCP
servers, credential helpers, or network probes. It checks modeled paths,
permissions, executable discovery, capability support, local skill
compatibility, and available passive readiness facts. When the workspace
runtime is available, disposable scratch files and trees exercise publication,
replacement, removal, artifact access, and recovery-provenance capture in
selected cache, workspace, state, data, and target directories (or their
nearest existing parents). Existing files and managed state are not changed.
These checks do not certify server durability or concurrent-writer exclusion.

For Pi MCP, doctor reports passive evidence of an excluded builtin, a
configured Adapter or the same name at both scopes. It distinguishes these
from settings or files it couldn't inspect. It doesn't qualify reader versions
or determine which server a session uses. These checks don't authorize or
block a file edit. See [Pi MCP](host-integrations.md#pi-mcp).

Doctor warns when the build is outside official support but can run workspace
workflows. That warning does not skip the usual checks. An active interrupted
apply still blocks diagnostics before live host inspection; run
`daem recover --dry-run` to inspect the recovery work.

When the workspace runtime is unavailable, doctor reports the prerequisite
that failed, alongside any independent path error. It still checks manifest
syntax when it can resolve the path. Checks such as running Git, searching
PATH for MCP executables, and reading durable file-set or recovery inventory
are not attempted and are marked `unsupported` or `skipped`. Host config
grammar checks read a bounded regular-file snapshot and admit TOML/JSON
structure before decoding. The platform error causes exit status `1` in both
human and JSON output.

Default output prints ok/warn/error/skipped/unsupported totals plus every
warning, error, skipped, and unsupported check. Successful `ok` checks are
count-only. `--verbose` prints every check and bounded detail. Warnings,
skipped checks, and unsupported checks do not fail doctor; errors do. Doctor
JSON schema version is `3` and contains manifest context, selected targets, all
typed checks with `status`, and `has_errors`. Check `status` is not diagnostic
`severity`; apply diagnostics keep the three-value `severity` field. Doctor also
reports a `permission_protection` check. For the optional owner inventory, see
[Reading permission protection](#reading-permission-protection).

## `probe mcp-server`

```bash
daem probe mcp-server <name> [--manifest <path>] [--target <target>]
  [--scope <scope>] [--timeout <duration>] [--dry-run|--yes]
  [--json|--verbose]
```

Target and scope are needed only when the locked server name is ambiguous. Bare
probe uses the shared three-stream terminal contract and asks after disclosing
the exact probe effects; non-interactive execution requires `--yes`. The current
supported rows are documented in the feature matrix.

Dry-run discloses the exact command/args, child-to-host env reference bindings,
inherited process environment policy without values, descriptor-backed selected
project work-directory policy, timeout,
process/package/cache/network/auth/trust effects, cancellation and cleanup
expectations, and non-claims. Execution launches the exact locked stdio command
and attempts MCP initialize for supported rows. If a required source is absent
from daem's environment, it reports the launcher as blocked without starting it.
Interactive execution uses the request it disclosed; manifest or lockfile edits
while confirmation is pending cannot substitute a different command. The probe
does not mutate the manifest, lockfile, state ownership, or host config.

Output remains dimensional: runtime launcher, protocol initialize,
authentication, endpoint health, and tool inventory. No surface emits an
aggregate `ready=true` or `healthy=true`. Probe evidence is current best-effort
runtime evidence, not config convergence, package/cache convergence, host trust,
future apply-skip authority, or persistent status evidence.

Probe JSON schema version is `1` and contains the selected subject, timeout,
exact side-effect disclosure, every dimension, and `has_errors`. Environment
disclosure uses ordered `env_bindings` entries with `child_name` and
`host_source_name`; it never emits the resolved value.

## `refresh extension`

```bash
daem refresh extension <id> [--manifest <path>] [--target <target>]
  [--scope <scope>] [--timeout <duration>] [--dry-run|--yes]
  [--json|--verbose]
```

Refresh selects exactly one declared extension id and its matching locked
`refresh` operation. Optional target and scope are exact safety filters, not
alternate destinations. There is no bulk, wildcard, per-host flag, bare
`update`, or apply-refresh mode.

Dry-run passively builds and discloses the same operation identity, argv shape,
effect envelope, retained effects, observation posture, and non-claims used by
execution. Bare execution uses the shared three-stream terminal confirmation
contract. Non-interactive and JSON execution require `--yes`; `--dry-run` and
`--yes` are mutually exclusive.

`--timeout` bounds only the one delegated host CLI child-process attempt. Its
default is `10m`; accepted values are whole-second durations from `1s` through
`1h`, inclusive. Planning, disclosure, confirmation, passive observation,
attempt-history persistence, and cleanup are outside that child-process
timeout. The selected value is part of the immutable disclosure and refresh
fingerprint, so execution cannot use a different duration after confirmation.

Refresh never changes the manifest, lockfile, or who owns a managed relation.
It refuses a missing or stale lock, an active recovery journal, an unsupported
refresh route, or changed manifest/lock/observation/authority evidence after
disclosure. A route requiring passive evidence must prove the exact relation
present before execution and observe it again afterward. A route whose locked
contract explicitly has no observer may run only as best effort.

Refresh uses the opportunistic metadata-format maintenance described under
[apply](#apply). When conversion is selected, it rebuilds the physical plan;
the confirmed operation, authority, logical State, declarations and host
observation checks must still match before execution.

Claude Code currently supports project and explicit-global marketplace
relations. The command maps public global scope to host `--scope user`; project
scope uses `--scope project`. It may refresh an exact externally installed
declared relation without acquiring daem ownership. A successful result proves
only that the exact relation remains observable after the host update; the
host-selected version, cache, dependencies, restart, activation, and runtime
readiness remain outside the claim.

Codex refresh supports only explicit-global marketplace relations and acts on
the marketplace, so the host may replace its Git snapshot and refresh sibling
caches. Observation does not prove convergence; both unchanged- and
changed-revision successes are `attempted_unverified`. Partial divergence is
possible, and daem does not add another marketplace, claim rollback, or
reinterpret host refusal. See [host integrations](host-integrations.md) for
route details.

For a managed Codex plugin, select its recorded home. If management predates
home tracking and no install or removal is pending for the plugin, use
[`attach extension`](#attach-extension) to record its original home before
retrying. Attachment does not complete unfinished installs or removals. An
unfinished removal in the same home and marketplace also blocks refresh
because the command can change sibling caches. You can refresh an externally
installed plugin without taking it under management.

OpenCode refresh supports project and explicit-global relations; scope controls
whether `--global` is appended, and success remains `attempted_unverified`
because observation does not prove package, version, or refresh convergence.
Host-owned package, cache, config, dependency, activation, and readiness effects
remain outside that claim. Ordinary `apply` does not use `--force`. See [host
integrations](host-integrations.md) for route details.

Pi refresh supports project and explicit-global package relations but has no
update scope flag: both invoke the same host update, which may inspect and
update matching user and trusted-project rows. Success remains
`attempted_unverified`; pinned, local-path, and Git-source behavior remains
host-owned, and trust refusal or no match is a host failure. Daem adds no
approval, self-update, model-update, or bulk-update flags. See [host
integrations](host-integrations.md) for route details.

With managed settings keys, Pi, Codex, Claude Code, OpenCode and Antigravity CLI
refresh require those keys to be already applied and current; they do not apply
changed settings sources. They check selected values in each managed settings
layer and preserve other captured content outside the refreshed package's rows
(Pi) or marketplace entry (Codex). Codex refresh does not
admit plugin-entry changes. Unexpected key/content changes or broadened file access
make refresh fail without automatic content repair. Daem takes the file's
permissions just before launching the host as its limit. A `chmod` after the
preview therefore stands; if the host grants more access, daem removes that
extra access even when the command fails. Interruption may require `daem recover`
before another refresh. Claude Code, OpenCode and Antigravity CLI require physical
separation between their private plugin namespaces and the managed settings;
aliases or nested overlaps without an admitted rewrite profile refuse before execution.
Their commands do not receive permission to change captured native settings.

Dedicated whole files must already be applied and their contents must match
the recorded baseline. Changing only their permissions does not block Refresh.
Refresh does not adopt externally matching
files, apply changed sources or complete key/whole-file ownership changes.
Removing a declaration does not make Refresh delete its file or release its
ownership; use Apply for that change. Whole-owned files must be physically
separate from the configuration the refresh command can rewrite, including
through aliases. Unexpected byte changes fail without automatic content repair;
permission safety and recovery follow the same rules as managed keys.

Antigravity explicit-global refresh repeats the locked install route rather than
using a dedicated update command. Local evidence can show bundle replacement and
malformed `plugin.json` rejection; remote and marketplace resolution remains
host-owned. Passive global observation proves only the selected import row and
matching bundle identity, not version or freshness, so explicit success is
`attempted_unverified`; other source forms retain unsupported observation. Daem adds no
import/link/enable/disable/project-scope or IDE behavior and makes no freshness,
rollback, ownership, or readiness claim. See [host
integrations](host-integrations.md) for route details.

The result classes are:

| Class | Meaning |
| --- | --- |
| `planned` | Dry-run built one valid immutable plan; no host attempt started. |
| `refused` | Selection, lock, evidence, authority, or stale revalidation blocked before launch. |
| `cancelled` | The operator declined or cancellation occurred before launch. |
| `attempted_unverified` | The host request succeeded through a supported route without an outcome observer. |
| `observed_relation` | The host request succeeded and fresh passive evidence proves the exact relation present. |
| `failed` | Launch or host execution failed without a timeout, cancellation, or signal after process start; `attempted` distinguishes pre-launch failures. |
| `partial` | A started request timed out, was cancelled or signaled, succeeded without required post-observation, or could not persist history or complete cleanup; host effects may remain. |

Once a process starts, refresh never retries, rolls back, invokes a separate
install fallback, updates the lock, or claims absence of host effects.
Timeout, cancellation, and signal termination after process start are
therefore `partial`, not proof of an effect-free failure.
Antigravity's disclosed refresh route itself is the host's repeat-install
operation. A sanitized,
operation-indexed attempt row is persisted only for a started process and is
history, not future skip or removal authority.

Refresh JSON schema version is `4` and has exactly these top-level fields:

```text
schema_version command mode selection route disclosure result has_errors
```

Disclosure includes deterministic command/args, environment names without
values, selected-root cwd policy, timeout, effects, retained effects and
non-claims. Success has empty `result.detail`; failure detail derives only from
closed `reason_code`, process and relation-observation facts, never underlying
error strings.

Active recovery is `interrupted_apply`; cleanup-only authority is
`journal_cleanup_incomplete`. Their continuing-fence forms are
`interrupted_apply_file_set_fence` and `journal_cleanup_file_set_fence`.
Published markers use `interrupted_file_set_transaction`, markerless residue
`abandoned_file_set_residue`, census overflow `file_set_fence_census_limit`,
StateDir access/identity loss `file_set_access_unprovable`, and
invalid/incomplete evidence `file_set_evidence_invalid`. Cancellation outranks
these during replan; none becomes `stale_plan` or generic `mutation_authority`.

`result.recovery_barrier` preserves both observed axes, with `unknown` for an
unclassified peer; the known peer still determines the actionable code. Human
failures use the same detail. `process_outcome.reason` and
`authority_outcome.workdir_failed` independently report mechanical outcome and
cwd-authority loss. Summaries exclude subprocess output, raw errors, secrets,
protocol payloads and local paths.

After a refresh result JSON document has been written to stdout, daem does not
append failure prose to stderr. Dry-run failures and write-planning failures
with a disclosed result use one stdout result document and empty stderr. Confirmed
`--yes --json` execution still writes its complete authorization document to
stderr before effects; a later failure remains only in the final stdout result,
so the authorization stream stays one valid JSON document. CLI grammar and
other failures before a result can be formed use the common CLI failure family
when JSON is selected. A result-write failure may still produce a bounded stderr
diagnostic, never a replacement result.

See [carrier routes](../openspec/specs/carrier-routes/spec.md) for target and
source eligibility.

## Progress

Progress is automatic only for human output when stderr is a TTY and the
workflow exposes a meaningful long-running phase. It is suppressed for JSON,
non-TTY stderr, help, CLI misuse, and before interactive confirmation.

Progress covers lock, update and outdated source resolution, apply execution, import
discovery and `refresh extension` host processing. Import writes also report
freshness revalidation/publication. At most one ephemeral stderr line is shown,
with escaped labels and clearing before stable output/diagnostics. Refresh
reports the selected extension and authorized timeout, not invented host
percentages. Duplicate completions never advance counts twice.

A progress write failure disables later progress but does not fail an otherwise
valid operation. A stable disclosure or confirmation-prompt write failure
blocks interactive execution. Any stable human or JSON output write failure
fails the command.

## Streams And Exit Codes

Capture stdout and stderr separately in automation. Read the process status
alongside the [complete JSON result](#json-schema-contract): exit `1` can still
carry a normal status or recovery report. Do not retry a write just because
its result was interrupted or could not be delivered. The
[stream and exit rules](../openspec/specs/cli-protocol/spec.md#requirement-preserve-stream-and-process-outcomes)
cover signal codes, cancellation, and delivery failures.

### JSON Stream Exceptions

- Confirmed [`refresh extension --yes --json`](#refresh-extension) writes one
  authorization JSON document to stderr before effects and one final result to
  stdout. The authorization remains on stderr whether execution succeeds or
  fails. Ordinary execution-failure prose is not appended, but an output-write
  failure can still add a bounded diagnostic.

## Deferred Command Names

There is no top-level `plan`, `diff`, `install`, `uninstall`,
`prune`, `snapshot`, `restore`, or `run` command. Use:

- `lock` to synchronize working changes, `outdated` to check upstream versions,
  and `update` to write those versions to the lockfile;
- `refresh extension` for one explicitly selected supported host-carrier
  refresh;
- `apply --dry-run` for a reconciliation plan and optional diff;
- manifest/add/remove desired presence plus supported apply effects for
  lifecycle work;
- `recover` for interrupted-operation cleanup; and
- native target locations reconciled by apply rather than a runtime wrapper.
