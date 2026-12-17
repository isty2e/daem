# Manifest authoring

## Purpose

Define declaration-side commands and their results. Applying a declaration, removing a host resource, and releasing ownership are different operations, even when they start from the same name. The [authoring workflow](../../../internal/workflow/authoring) and [presenter](../../../internal/cli/present/authoring_json.go) implement edits and result shapes.

## Requirements

### Requirement: Initialize only the selected manifest

`init` SHALL create a minimal manifest by default or preview it with `--dry-run`. An existing file requires `--force` and a revalidated regular referent. Its old contents need not parse; a selected symlink is preserved. No lock, managed state, recovery journal, cache, or host output is initialized. Human output reports the action and next step, with the starter content available in verbose; init JSON includes the selected destination and content.

#### Scenario: Force initialization through an existing manifest symlink

- **WHEN** the selected manifest links to a regular file that contains invalid TOML
- **THEN** `init --force` may recreate the starter in the referent without removing the link or applying host changes

### Requirement: Build the prospective declaration and lock together

`add` and `remove` SHALL validate the prospective manifest and lock before changing either. The write is transactional. Regeneration preserves compatible version choices from the selected lock using the same rules as `lock`. Preview makes no persistent declaration, lock, cache or host change. A repeated matching add retains declaration bytes, including fields not settable by the CLI, but still validates all sources and can create or refresh the lock. A different source, identity or setting does not overwrite the old declaration. An explicit target set can gain a target where supported; an inherited set is not broadened by add.

A write may settle a pending transaction before preparing its edit, within that command's admitted declaration write scope. It prepares the newly requested edit against the settled files. Reissuing the previous command requests that edit again; matching its arguments is not how recovery identifies the files. To settle without requesting an edit, use [declaration-only recovery](../interrupted-operations/spec.md#requirement-settle-a-declaration-pair-without-replaying-the-edit).

`remove` takes an actual declaration key, including a skill's `id` if present. Omitted target/scope selects one unambiguous resource; explicit selectors narrow or assert matching placement, not authoring defaults. An unmatched or repeated removal fails. Removal of the last target drops the declaration. A partial-target removal from one member of a multi-member group fails; split the declaration on purpose rather than changing other members. Agent-config removal selects a complete declaration even if its original source is gone; remaining sources still have to resolve.

#### Scenario: The declaration is unchanged but the lock is stale

- **WHEN** a matching add runs and the unchanged declaration's current source no longer meets prospective validation
- **THEN** the command refuses rather than reporting an unconditional no-op or replacing either file

### Requirement: Respect each authoring leaf's selected syntax

An authoring command SHALL edit only forms supported by its leaf parser. Instructions allow local and Git file sources, including admitted repo shorthand with explicit ref; S3 instruction authors edit the manifest. Do not combine an embedded Git path with `--path`. Skill add can use a Git root; group add takes exact `--member` names, not selectors. Its membership identity is the set rather than the input ordering. It cannot split overlapping groups, regroup existing direct skills, or assign custom IDs to skills. Hook add takes one opaque command and a positive whole-second duration when specified; target override fields stay in TOML.

Agent-config add selects one target, one scope, and `--config-path` under the host root with a prepared independent local, Git, or S3 file source. A CLI-relative source operand resolves from cwd; project sources under the manifest can be stored relatively and global local sources absolutely. `--path` selects a Git source member, not a host destination. Leading-option IDs can follow `--` where the leaf admits it. Inline arrays can be added to or removed from where that leaf supports safe editing; this is not automatic permission for every other edit surface.

MCP add takes a portable command, ordered `--arg` values and supported `--env-from CHILD=SOURCE` names. The CLI requires uppercase ASCII source-variable names (`[A-Z_][A-Z0-9_]*`) without changing case or looking up values; this is not a manifest/import restriction or a secret detector. Repeating add compares the whole environment map independent of flag order rather than merging it. Binding and name-shape errors omit submitted values; admissible names in later diagnostics and literal argv/path data have their own disclosure rules. Pi add writes the server without a `backend` field. Neither add nor remove edits a Pi package declaration.

