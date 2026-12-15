# Troubleshooting

Start with read-only inspection. Substitute `--manifest <path>` when the
workspace is not selected by the normal current-directory or user-manifest
rules. Keep that same manifest, HOME/XDG environment, and any `--target`
selection throughout inspection and retry. `recover` selects at workspace
scope; omit `--target`.

```bash
daem status --check
daem list outputs --verbose
daem doctor
daem apply --dry-run --diff
```

`doctor` checks passive prerequisites. It does not run MCP servers or mutate
host state. `status --check` returns nonzero when the environment is not up to
date, and a zero exit can still report error-grade diagnostics. Inspect its
findings either way rather than relying on the exit alone. See the
[status contract](cli.md#status) for JSON fields, diagnostics and exact
exit-code behavior.

## Find Your Symptom

- Setup: [platform capability refused](#unsupported-platform),
  [missing or stale lockfile](#lockfile-is-missing-or-stale),
  [skipped import](#import-skipped-an-instruction-hook-or-mcp-file).
- Ownership: [user-state selection changed](#user-state-selection-changed),
  [Codex outputs at different homes](#codex-outputs-are-recorded-at-different-homes),
  [state file is missing](#state-file-is-missing),
  [`ownership_conflict`](#ownership_conflict),
  [`unmanaged_output_exists`](#unmanaged_output_exists),
  [drift](#a-managed-output-drifted),
  [same-name skills at several paths](#same-skill-name-at-multiple-agent-paths).
- MCP: [missing environment sources](#missing-mcp-environment-sources),
  [Pi provider or config mismatch](#pi-mcp-provider-or-config-is-not-current).
- Extensions: [unclaimed carrier](#external-carrier-is-present-but-unclaimed),
  [order change](#extension-order-changed-after-carrier-updates),
  [refresh failure](#extension-refresh-was-refused-or-failed),
  [pending Pi pin change](#a-pi-pin-change-is-pending),
  [Pi removal not converged](#pi-package-removal-did-not-converge).
- Interrupted work: [apply](#apply-was-interrupted),
  [pending permission protection](#permission-only-recovery),
  [management metadata conversion](#management-metadata-conversion-was-interrupted),
  [manifest metadata update](#manifest-metadata-update-was-interrupted),
  [journal from an earlier boot](#recovery-journal-from-an-earlier-boot).
- Other limits: [old durable schemas](#pre-10-durable-authority-schemas),
  [skill-group expansion](#lock-or-doctor-exceeded-the-skill-group-expansion-limit),
  [NFS](#nfs-backed-home-or-workspace).
- [Collect a diagnostic report](#collecting-a-diagnostic-report).

For a planned migration rather than a failure, see
[Use An Existing Environment](migration.md). For on-disk versions and limits,
see [Durable Formats](../openspec/specs/durable-management-formats/spec.md).

## Unsupported Platform

When a required workspace capability is unavailable, `daem doctor` or
`daem doctor --json` reports the reason alongside independent path errors and
checks. Dependent checks, such as durable recovery inventory, are unsupported
or skipped. Follow the reported remedy or use a build and runtime with the
required [capability](platforms.md). A warning about lack of official support
alone does not indicate a missing capability.

## User-State Selection Changed

If the same default user manifest previously worked only from its directory or
with `--manifest`, it may have management in the former local `.daem` root.
Current selection always uses its XDG state root. Preview the transfer rather
than removing/re-adding resources or copying state files:

```bash
daem migrate state --dry-run
daem migrate state --yes
```

Preserve your explicit `--manifest` when needed. Migration moves management
records, not installed files, host packages, or the cache. Keep the receipt
at the old state location; do not copy the old snapshot back over it.
For interrupted migration, use `daem migrate state --recover --dry-run`. Before
migrating, preview recovery of any old Apply journal with
`daem recover --legacy-user-state --dry-run` and finish it under that selection.
Finish any interrupted legacy authoring transaction before migrating, using
the command and daem version that wrote it.
Destination conflicts, changed roots and missing recovery evidence are not
fixed by `--yes`. See the [migration spec](../openspec/specs/metadata-migration/spec.md)
for the transfer, cache and recovery rules.

## State File Is Missing

If daem reports that the state file is missing but output ownership remains,
keep the registry and host files. If you have a backup of the matching state
file from before the loss, restore it with mode `0600` and run
`daem status --check`. Use the same manifest and HOME/XDG selection as before.
Daem cannot infer what it last applied from the current settings.

If you have no backup, preview the ownership release:

```bash
daem recover --release-output-ownership --dry-run
```

Add the original `--manifest` argument if you use one. The preview covers all
settled output claims and document bindings for that state file, even if some
come from another manifest that shares it. If you want to stop managing those
outputs, keep `--release-output-ownership` and the same workspace selection
when you [approve the current release plan](#approving-a-recovery-plan).
Host files are left in place, but daem no longer protects them under those
claims or remembers their applied baselines. If you later want to manage the
existing settings again, review a separate `daem apply --dry-run --manage-existing`
preview; adoption requires a match rather than overwriting a difference.

This release does not clear pending journals, permission recovery, or published
metadata transactions. Follow the reported recovery instructions first. For a
pending manifest and lockfile transaction, see
[Manifest Metadata Update Was Interrupted](#manifest-metadata-update-was-interrupted)
to settle the record before releasing ownership. Keep any reserved claims whose
journal is missing; a state backup alone cannot settle them. Daem also refuses
release if it cannot match the owner to the current state location. Check the
original manifest and HOME/XDG selection before retrying; do not edit the
registry or remove migration receipts.

## Pre-1.0 Durable Authority Schemas

Old statefile v7, ownership/carrier registry v1 and journal v7 recorded path
strings without current filesystem witnesses. Daem cannot infer their case or
Unicode namespace semantics.

Output ownership registry v4 stores whole-path or native-key claims separately
from document identity bindings. Populated v2 and v3 registries remain readable
without rewriting them. The next state-changing guarded write upgrades to v4
and preserves v2 keys as literal slash-separated segments, not JSON Pointer
escapes. After that write, use a daem version that understands v4; older binaries
cannot read the new registry.

Only exact empty artifacts can retire automatically: v7 state with all seven
fact arrays present/empty, or v1 registries with present/empty `claims`. Reads
do not rewrite/delete them; the next state-changing guarded write uses current
schema. Missing, null, populated or unknown fields remain blocked. Fields
require exact ASCII `lower_snake_case`; `CLAIMS` is not an alias.

Every pre-v15 journal is blocked, never rewritten or adopted. Version 14 used
the previous canonical state encoding for authority fingerprints. Version 13
lacks the current tagged ownership footprint. Earlier versions also lack
recovery authority: v12 removal-demand coverage, v10 durable Linux mount
identity, v9 transition foreign key/global-root binding, or v8's transaction
contract. Ordinarily recover with the writer before upgrading, but **v10
requires the continuity check below**.

Do not unconditionally open a v10 journal with its old writer. That writer can
authorize Linux recovery with a reusable mount witness that lacks the current
boot-bound evidence. Use it only after independently establishing that the
journal was created in the current boot and that no relevant filesystem was
unmounted or remounted since capture. If either fact is unknown, stop: preserve the journal,
its backups, and the affected filesystem state for manual analysis. Do not run
the old writer merely to bypass the current refusal.

No action is needed for a new workspace with none of these old durable files.
If a populated old artifact or any old recovery journal exists, do not hand-edit
it into the new schema: a witness must come from a fresh filesystem observation,
and changing the JSON would forge authority rather than migrate it. A schema
version newer than this daem understands instead requires upgrading daem; do not
apply the old-binary retirement procedure to a future schema.

Do not edit or delete the statefile, shared ownership registry, carrier claim
registry, or recovery journal to bypass the refusal. Use this single
dry-run-first retirement and re-adoption route:

1. Keep an exact copy of the manifest and lockfile in version control, and use
   the daem binary that wrote the old schema against the same manifest path.
2. If that version reports an active v10 journal, first apply the v10
   continuity rule above. For any old journal whose old-writer recovery remains
   authorized, run `daem recover --dry-run`, review it, and complete that
   recovery before changing declarations. If v10 continuity cannot be
   established, stop and preserve the evidence instead of continuing this
   procedure.
3. Capture `daem status --json` and `daem apply --dry-run --diff` as evidence of
   the old managed state.
4. With the old version, remove the manifest's managed resources through
   ordinary `daem remove` operations, review the resulting `daem apply --dry-run
   --diff`, and apply the retirement. This lets the old version remove its own
   host outputs and release state and shared claims through their normal
   protocols. It may leave the exact empty v7/v1 artifacts described above.
5. Confirm no recovery journal remains. Restore the manifest declarations from
   version control. With current daem,
   run `daem lock --dry-run --verbose`, `daem lock`, and `daem apply --dry-run
   --diff`; then apply only after the recreated outputs and any
   `--manage-existing` adoption are acceptable.

Do not mix the old and current daem versions between these steps. If ordinary
old-version recovery or retirement cannot complete, preserve the files and
diagnostics for manual analysis rather than deleting authority evidence.

## Recovery Journal From An Earlier Boot

Linux journals, including state-only journals, bind the selected manifest root
to the capture boot. After reboot, recovery refuses before
host/state/ownership/cleanup effects. Preserve the journal/backups for manual
analysis; never edit/delete them to bypass refusal. This changes neither
manifest nor lock and does not block a clean workspace. Automatic cross-boot
recovery is unsupported.

## `ownership_conflict`

A physical destination conflicts with existing management. Run
`daem status --verbose` to see the paths. If the conflict names two Codex
homes for this workspace, see
[Codex outputs at different homes](#codex-outputs-are-recorded-at-different-homes).
If another manifest owns the output or an overlapping config projection,
matching content does not permit co-ownership.

1. Run `daem list outputs --verbose` and identify the owning manifest and
   destination.
2. If the existing owner is correct, edit or remove the declaration from that
   manifest, refresh its lock, and apply that removal.
3. If an operation was interrupted, run `daem recover --dry-run` for the owning
   manifest before retrying.
4. Run `daem status` for the new manifest after the old claim is released.

`--manage-existing` does not steal a claim. Do not delete daem state or shared
ownership files to bypass this check.

## Codex Outputs Are Recorded At Different Homes

Older versions placed global instructions, MCP entries, and hooks under
`~/.codex` even when global `agent_config` and plugins used `CODEX_HOME`.
Daem now uses [one home for all of them](manifest.md#codex-home). If choosing
another home leaves a single set of managed outputs behind, reselect its
original home and run `daem status --verbose` before applying. When daem
records a home for ordinary Codex outputs, it uses a State format older
versions cannot read. A status check or an unchanged apply does not rewrite
the old record.

If the same workspace manages outputs at both homes, switching between the
two can keep apply blocked. To consolidate into the previously configured
`CODEX_HOME`, start with no interrupted work and leave plugin declarations
unchanged:

1. Select the home that contains the managed `agent_config` files and save their
   declarations. Preview `daem unmanage agent-config <id> --dry-run` for each,
   then run it without `--dry-run`. It releases management without editing the
   Codex files.
2. Select the original `~/.codex` location. Save and remove the declarations
   for the global instructions, MCP entries, or hooks managed there. Run
   `daem lock` and preview `daem apply --target codex --dry-run` before applying
   their removal.
3. Select the destination home, restore the saved declarations, and run
   `daem lock`. Preview `daem apply --target codex --manage-existing --dry-run`
   and confirm the plan if it shows the expected new outputs and matching settings.

## Same Skill Name At Multiple Agent Paths

`doctor`, `status`, or `apply` may report
`skill_discovery_duplicate_retained` when the selected skill destination and
another same-name directory both exist in modeled discovery roots for the same
target and scope.

1. Run `daem list paths --target <target>` to compare the selected write root
   with the target's other discovery roots.
2. Check the reported directories and the target's own loading behavior.
3. If the selected root is wrong, set a supported target-specific `install_to`
   in the manifest, then run `daem lock` and preview apply again.
4. If the retained copy is obsolete, remove it manually only after confirming
   that no other workspace or target needs it.

This passive, point-in-time warning does not itself block apply. Daem checks
exact cataloged paths, not host precedence, and neither adopts nor deletes
retained copies; files may change afterward.

## `unmanaged_output_exists`

The desired destination or config entry exists but the selected manifest does
not own it. Use `daem status --verbose` to identify the destination and, for a
shared config, its selected entry. Compare that content with the declaration
and source outside daem: blocked plans do not produce `--diff` output.

If the live output is exactly the desired output and should become managed,
preview and confirm registration:

```bash
daem apply --manage-existing --dry-run
daem apply --manage-existing --yes
```

Daem refuses content-mismatched registration; managed-file adoption also
requires matching file metadata. Review any shared-config document-mode changes
in the plan. If the existing content is intentional, align the
source/declaration, run `daem
lock`, then preview exact adoption again. Import can copy supported host
configuration into user-owned sources and declarations; it does not claim the
original output. Otherwise preserve a copy before manually changing or moving
unowned material. For a shared config, do not replace the whole file or remove
unrelated entries to resolve one overlap.

`--manage-existing` is not an overwrite flag. Adoption grants later update and
removal authority. Review the entire preview: an apply that records an exact
config contribution may also execute a disclosed MCP delegate or other action.

## Missing MCP Environment Sources

`daem doctor` reports missing `from_env` variable names in the environment
where it runs. It cannot check the environment of an agent or service that will
start the server later.

- If the agent starts the server, set the named variables in the agent's shell
  or service environment. Locking, writing, and removing the config do not
  require the values.
- If `daem probe mcp-server` starts the server, or confirmed apply schedules a
  Claude Code project MCP command, set the variables in the environment that
  launches daem. A missing variable prevents that launch. A delegate failure
  leaves configuration already written in place and stops work scheduled after
  the delegates. Check the reported attempt and preview again before retrying.

Put the variable names, not their values, in the manifest. A defined empty
value counts as present; that does not establish authentication.

## Pi MCP Provider Or Config Is Not Current

Start with the recorded form. `backend = "shared"` writes configuration
independently of the reader; an omitted backend means legacy Adapter.

```bash
daem status --target pi --verbose
daem apply --target pi --dry-run --diff
```

- If shared settings are current but the server does not appear in Pi, run
  `daem doctor --target pi`. Check whether the builtin is excluded, whether
  there's an Adapter installation, and whether the same name appears at both
  scopes. These checks use settings and installed metadata without running Pi.
- To move a legacy entry to the shared form without removing it from the file,
  follow [Switching Existing Pi Entries To The Shared Form](host-integrations.md#switching-existing-pi-entries-to-the-shared-form).
- For Native, `host_prerequisite = unqualified` reports an unobservable/incompatible
  Pi version, disabled/unobserved builtin, configured Adapter intent or unobserved
  settings. Inspect its reason and detail; daem neither repairs settings nor
  changes the backend. Plain status still reports the other targets, while
  `status --check` and dry-run fail for the blocker. Confirmed apply refuses the
  selected plan before publication; use an explicit `--target` for independent work.
  Enabled Native servers connect at Pi startup, subject to project trust.
- A configured Adapter package must be removed from user/project settings before
  Native qualification, even with `extensions: []`, an exclusion filter or an
  `autoload: false` delta. Installation absence is not an exception, and Native
  qualification does not execute npm/pnpm/Bun location queries. See
  [Pi Native And Adapter](host-integrations.md#pi-native-and-adapter) for the
  bounded source-intent checks.
- To switch between the two legacy forms, follow
  [Moving From Adapter To Native](host-integrations.md#moving-from-adapter-to-native).
- For Adapter, `provider_prerequisite` reports package presence and the freshly observed
  exact version separately from config projection. Supported stable versions
  are `>=2.13.0` and `<3.0.0`; `2.15.0` is the deeply inspected artifact, not a
  permanently pinned version.
- A project provider may require Pi project trust before it loads. A global
  provider can read project MCP layers even under `pi --no-approve`; an
  unowned eager entry may execute before trust. Legacy Adapter entries use `lazy`; daem
  does not sanitize other project MCP files. Review `.mcp.json` and
  `.pi/mcp.json` before using a global provider.
- A conflicting `effective_shadowing` names a higher-layer same-name definition.
  Review the six provider layers in the Host Integration Contract; daem mutates only the
  selected `.pi/mcp.json` or agent-root `mcp.json`.
- `EFFECTIVE_STATE_UNOBSERVED` means a supported effective-config observer lacks
  usable current evidence. Inspect the reported Pi layers before treating the
  binding as unshadowed. `EFFECTIVE_OBSERVER_UNSUPPORTED` instead identifies a
  placement without that observer; it is available in verbose/JSON output,
  not repeated as a per-resource basic warning.
- After removing a managed binding, a lower unowned definition may become
  effective. That is reported as fallback, not deleted.
- If the package was manually removed or disabled, rerun the reviewed apply.
  Historical install evidence never substitutes for fresh package and config
  observation.

Use `daem remove extension <provider-id>` only when the provider package itself
is also undesired. Removing only the MCP row intentionally keeps the provider.

## External Carrier Is Present But Unclaimed

An extension installed outside daem can be claimed only after its exact
declaration and full future lifecycle are known:

```bash
daem add extension <id> <source> --target <target> [--scope <scope>]
daem status
daem apply --manage-existing --dry-run
```

If the manifest was edited directly, run `daem lock` before status. Continue
with confirmed apply only when the dry-run says `would record external carrier
claim` and its source, target, scope, future removal effects, and non-claims are
acceptable.

- `carrier adoption available` receives the dry-run hint.
- `carrier adoption unavailable` includes the first lifecycle blocker and
  receives no success hint.
- Source-inexact, same-name, normalized-equivalent, shadowed, stale, ambiguous,
  or conflicting evidence is refused rather than approximated.
- Current Antigravity CLI external rows are source-inexact and cannot be
  claimed through manage-existing.
- Adoption invokes no host install command. Later manifest omission may still
  invoke the bounded managed-removal route disclosed by dry-run.
- If apply fails after execution was attempted, the claim result may be
  unknown. Run `daem status`; do not infer absence from the error or delete
  state/registry files.

`daem import` can author source-exact extension declarations for supported
Codex, Claude Code, OpenCode, and Pi rows, but it is not a shortcut around
these steps. Import writes no lock or management claim. Review the generated
declaration, run `daem lock`, and use explicit `apply --manage-existing` only
when the resulting exact relation is eligible and intended.

## Lock Or Doctor Exceeded The Skill-Group Expansion Limit

Skill-group source/selector overflow rejects the whole lock without a partial
lockfile. Doctor reports an error and omits all selector-expanded checks, not
just the overflowing subset.

Use fewer declarations/roots, narrower repository roots or smaller explicit
groups, then retry. Files/links count as entries; exclusions do not refund
selection work, and shared listings do not make extra declarations free. [Skill
Groups](manifest.md#skill-groups) lists the fixed, non-configurable ceilings.

## Import Skipped An Instruction, Hook, Or MCP File

Import reads existing agent files as untrusted input. An instruction file is
skipped when its final path is a symlink, it is not a regular file, it exceeds
128 MiB, or it changes during the read. Replace a final symlink with an owned
regular-file copy only when that is the desired source of truth; do not point
import at a FIFO, socket, device, or directory.

Hook JSON skips unsafe files, documents over 4 MiB, duplicate keys, depth over
64, more than 256 events/4,096 groups/4,096 handlers, event names over 256
bytes, and input other than one complete UTF-8 JSON value. Comments are
rejected. Check/apply/recover use the same limits and reject oversized
rendered/restored output before writing.

MCP import skips the whole document for unsafe final-path shape, changes during
read or the codec's 4 MiB limit; no partial servers are imported. OpenCode also
skips strict `opencode.json` when the cataloged `opencode.jsonc` alternate
exists. Move/remove the alternate only if strict JSON should be authoritative,
then preview again. Daem never edits either host file. An alternate appearing
before publication or a rewritten/replaced primary makes the plan stale—even for
identical bytes or unchanged selected rows. The appeared alternate is not
traversed/read.

For a failed skill-source write, stabilize every contributing route and ensure
an exact regular root `SKILL.md`, only regular files/directories and no nested
symlinks. A resolved top-level symlink is allowed. Merged imports require all
routes to remain stable; the representative route supplies copied bytes.
Planning/staging limits are 100,000 entries, 64 descendant-directory levels and
4 GiB per tree; the containing inventory does not reduce tree depth. Aggregate
freshness allows 400,000 entries/16 GiB, without widening per-tree limits.

Root inventory allows 100,000 immediate entries, 32 MiB total name bytes and
4,096 bytes per name across new distinct resolved roots. Reduce unrelated
entries, shorten names or select fewer roots if exceeded. Reused inventories and
live-root bindings are revalidated on reuse, after revision capture and before
publication; child reads stay under the captured root. Changed roots/aliases or
copied identity prevent manifest/partial-skill publication. Retry `daem import
--target <target> --dry-run` only once stable and within bounds.

Hook import allows 4,096 skipped entries and 256 KiB total skip diagnostics.
Document overflow yields one `hook_import_budget_exceeded` skip, never a
valid-looking subset. Fix the live file and retry `daem import --target <target>
--dry-run`.

Imported hooks must satisfy the desired model: invalid UTF-8,
control/bidirectional-control text and other model violations are skipped. Valid
event-based names stay unchanged so later merge still correlates them.

On macOS/Linux the final file is checked as regular without following symlinks
or blocking on a special file. Cancellation occurs between filesystem
operations, not inside an OS call already entered.

## Extension Order Changed After Carrier Updates

Pi install/OpenCode edits can reveal new order risks. After carrier work,
interactive apply discloses only the newly observed managed/foreign precedence
changes and asks `Proceed with updated apply plan?`. Each risk identifies the
relation, foreign load identity and before-to-after/after-to-before movement.
Unsafe/local identities use stable `redacted:sha256:<digest>` labels, not
credentials, query material or local paths.

Non-interactive `apply --yes` stops instead. Inspect `daem apply --dry-run`,
then rerun interactively if the revised precedence is acceptable. Do not infer
that completed carrier work was rolled back. Daem does not start later
delegates after this stop.

If one OpenCode document converges and a later document fails, the result lists
each physical sequence as `converged`, `failed`, or `not_attempted`. Preserve
the selected files and recovery evidence, repair only the reported external
cause, and rerun apply. Retry reobserves current files and does not trust a
historical success row as convergence evidence.

## Approving a Recovery Plan

`daem recover --yes` selects the recovery that is eligible when it runs, under
the supplied workspace and recovery options, and runs it without a prompt.
Use `--yes` only if you intend to authorize that current selection. An earlier
`--dry-run` does not bind it: the work can change even if the recovery kind
stays the same.

Approval for an interrupted write does not also approve its recovery. If
approval covers only an earlier recovery preview, run `daem recover`
[interactively](cli.md#execution-modes) with the same workspace and recovery
options. Omit `--dry-run`, `--json`, and `--yes`. Review the plan shown before
the prompt and confirm only the work you approve. If you cannot confirm
interactively and approval is limited to the old preview, stop without writing.

## Apply Was Interrupted

While a recovery journal is active, ordinary operations that could conflict
with it are refused. Use the same workspace for recovery, including after an
interrupted `replace agent-config` that left an Apply journal. If the first
global Claude Code hook install stopped before recording the settings path, use
the original `CLAUDE_CONFIG_DIR` or leave it unset if the install used the
default. Inspect the recovery plan first:

```bash
daem recover --dry-run
```

Then [approve the current recovery plan](#approving-a-recovery-plan). Recovery
may clean up a completed journal, roll back guarded changes, or finish ownership
finalization. Do not edit host files, the statefile, shared ownership data, or
the journal while recovery is pending.

If an earlier command reports `journal_cleanup_incomplete`, preview recovery
again with the same selection. A plan classified as `retained_cleanup_residue`
means host, statefile, and ownership recovery is already complete. The only
action is `finalize_journal_cleanup` over the exact correlated retirement
artifacts. Review it and [approve the current recovery plan](#approving-a-recovery-plan).
Do not delete hidden residue or the visible retirement control manually. Stale,
replaced, malformed, or cross-paired artifacts block cleanup.

If a cleanup obligation reports `namespace_changed` because a captured
existing parent is absent, daem cannot tell whether that exact directory was
unlinked or moved elsewhere. It retains the journal and performs no cleanup.
If an operator or tool moved the same directory, restore that exact directory
object to its original path and rerun `recover --dry-run`; do not create a
replacement directory. If the directory was actually unlinked, preserve the
journal for manual analysis because current daem has no durable evidence that
can authorize automatic retirement.

If recovery reports missing or conflicting [removal evidence](../openspec/specs/interrupted-operations/spec.md#requirement-qualify-every-removal-intent-before-retirement),
leave the parent, staging entries, and backups in place. Do not delete entries
just because their names share a prefix.

If recovery reports a pre-1.0 `.daem-tombstone-<32 lowercase hex>`, stop the
upgrade path. The current binary recognizes that exact old format only to
block; it does not inspect or migrate the old authority schema. Other names in
the `.daem-tombstone-` namespace are blocked as malformed. Use the daem version
that wrote a valid old tombstone to finish recovery, then upgrade. Do not rename
or delete the directory merely from its prefix. Remove it manually only after
independently proving that no interrupted apply or backup data remains.

If a command reports `journal retirement committed; hidden GC cleanup did not
complete successfully; no recovery action remains`, the journal residue was
already removed and semantic retirement completed. A private GC directory may
remain with retirement-control metadata, not journal backups. The command
still exits unsuccessfully so the physical cleanup failure remains visible,
but `daem recover` has no legal plan for GC-only residue and later commands are
not blocked. Daem does not automatically sweep the directory after restart
because the hidden name alone grants no deletion authority. Do not delete it
solely from its name.

## Permission-Only Recovery

If daem reports pending permission protection, run `daem recover --dry-run`
for the same workspace. If the original manifest was removed, give its original
path with `--manifest`. For a custom Claude Code profile, use the original
`CLAUDE_CONFIG_DIR` so it selects the recorded settings file.

If the preview selects permission recovery, use the same selection to
[review and approve the current plan](#approving-a-recovery-plan). It can
restrict access without restoring file contents or rerunning the host command.
For example, if an owner has already tightened a protected file from `0600`
to `0400`, recovery leaves the narrower mode in place.

If the preview selects journal recovery or retired-journal cleanup, approve
that work first. Then run `daem recover --dry-run` again: journal recovery
leaves unrelated permission protection pending. If daem reports a conflict
with a protected file or its management records, preserve both records and
inspect the reported blocker. See the
[permission recovery rules](../openspec/specs/permission-protection/spec.md#requirement-recover-access-without-recovering-file-contents-or-replaying-the-command)
if recovery is blocked or only partly completes.

## Management Metadata Conversion Was Interrupted

If a command reports a global metadata boundary with an interrupted transaction
or invalid recorded conversion evidence, inspect that evidence through daem:

```bash
daem migrate metadata --recover --dry-run
daem migrate metadata --recover --yes
```

Review the first result before running the second command. Keep the same HOME/XDG
environment and data directory. Recovery identifies the recorded original
manifest; another workspace sharing the data directory can inspect and complete
it. The ordinary `daem recover` command handles apply journals, not this metadata
conversion. Do not delete transaction evidence to unblock other workspaces.
If the recovery preview refuses damaged evidence, preserve its diagnostic and
the recorded files rather than guessing a repair. See
[`migrate metadata`](cli.md#migrate-metadata) for conversion and recovery inputs.

The same boundary can also be refused because metadata is inaccessible, its
identity cannot be established, or active evidence exceeds observation limits.
These errors do not establish that conversion was interrupted.
Follow the reported cause: restore directory access when required and preserve
the metadata and evidence before retrying. Do not delete them to bypass the
boundary.

Inactive preparation or retired directories in the shared metadata directory
do not block other workspaces. The commands above can disclose and authorize
`cleanup` when no active transaction exists. Daem checks the private namespace,
ownership, shape and exact directory identities; a filename prefix alone is not
permission to remove arbitrary files. Unknown artifacts and incomplete active
evidence are preserved, and deferred cleanup is not a normal-operation fence.
The [markerless-residue guidance below](#manifest-metadata-update-was-interrupted)
still applies to ordinary project StateDir transactions, whose recovery policy
is unchanged.

## Manifest Metadata Update Was Interrupted

An interrupted `add`, `remove`, `unmanage` or `import agent-config` can leave a
published metadata marker. A command that requires a settled file set can stop
with `interrupted file-set transaction`. `daem lock --dry-run` can still
compare the files as they stand; its success does not clear the marker or
mean `daem lock` can write. Choose the recovery action by the interrupted
command and the record it left:

| Evidence | Action |
| --- | --- |
| Active Apply journal (`interrupted_apply`), including after `replace agent-config` | Start with `daem recover --dry-run` using the original manifest selection. Finish journal recovery before retrying a write; it leaves independent declaration transactions alone. |
| Interrupted `unmanage agent-config` with a management-release journal | Preview `daem recover` with `--dry-run` under the original selection. It settles the release's own file-set and then its management records without changing host content. |
| Already-retired journal with cleanup left (`journal_cleanup_incomplete`) | If you intend to apply, start with `daem apply --dry-run`. It shows cleanup if the records qualify. To clear only the journal, start with `daem recover --dry-run`. |
| Interrupted `import agent-config` | Do not resend the approved write. Preview the same request with `--dry-run --json`. If it offers `operation: "recovery"`, review the files and direction and approve the new recovery fingerprint. See [Retrying `import agent-config`](cli.md#retrying-import-agent-config). |
| Interrupted `add` or `remove` involving only the manifest and default lockfile | Run `daem recover --declarations --dry-run` with the same manifest selection. Keep `--declarations` when you [approve the current plan](#approving-a-recovery-plan) to settle the record without making a new edit. |
| The selected manifest and default lockfile already match the completed update | `daem outdated` and `daem update` still refuse. `daem lock` can clear a verified completed record and synchronize the manifest while retaining matching versions. A blocking retired journal is cleared first if both records qualify. If you intend to apply, `daem apply --dry-run` shows eligible cleanup without performing it. |
| Interrupted `unmanage` with a file-set record that includes State or a registry | Retry the write with the original workspace and resource selection only if you still want the release. The command checks the recorded files against its write scope, settles the record, then prepares the new release. Otherwise leave the record in place. |
| Interrupted state migration | Use `daem migrate state --recover --dry-run`. |
| Marker version 1 or 2 | Current daem preserves it. Finish recovery with the version that wrote it before upgrading. |
| Invalid/incomplete evidence, out-of-authority target or unclassifiable before/after image | Preserve diagnostics/state for manual inspection; repair before journal recovery. Never edit recorded files independently or delete the marker. |
| StateDir access/identity cannot be established | Restore it before recovery, even if a journal was observed. An accessible RecoveryDir child is insufficient. Do not retry a write as if a marker existed. |
| Bounded census overflow with accessible StateDir | Journal recovery may proceed if RecoveryDir is readable, but the census fence remains. This is neither a marker nor named residue; do not infer a retry or prefix-deletion remedy. |

After an interrupted `import agent-config`, `outdated`, `update` or a lock write can
reject the capture record as invalid evidence or say that marker version 4
was written by a newer daem. The import command reads that format. Use its
capture recovery preview before attempting an upgrade or manual repair.

If declaration recovery restores a partial edit, run `add` or `remove` again
only if you still want that edit. If it clears a completed record, the edit
is already present.

If the command reports that one record was cleared before a later failure, do
not restore it. Read the remaining error or run a fresh preview to identify
what still needs attention.

If a manifest or lockfile link changed after the interrupted write, restore its
original target mapping, then follow the row for that command. The
recorded-target diagnostic helps identify the mismatch; do not delete the
marker or treat its paths alone as permission to modify another file.

Markerless `.daem-tmp-*`, legacy `.metadata-stage-*`, `.daem-tombstone-*` or
`.daem-cleanup-*` residue is a separate fence. Authoring/unmanage retry, refresh
and recover do not remove it. Preserve it; never delete, rename or empty by
prefix. `recover` reporting `no recoverable journal operation` does not mean the
state directory is clear: any observed continuing file-set fence still blocks
ordinary work. There is no supported automatic cleanup for markerless residue.
Preserve the residue, selected manifest/lock, state/registry records, and error
output for manual analysis of its origin and any retained backup data; the name
alone cannot establish safe disposal. If a recoverable journal exists, resolve
it first, then follow the table for any remaining marker. Leftover siblings
still block until independently resolved. `unmanage` does not inspect or repair
metadata transactions while journal authority remains.

## Lockfile Is Missing Or Stale

Direct manifest edits and imports require an explicit lock refresh:

```bash
daem lock --dry-run --verbose
daem lock
```

`add` and `remove` update the manifest and lockfile together. If a branch
moved but `lock` reports no change, it kept the recorded commit. Check
`daem outdated`, then run [`daem update`](cli.md#update) to advance it.
If daem reports a pending transaction, see [Manifest Metadata Update Was Interrupted](#manifest-metadata-update-was-interrupted).

## Lockfile Is Damaged

Run `daem lock --dry-run` with the same manifest selection. If the preview
reports a rebuild, run `daem lock` after checking the newly resolved counts.
The previous lock could not be compared, and floating sources may resolve to
different versions. Preview host changes with `daem apply --dry-run --diff`
after rebuilding if you intend to apply the result.

Rebuilding requires an intact schema 7, 8 or 9 header and a damaged TOML body.
If the version is unreadable or the contents are valid TOML but do not match
the lock schema, restore a known-good lockfile instead. For a newer schema,
use a daem version that reads it. If the lock destination overlaps an input,
separate the paths before rebuilding.

## Extension Refresh Was Refused Or Failed

Preview the exact selected host route and its broader effects first:

```bash
daem refresh extension <id> --dry-run --verbose
```

- A missing or stale lock requires `daem lock`; refresh never repairs or
  rewrites the lock itself.
- A wrong `--target` or `--scope` is a failed safety filter, not an alternate
  destination.
- Claude Code requires fresh passive evidence that the exact selected relation
  is present. Observed absence is an install/apply concern and never falls back
  to install from refresh.
- `attempted_unverified` is the expected successful refresh result for Codex,
  OpenCode, Pi, and Antigravity CLI rows without a supported refresh-specific
  postcondition. It is history, not convergence or authority to skip a later
  explicit request.
- A missing executable fails before host mutation. A started host failure or
  `partial` result may retain host changes; daem does not claim rollback.
  Inspect the named host state and retry only after reviewing the same dry-run
  disclosure.

Refresh never removes, disables, uninstalls, prunes, or repairs plugin-bundled
contributions. See the
[Host Integration Contract](host-integrations.md#explicit-carrier-refresh) for
each host's native command and verification strength.

## A Pi Pin Change Is Pending

A failed or unverified managed Git pin change can leave durable intent even
when Pi settings already show the new pin. Preserve the manifest, lock, claim
records and scoped Pi state. The recorded original target is the intended new
pin, not the previously managed pin.

1. Run `daem status --verbose` with the original manifest and target selection.
   Inspect the from/to pins, pending intent and reported conflicting consumers.
2. Keep that pending target in the declaration and lock. If it was changed or
   omitted, restore that declaration and run `daem lock`; do not edit the claim
   or settings to manufacture completion.
3. Resolve the reported external cause, then run `daem apply --dry-run` with
   the same selection. Review reset/clean, dependency-script and other effects.
4. Only if the fresh plan is acceptable, run interactive apply or explicitly
   authorize it with `--yes`. A retry invokes Pi again, even if settings already
   show the target. Confirm the resulting management with a fresh status.

`recover` handles daem journals, not native Pi rollback. Removal, refresh,
adoption and unmanage cannot abandon a pending pin change. If the original
pending target or exact scoped evidence cannot be restored, there is no
supported automatic cancel or rollback; preserve evidence for manual analysis.
See [Pi pin transitions](../openspec/specs/carrier-lifecycle/spec.md#requirement-keep-a-managed-pi-git-pin-transition-exact-and-resumable).

## Pi Package Removal Did Not Converge

Run `daem status --verbose` and preview the same desired absence again:

```bash
daem apply --dry-run --verbose
```

- `effect_postcondition_unsatisfied` means the selected settings row may be
  absent while the scoped npm package or Git checkout remains. Inspect only
  the disclosed Pi scope; after repairing the host-owned partial state, rerun
  apply so fresh evidence can settle the retained pending removal without
  blindly invoking Pi again.
- Unreadable, malformed, symlinked, or changing settings and artifact paths are
  unavailable evidence, never proof of absence.
- Local-path removal must leave the referenced source content unchanged. A
  changed or deleted source blocks claim retirement even when the settings row
  disappeared.
- Global removal proves only that no other daem manifest claims the same
  carrier. It cannot detect arbitrary external projects that still use it.

Use `unmanage extension` instead when the intended outcome is to retain the Pi
relation and release only daem's management authority.

## A Managed Output Drifted

Ordinary apply refuses to overwrite or remove a managed output that differs
from its recorded baseline. Preserve local edits, then run `daem status --diff`
with the same manifest and targets. It compares the host with the current lock
even when `apply --dry-run --diff` is blocked. A recorded hash is not a backup.

For a copied skill, changing or removing a shipped file is drift even if the
next release no longer ships that file. Adding a cache or a note is not drift;
it stays in place until daem replaces or removes the skill directory. Move
anything you want to keep outside that directory before applying.

If daem cannot verify an older installation without a shipped-file list,
preview [metadata migration](cli.md#migrate-metadata) with
`daem migrate metadata --baseline-tree <dir> --dry-run`, using a matching copy
of the original release.
If an interrupted Apply cannot verify the old baseline, use
[`daem recover --baseline-tree <dir> --dry-run`](cli.md#recover) instead. The
reference tree proves the baseline; recovery still restores from journal backups.

Choose the intended direction before changing files:

- **Keep an intentional edit at the same destination:** update the original
  source or declaration to produce that content, run `daem lock`, then preview
  apply. For example, edit the source Markdown for a managed instruction, not
  just the generated `AGENTS.md`. When the live content and required metadata
  exactly match the newly locked output, apply can record the current managed
  state. Recheck the whole preview before authorization.
- **Restore declared content:** after preserving the edit, independently restore
  the known managed baseline, including required metadata. Then preview apply
  again; it can update that baseline to the locked desired output. Daem has no
  general automatic baseline-restore or force-overwrite command. If the baseline
  is unavailable or uncertain, stop for manual analysis rather than deleting
  state or replacing the output speculatively.
- **Release ownership:** removing a declaration and applying is a removal path,
  not a way to leave the output in place. For an agent configuration declaration,
  [`unmanage agent-config`](cli.md#unmanage-agent-config) keeps the current file
  contents and releases the whole declaration's management. It can also
  release retained management after you remove the declaration. For an
  eligible extension, [`unmanage extension`](cli.md#unmanage-extension) keeps
  the host relation; it cannot release a pending Pi pin change.

If the reason is `wrong_output_kind`, the recorded file or directory has been
replaced by another kind of entry, such as a symlink. Daem leaves it alone.
Move the conflicting entry aside, then preview apply to recreate the managed
output. An occupied destination that daem never owned is instead reported as
`unmanaged_output_exists`.

For a config entry, reconcile only its owned contribution and preserve disjoint
host fields. For a moved or removed destination, source changes alone do not
settle drift at the previous path: its retained baseline must still match.
`--manage-existing` does not bypass drift, and `recover` is not a drift-repair
command. If a recovery journal is active, resolve it before manual host edits.

### Agent Configuration Removal Is Blocked

If you remove a declaration or a managed key from its source, run `daem lock`
and `daem apply`. When the removed key or dedicated file is already absent at
its recorded destination, apply drops the management records without writing
the configuration.

If `status` reports `stale_lock` for a key you planned to remove, check the
sources that feed the same file. For example, after you drop `ui.model` and
relock, restoring `ui.model` or setting `ui` to a string blocks deletion.
Review `daem lock --dry-run` and relock the values you want. If the check
reports `missing_live_observation` for the source, restore access and make
sure the source parses, even if the lock lists no keys for it.

When a key has changed since daem last applied it, dropping the key from its
source or removing the declaration does not let apply delete the changed value.
If you want the key gone, save any changes you need, remove only that key from
the host file, and preview apply again. If the declaration still manages other
keys, `unmanage agent-config` would also release their management. To keep managing
the current value, add that value back to the source, run `daem lock`, and
preview apply again.

For a dedicated file that has changed, apply leaves it in place. After removing
the declaration, use `unmanage agent-config` to release management and keep the
file. If you want the file gone, save any changes you need, delete the file, and
preview apply again.

## NFS-Backed Home Or Workspace

Linux amd64 NFSv3 supports ordinary unprivileged single-client use, including
kernel 5.15. Run one writer at a time against the same manifest or destination;
do not rely on daem leases for cross-node mutual exclusion. `daem doctor`
exercises scratch storage publication and artifact access on selected paths,
but cannot certify server durability or concurrent-writer exclusion.

If an NFS-backed operation appears stuck:

1. Confirm no daem process is still using the same manifest or destination on
   any node available to you.
2. If the original operation was interrupted, run `daem recover --dry-run` on
   the same host and manifest, within the same boot and without remounting the
   affected filesystems, before another mutation.
3. A failed NFS rename may already have taken effect. Preserve retained stages,
   journals, and backups if recovery refuses or reports an unknown outcome;
   do not assume nothing changed or delete internal metadata to bypass refusal.
4. Use a single local-filesystem host and workspace for daem mutations when
   cross-node exclusion or crash-durability guarantees are required.

If an earlier concurrent Git-cache bootstrap left markerless `.daem-tmp-*`
residue, preventing new bootstrap collisions does not make that old residue
recoverable. Automatic removal without a published ownership marker remains
unsupported. Preserve the residue and error output for manual analysis; do not
remove internal paths merely because their names look temporary.

See [NFS-Backed Homes](concepts.md#nfs-backed-homes) for the exact boundary.

## Collecting A Diagnostic Report

These commands provide bounded machine-readable evidence without applying
changes:

```bash
daem version --json
daem status --json
daem doctor --json
daem apply --dry-run --json
daem recover --dry-run --json
```

Review paths, source identifiers, and host details before sharing the output.
Secret values are not intended to appear, but local environment information can
still be sensitive.
