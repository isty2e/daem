# Managed output reconciliation

## Purpose

Define when a file, directory or selected configuration contribution is current, can be registered, can change, or must be left alone. [Shared ownership](../shared-ownership/spec.md) determines who can manage it; neither matching content nor this comparison grants authority over another owner's output.

## Requirements

### Requirement: Compare desired output, installed baseline, and live evidence separately

Daem SHALL create a missing desired output when the route is admitted, but refuse an existing unowned destination or contribution by default. `apply --manage-existing` can record a supported exact match after fresh validation. Compare the rendered output, including required metadata for the route, not merely the raw source file or an approximate match. Registration authorizes future managed changes and removal; it does not rewrite matching content. The same apply can still perform other disclosed work, such as correcting a shared document's mode or running an admitted delegate. Import alone acquires no ownership, and adoption neither takes another owner's output nor bypasses drift.

For an already managed path, match current content to the installed baseline before updating or removing an old output. At the same destination, an independently produced exact desired output can be recorded when the route qualifies it; daem does not rewrite the output to establish that match. A move checks the old path against the recorded baseline and requires an absent new destination. Even a new destination matching the desired bytes cannot be adopted as part of the move.

A missing desired path can be recreated. For a copied output shared by consumer targets of one declaration, check the live baseline before dropping any selected consumer; retain the output while another consumer remains. See [qualified absence](#requirement-retire-management-after-confirming-absence) for retirement and [native document lifecycle](../native-document-lifecycle/spec.md) for native move rules.

Report `drifted_output` for a conflicting managed baseline and `unmanaged_output_exists` for an occupied unowned destination without qualified adoption. An apply preview does not offer a content diff as if a blocked plan could write. A status comparison describes observed differences without authorizing a write. No general force, automatic baseline restore, or use of `recover` to rewrite ordinary drift is provided. A hash is evidence, not a backup.

#### Scenario: Matching bytes belong to another manifest

- **WHEN** an existing file matches the locked output but another manifest owns the path
- **THEN** adoption is refused without rewriting either the file or the other owner's claim

#### Scenario: The live file already matches a newly locked output

- **WHEN** a managed file at the same destination exactly matches the newly locked desired output, with the required evidence, but state still records the old output
- **THEN** an admitted apply can record the current baseline without rewriting the file

### Requirement: Retire management after confirming absence

When fresh evidence proves that a removed output is absent at its recorded placement, daem SHALL retire its record without changing host content. Release a claim only when no managed consumer or contribution still uses it. This applies to paths and independently identifiable contributions in shared documents. Unreadable or ambiguous evidence, an unproved namespace, a conflicting claim, or a pending operation does not qualify.

#### Scenario: An instruction file or copied skill has already been deleted

- **WHEN** its declaration is removed and apply confirms absence at the recorded placement
- **THEN** apply retires its record and any applicable claim without touching the path
- **AND** a repeat apply has no retirement work

#### Scenario: One managed contribution is missing from a shared document

- **WHEN** the contribution is no longer declared and daem can independently confirm its absence
- **THEN** apply retires its record without rewriting the document for that retirement
- **AND** the surviving contributions retain their records and any shared claim

#### Scenario: A replacement appears before settlement

- **WHEN** daem observes a replacement at the recorded placement before committing the retirement
- **THEN** apply refuses the retirement without deleting the replacement or releasing ownership

### Requirement: Compare installed content without undoing permission changes

For installed instructions, hook assets, copied skills and dedicated whole files, daem SHALL use installed content, not the current permission bits, for ordinary drift. An update to an existing regular file preserves its current mode where the operating system and the [platform metadata policy](../host-mutation/spec.md#requirement-preserve-supported-metadata-when-changing-file-contents-or-access) admit replacement, even for `0444` when the parent allows it. A permission-only change does not force content rewrite. Shared settings compare selected values; rollback keeps existing file permissions or restores recorded permissions when recreating a file the operation deleted.

Old executable-aware baselines have distinct verification. For a file, compare its same bytes against both possible executable classes. For a skill, try the installed tree's executable bits or the verified source's bits; recovery can use the exact backup's bits. If none proves the recorded baseline, leave the output in place. An original matching tree can be supplied to metadata conversion, or to recovery for an interrupted operation; it is not authorization to substitute bytes for the journal's backup.

#### Scenario: A user has made an instruction file read-only

- **WHEN** its content still matches and replacing it through the parent is admitted
- **THEN** the update keeps its current permissions rather than restoring the source or initial mode

### Requirement: Check shipped skill membership without claiming the extra files

A managed copied skill with recorded membership SHALL be current when its shipped relative paths, kinds, and contents match. Changing or removing a shipped entry is drift even if the next release no longer contains that entry. Extra files, caches and directories are not drift by themselves and are left in place on a no-op. This matching does not establish which code the host loads. A same-name directory at another cataloged discovery path can produce a nonblocking `skill_discovery_duplicate_retained` warning, not an adoption, deletion, or precedence decision.

An ordinary apply replacement, relocation or removal still checks and backs up the whole affected tree. Warn that the old tree will be removed with any extra entries, whether or not any were found; the warning is not an inventory. A tree that cannot safely be captured or revalidated, for example because of an unsupported extra entry or changed contents, can block that change even when the shipped subset was sufficient for a no-op. An update preserves the [current permissions of entries shipped at the same path and kind](../skills/spec.md#requirement-preserve-permissions-for-copied-skill-entries-that-persist); do not inherit the mode of a local extra that becomes newly shipped. On interrupted replacement, restore removed extras as well as shipped content; keep current permissions for matching path/kind members shipped on both sides, and use the recorded prior modes for the rest. Successful update and retirement are not an archive.

An older hash-only skill record can match the complete tree or use a path list from verified locked supply. For an installed-content digest, the live projection at those paths must reproduce the recorded digest. This can work even after relocking if the paths and kinds did not change. For an older source digest, the locked supply must itself match that digest and the projected installed content must match the verified release. Without usable membership or a successful whole-tree match, leave the directory in place; [baseline conversion](../metadata-migration/spec.md) can record the original membership even after removing a declaration. Read-only observation and no-op apply do not rewrite the old record. A newly recorded installation or verified conversion saves shipped membership for later checks without the original source.

#### Scenario: A cache is added and the skill has not changed

- **WHEN** the recorded shipped content still matches and an extra cache is present
- **THEN** that cache does not dirty the skill and ordinary no-op apply does not remove it

#### Scenario: The next release removes a locally modified shipped file

- **WHEN** the last installed membership still includes the changed file
- **THEN** the desired release's omission does not prove the old tree safe to replace

#### Scenario: The authenticated path list proves an older baseline

- **WHEN** a hash-only installed-content record is verified against the live paths and kinds supplied by the locked release, despite extra entries
- **THEN** the old baseline can qualify without a whole-tree match; no-op observation does not rewrite the statefile

### Requirement: Keep recorded Codex outputs at their qualified location

Daem SHALL keep global Codex outputs at their qualified location. A change to ordinary instructions, MCP or hooks records their shared home in State until the last output retires. Legacy records use the historical default and need matching physical claims. Reads and no-ops do not write a home. Qualify aliases to the same place. Report both locations when they differ; a claim at the selected home does not permit moving, duplicating, deleting or rebinding the original output.

#### Scenario: A new home would place an instruction in another directory

- **WHEN** an established managed Codex instruction resolves to a different physical destination under the current home selection
- **THEN** daem reports the recorded and selected locations and alters neither

#### Scenario: The selected address belongs to a different output of this workspace

- **WHEN** the new home would use a claim from another output, even one with identical content
- **THEN** the selected plan cannot change that output or the recorded Codex placement

### Requirement: Replace only a selected owned output at its current placement

A selected replacement SHALL restore the current locked desired result only for an expressly selected, still-declared, directly managed output at its qualified recorded placement. Resolve its complete physical consumer set, subject and effects before accepting consent. Never substitute ordinary apply, take ownership from another workspace, follow a move, delete an omitted declaration or run a delegated host operation.

#### Scenario: Discard one local edit with unrelated pending work

- **WHEN** the operator selects an owned instruction file that has been edited locally while an unrelated configuration update is pending
- **THEN** replacement can restore the file and its selected management state without executing, settling or recording the configuration update

#### Scenario: One declaration has multiple target placements

- **WHEN** one of the selected placements is not qualified
- **THEN** refuse the entire write; a fresh preview with an explicit target can narrow the selection, but must still disclose every consumer sharing a physical output

#### Scenario: A changed copied skill has a local cache

- **WHEN** a tree write would discard a nonshipped file or directory, absorb one as newly shipped (including an existing directory at a newly shipped directory path), or cannot establish that no such extra would be affected
- **THEN** refuse before mutation; revalidate affected member paths and topology, not unrelated extra contents. A disjoint cache survives forward replacement and rollback and need not remain unchanged after preview

#### Scenario: Local files beside shipped members survive repair

- **WHEN** a shipped file was edited and a disjoint nonshipped note or cache exists or changes after consent
- **THEN** restore only affected shipped members, with no root swap, backup, copy or reset of the extra. A new collision with a selected member is a reason to refuse, not an invitation to take over the path

#### Scenario: A shared entry cannot be identified

- **WHEN** the recorded handler is not present exactly and any host entry, including a single remaining candidate, could be its edited form
- **THEN** refuse without guessing, duplicating the handler, or rewriting the hooks container. If the recorded handler is uniquely identifiable instead, patch only that handler in the fresh document and preserve peer handlers and order in both execution and compensation

### Requirement: Bind replacement to the actual displacement

Replacement SHALL require fresh consent for the selected effect and revalidate the underlying facts, not rendered labels or masked values. Maintain the existing permission, source-overlap, ownership and recovery rules. Before commit the supported rollback restores the actual displaced content; after commit recovery finalizes without replay. A successful replacement does not retain a backup for later undo.

#### Scenario: Host content changes after the preview

- **WHEN** the selected current contents or physical placement no longer match the approved plan
- **THEN** refuse the stale request; an unrelated shared key edit is preserved rather than treated as consent to restore the whole document

#### Scenario: A replacement preview follows a masked diagnostic

- **WHEN** an operator previews replacing an instruction file containing a recognized credential or a structured item with a sensitive leaf
- **THEN** human preview follows the diagnostic's withholding and masking rules, shared with executable managed-file apply diffs; new replacement JSON reports the effect and fingerprint without file bodies or raw values. Existing native-key JSON keeps its documented bounded, masked value fields

#### Scenario: A hook references a missing or unverified asset

- **WHEN** a selected hook preview assesses its configuration binding
- **THEN** report each referenced asset's status or uncertainty and separate selection; do not fix, invoke, or certify the script as part of the binding

#### Scenario: Recovery encounters a third value

- **WHEN** a journaled selected replacement is interrupted and a selected host value is neither its pre-write nor its expected post-write value
- **THEN** do not overwrite the intervening edit under rollback authority

### Requirement: Select a declaration without borrowing its other effects

Explicit replacement SHALL select one literal named declaration (or a locked skill child) and qualify its selected placements. Target narrowing does not hide shared consumers. Address separately declared hook assets independently of their referencing hooks. For a direct MCP configuration binding, respect its publication prerequisites; exclude provider installation, delegated commands and changes to unrelated outputs.

#### Scenario: Several hooks reference the same asset

- **WHEN** replacing an owned asset would affect hooks across targets
- **THEN** the asset preview identifies those consumers without rewriting any hook binding; replacing a hook instead cannot write the asset

#### Scenario: A selected MCP binding has a separate host action

- **WHEN** the configuration can be published independently at its admitted placement
- **THEN** a binding replacement may update that configuration only, reports that independent actions are not executed, and does not record them as completed