#### Scenario: Re-add an MCP server with one mapping omitted

- **WHEN** the existing declaration requires two environment mappings and the new request supplies one
- **THEN** add reports a mismatch rather than deleting or merging the missing mapping

#### Scenario: Add the first or another Pi server

- **WHEN** an operator adds a Pi server with or without an existing Pi server or package
- **THEN** preview and write select just the requested binding without querying Pi, choosing a reader or creating an extension. Any paired lock update follows the ordinary authoring rules

#### Scenario: Exclude a Pi name from an older installation

- **WHEN** a recipe for `my.demo` has no `backend` and `unmanage mcp-server my.demo --target pi --scope project` would exclude its Pi binding
- **THEN** allow the exclusion under the ordinary policy rules even if the name cannot enter a current Pi lock. Keep the recipe and any separate Codex binding intact. A manual exclusion has the same effect on the active set
- **AND** check the proposed active Pi names before adding or restoring a binding. Refuse invalid names and namespace collisions without a partial edit, including `add` without a lock

### Requirement: Import supported live evidence without adopting it

Ordinary `import` SHALL require at least one target and select only modeled instruction, skill, hook, standalone MCP or source-exact extension evidence. It writes declaration and copied sources, not lock, state, host outputs, claims, cache or an apply journal. `--source-dir` controls the source destination, not the discovery root. The default is beside the manifest under its basename with `.d`; relative destinations stay within the workspace and cannot overlap its manifest or management metadata. Non-merge import requires absence; merge requires an existing valid manifest before discovery. An active apply interruption blocks both preview and write before discovery.

Conflicts refuse publication; unsupported or lossy observations are skipped with a typed reason rather than imported approximately. Exact extension declarations preserve matching IDs and relative order, and reject conflicting IDs, duplicate host-load identities, and contradictory native/manifest order. Inspection does not claim the host resource; a later exact `apply --manage-existing` is a separate decision following a lock.

#### Scenario: Merge would encounter a conflicting live extension placement

- **WHEN** selected host and existing declaration evidence disagree on exact identity or contradict order
- **THEN** import does not alter the manifest or host to force them to match

### Requirement: Revalidate import evidence within bounded discovery

Import SHALL use stable regular instruction files (up to 128 MiB) and hook/MCP documents (up to 4 MiB in the admitted codecs). Instruction import follows parent directories, not a final link. Hook JSON uses one UTF-8 value, unique keys and at most 64 levels. A refused file does not yield a partial resource. A skill may resolve its admitted top-level link but rejects nested link entries and needs a regular `SKILL.md`.

Skill import admits at most 100,000 entries, 64 descendant directory levels and 4 GiB of regular-file bytes per tree. Root-listing totals are 100,000 names and 32 MiB of name bytes, up to 4,096 bytes per name. Source identity and final freshness each have separate aggregate limits of 400,000 entries and 16 GiB; they do not widen per-tree limits. Listed names still count when a later check rejects a tree. Shared roots/routes can reuse work, but contributors, aliases, retained inventories and exact selected identities remain freshness evidence through publication, including merge no-ops. Representative bytes do not replace identity checks on other contributing routes. Unexpected changes to those retained facts invalidate the import.

Discovery does not promise continued absence or ineligibility of a root or child excluded in that pass. An exclusion grants no publication authority. A later run can reconsider it; this does not waive freshness of imported, merge-relevant or observed root/alias evidence. See the [import checks](../../../internal/workflow/adopt) and [supported input guidance](../../../docs/cli.md#import).

#### Scenario: A merged skill had two contributing routes

- **WHEN** import chooses bytes from one route and the other route changes before publication
- **THEN** the unchanged relationship of the first route is not enough to publish a merged declaration

### Requirement: Distinguish removal from host-preserving management release

`unmanage <kind> <id>…` SHALL add [exclusions](../manifest/spec.md#requirement-declare-the-desired-management-state). `manage <kind> <id>…` clears them for supplied units. Require literal IDs of one kind and a single ID with `--key`. Follow the [lock rules](../lockfile/spec.md). Keep recipes, sources, installations, local management and claims intact. Neither command invokes a host provider. `remove` edits the recipe.

#### Scenario: Drop key ownership while leaving drifted settings in place

- **WHEN** a native value has changed outside daem and the user excludes its key with `unmanage`
- **THEN** the edit leaves the value and claim untouched; a separate [approved release](../effect-commands/spec.md#requirement-limit-a-local-handoff-to-the-requested-direction) can give up the claim without replacing the value

#### Scenario: Stop managing an extension in one workspace first

- **WHEN** two workspaces manage an extension and a user runs `unmanage extension docs` on their shared declaration
- **THEN** the recipe remains and neither workspace has released its claim
- **AND** approving `release extension docs` in one workspace relinquishes only its own management and leaves the host relation in place

#### Scenario: Stop requesting management of a Pi package while retaining its server settings

- **WHEN** an exclusion removes `pi-mcp-adapter` from active extension requests while Pi MCP entries remain requested
- **THEN** the edit needs no alternative package with or without a lock. Apply the ordinary lock rules, keep server declarations unchanged and leave local claims untouched
- **AND** the same [independence](../carrier-lifecycle/spec.md#scenario-release-a-pi-package-after-a-manual-exclusion) holds when a manual edit precedes a local release
- **AND** if an earlier Adapter lock would retain a dangling reference, leave that lock unchanged and direct the operator to relock. A standalone release can still qualify without a current lock; ordinary apply cannot use the old server plan

#### Scenario: A group member has two distinct placements

- **WHEN** a skill is installed independently at two placements, whether from a group or a direct recipe, and the user excludes only one
- **THEN** a later apply can release that installation while the other placement and other skills remain managed

#### Scenario: Cancel an exclusion before applying it

- **WHEN** `unmanage instruction project` is followed by `manage instruction project` before this workspace applies the exclusion
- **THEN** the successful policy edits restore the active lock projection and the original management continues without adoption
- **AND** a workspace that already released its copy must qualify for entry again

#### Scenario: An unsafe edit would change an unrelated declaration

- **WHEN** daem cannot safely edit the selected exclusions or validate the prospective declaration
- **THEN** it refuses before changing the manifest or lock

### Requirement: Report declaration-side results without implying host effects

The manifest-authoring JSON family SHALL keep operation, mode, selected destinations, resource and change counts, and separate lock, management and host facts. For policy edits, distinguish proposed, written and unchanged policy. Do not report a transfer or infer claim absence. The [presenter](../../../internal/cli/present/authoring_json.go) owns the fields and the [CLI protocol](../cli-protocol/spec.md#requirement-decode-a-complete-result-by-its-independent-family-version) lists the version.

#### Scenario: An exclusion is previewed or written

- **WHEN** a user invokes `manage` or `unmanage` with `--dry-run` for preview or without it for the default write
- **THEN** human and JSON results identify the units, any lock change or need to relock, and the separate handoff or reconciliation step; preview writes nothing
- **AND** neither command accepts `--yes` or claims knowledge of ambient consumers or completion of a local handoff

#### Scenario: The policy edit excludes one target at a shared destination

- **WHEN** a user excludes Pi from a skill whose recipe still places Codex and Pi at the same tree
- **THEN** preview and write identify both targets and explain that daem can still create, explicitly adopt or update that tree for Codex
- **AND** the edit neither excludes Codex nor promises independent control of what Pi reads

#### Scenario: A declaration remains unchanged while a lock is written

- **WHEN** an already satisfied add still needs to refresh the adjacent lockfile
- **THEN** the result can have zero declaration changes and a `written` lock outcome at the same time
- **AND** a matched unchanged add reports one resource, zero declaration changes, `changes: []` and an `unchanged` reference rather than a duplicate warning
- **AND** a matched Pi server does not generate an extra change to add or repair a package

#### Scenario: Report import decisions without losing actionable details

- **WHEN** import reports skips or merge decisions
- **THEN** each admitted skip includes a typed reason, target/scope, optional bounded detail and an action hint when action is required; an unknown or untyped reason cannot hide a potentially actionable row
- **AND** human output compacts benign skips but keeps actionable guidance; verbose and JSON retain detailed rows
- **AND** projection-specific merge rows include the subject and resource reference; disclose an exact extension source only when its grammar proves it public, otherwise redact it deterministically
- **AND** an import conflict can be an ordinary error result; misuse uses the common family

#### Scenario: Import diagnostics reach a limit or a producer fails

- **WHEN** import collects diagnostics for one pass
- **THEN** admit at most 4,096 skip rows and 256 KiB of aggregate diagnostic data; replace individual details over 4,096 bytes with whole-value digests and counts
- **AND** discard rows from a failed producer; aggregate budget exhaustion returns a common failure with a bounded explanation rather than a partial plan or write

### Requirement: Keep reactivation distinct from taking ownership

`add` and `import` SHALL preserve explicit exclusions. Neither adding a recipe, clearing an exclusion nor generating a lock acquires local management. After an actual release, apply the [entry rules](../managed-output/spec.md#requirement-qualify-management-entry-from-current-authority) afresh.

#### Scenario: A user imports the file after editing it by hand

- **WHEN** a supported import supplies a new recipe for a released instruction while the manifest still excludes it
- **THEN** the instruction stays unmanaged and the import neither claims nor rewrites it
- **AND** even after the user clears the exclusion and locks the recipe, taking over the existing file requires eligible adoption

### Requirement: Edit only the selected exclusions

Policy commands SHALL resolve exact units from portable selectors and qualified recipe evidence. Use `--scope`, `--target` and eligible `--key` selectors to narrow the unit. Refuse ambiguity. Preserve unrelated exclusions even in grouped rows. Repeating an edit preserves the declaration. `manage` must not lift a broader policy or turn exclusion into omission. Without an editable manifest, neither command can substitute a local operation.

#### Scenario: A recipe was removed by hand

- **WHEN** the user explicitly identifies a valid unit including its scope and applicable targets, but no recipe supplies it
- **THEN** `unmanage` can exclude it without consulting installed outputs or requiring its old source
- **AND** `manage` refuses to lift that protection until a recipe supplies the selection

#### Scenario: A key and its whole configuration are excluded

- **WHEN** a user requests `manage agent-config preferences --key /model` while the whole configuration is excluded
- **THEN** daem refuses without changing either exclusion
- **AND** clearing only the whole exclusion instead leaves the separate `/model` exclusion intact

#### Scenario: One placement occurs in more than one row

- **WHEN** a user re-enables one supplied skill for Codex and the exclusion occurs both alone and in a row shared with other skills and targets
- **THEN** `manage` removes both occurrences for that placement, preserving every other resource and target pair

### Requirement: Author a grouped handoff as exact individual states

A batch skill policy edit SHALL name individual skills. Resolve group members using `names` or a qualified locked expansion. Apply the same edits as individual requests, without changing the recipe or inferring membership from installed paths. Preview identifies the members and warns that the recipe can supply new ones. Stopping supply also requires changing the recipe. Refuse an unprovable batch before editing.

#### Scenario: A locked member was never installed on this workspace

- **WHEN** `unmanage skill oracle lint` names both members of the group but only `oracle` was installed here
- **THEN** the exclusions include that member, and the edit leaves all local management unchanged
