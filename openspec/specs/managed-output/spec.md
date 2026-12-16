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

Actual replacement, relocation or removal still checks and backs up the whole affected tree. Warn that the old tree will be removed with any extra entries, whether or not any were found; the warning is not an inventory. A tree that cannot safely be captured or revalidated, for example because of an unsupported extra entry or changed contents, can block that change even when the shipped subset was sufficient for a no-op. An update preserves the [current permissions of entries shipped at the same path and kind](../skills/spec.md#requirement-preserve-permissions-for-copied-skill-entries-that-persist); do not inherit the mode of a local extra that becomes newly shipped. On interrupted replacement, restore removed extras as well as shipped content; keep current permissions for matching path/kind members shipped on both sides, and use the recorded prior modes for the rest. Successful update and retirement are not an archive.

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

### Requirement: Resolve shared uses before changing an indivisible output

For each instruction file or copied skill tree, ordinary apply SHALL propose the unselected and deferred recorded uses plus selected active uses requesting that output. An excluded peer does not prevent creation, explicit adoption or a qualified update for an active use. Apply the [entry checks](#requirement-qualify-management-entry-from-current-authority) afresh after release. Preserve unselected uses in place. Never delete an output still requested or retained.

#### Scenario: The last recorded target leaves before its successor has applied

- **WHEN** the user applied a shared `AGENTS.md` only for Codex, then removed Codex from the recipe, kept Pi and ran `apply --target codex`
- **THEN** daem reports that the transition needs both targets and leaves the file and its management intact
- **AND** if the file matches its baseline and the current recipe, applying both targets records Pi in place of Codex without deleting or recreating the file

#### Scenario: Pi leaves and Codex still needs the shared file

- **WHEN** Codex and Pi share a managed `AGENTS.md`, the user excludes Pi, and a newer locked version is ready for Codex
- **THEN** ordinary `apply --target pi` can drop Pi’s use without changing the file or releasing it
- **AND** an approved `apply --target codex` can update the file before or after that departure, without changing Pi’s membership

#### Scenario: Create or adopt a shared skill for the active target

- **WHEN** a recipe places a skill at the same project path for Codex and Pi, only Pi is excluded and this workspace has no management of the tree
- **THEN** an approved ordinary apply for Codex can create the tree at a qualified vacant destination
- **AND** taking over an existing unowned tree requires `adopt` for Codex and an eligible whole-tree match, including after an earlier release
- **AND** either operation records only Codex and leaves Pi excluded

#### Scenario: The excluded use was never recorded here

- **WHEN** only Codex managed the project instruction, Codex is now omitted, and the manifest excludes Pi while its recipe still points to that same `AGENTS.md`
- **THEN** an approved full apply releases the qualified old management and preserves the file, as it would if both uses had been recorded
- **AND** selecting only Pi cannot release Codex, and selecting only Codex cannot ignore Pi’s exclusion and delete the file

### Requirement: Keep one baseline while the same installation stays managed

While the same owner continues to manage the same instruction or copied skill at the same qualified placement and destination, daem SHALL use one installed baseline. Adding, dropping or replacing consumers is ordinary reconciliation. Apply the existing live checks for membership changes. An update for a selected active use advances the shared baseline without enrolling, relocating or dropping an unselected user.

#### Scenario: Pi joins a file already managed for Codex

- **WHEN** both request the same project instruction and only Codex is recorded at the matching file
- **THEN** ordinary apply for Pi records Pi beside Codex without adoption consent, a new claim or a file write
- **AND** after a later approved shared update for Codex, Pi compares against the updated baseline

#### Scenario: The resource changes at the same address

- **WHEN** a different instruction ID requests the file while its old management still belongs to the previous resource
- **THEN** matching bytes and `--manage-existing` do not permit a change of identity or a takeover

### Requirement: Follow the same use across changes of destination

Daem SHALL qualify both ends of a selected instruction or copied skill move, even when the other consumers differ. Check departure against the old baseline or qualify retirement of an absent output. Join a destination only if this workspace already manages it for the same resource. Otherwise require vacancy. Keep one installation per resource and admitted placement. A scope change does not transfer an exclusion or ownership between scopes.

#### Scenario: A split would adopt an occupied file

- **WHEN** Antigravity CLI moves out of a shared `AGENTS.md` to an unowned `GEMINI.md` that already matches
- **THEN** even `--manage-existing` cannot adopt the destination as part of the move or drop the old use

#### Scenario: A merge joins an existing managed destination

- **WHEN** Antigravity CLI moves from `GEMINI.md` to the same instruction’s managed Codex destination `AGENTS.md`, both files match their baselines and no other use needs `GEMINI.md`
- **THEN** approved ordinary apply for Antigravity CLI can join and update `AGENTS.md` for both users and retire `GEMINI.md` without adoption

#### Scenario: A shared skill keeps its ID but changes install name

- **WHEN** Codex and Pi are both recorded at `.agents/skills/oracle` and the same `skill/oracle` now installs as `.agents/skills/review`
- **THEN** selecting only Codex cannot move the shared installation, leave a second installation at that placement or change Pi’s recorded path
- **AND** if only Codex was recorded before the rename, an approved, qualified Codex move can proceed without enrolling Pi

### Requirement: Decide the last use of a shared output

When no active use needs a managed instruction or copied skill here, daem SHALL assess the resource in this scope. Release if an excluded recipe covers this exact installation or all recorded uses here are excluded. Otherwise hold if any recorded use here is excluded or an excluded target without a recipe could install here. Report the conflict, keeping the output and records together. Only remaining cases qualify for removal checks. Never detach a subset first.

#### Scenario: A workspace skipped an intermediate change

- **WHEN** Codex and Pi are recorded at `AGENTS.md`, the instruction recipe is gone and only Pi is excluded
- **THEN** full apply reports the conflict and keeps the file and both records
- **AND** selecting just Codex or just Pi cannot detach that use to change the next decision
- **AND** excluding both targets allows a qualified handoff of the whole installation

#### Scenario: Only the excluded use remains on record

- **WHEN** a workspace dropped Codex while Pi was active, then received a declaration with no instruction recipe and only Pi excluded
- **THEN** a qualified release keeps the file and ends management because Pi is the sole recorded use

#### Scenario: A move would vacate a protected address

- **WHEN** an instruction would move from `AGENTS.md` to `GEMINI.md` and Pi is excluded without a recipe or record
- **THEN** a hold on `AGENTS.md` blocks both ends, just as it blocks deleting the file
- **AND** a skill rename that vacates a held directory is blocked even if reported as an update
- **AND** if an active use remains at the old address, that use can still request an ordinary in-place update

### Requirement: Relinquish own management without removing the output

Relinquishing management SHALL change only selected own authority, never the installed result. Keep claims and bindings needed by surviving members. For a shared instruction or copied skill, require all recorded departures and the exclusion authorizing [release](#requirement-decide-the-last-use-of-a-shared-output) in the selection. No partial handoff. Neither matching bytes nor a lock row grants authority.

#### Scenario: A surviving consumer is outside the release selection

- **WHEN** two targets share an indivisible managed file and one remains managed or outside the selected work
- **THEN** daem does not commit a partial handoff or delete the shared file

#### Scenario: An excluded use changed its destination before this workspace applied

- **WHEN** Antigravity CLI is still recorded at `AGENTS.md` but its excluded recipe now points to `GEMINI.md`
- **THEN** with only Antigravity CLI recorded and nobody requesting `AGENTS.md`, release the old file without installing `GEMINI.md`
- **AND** with omitted Codex also recorded there, hold the file and both records instead
- **AND** ordinary apply can drop the old association after checking the baseline only if another target still requests `AGENTS.md` and will be recorded there after apply

#### Scenario: A removed recipe leaves no placement for an exclusion

- **WHEN** the recipe for a project instruction has been removed, Pi has no recorded use, and only Pi is excluded
- **THEN** if `AGENTS.md` is present and recorded only for Codex, daem reports the conflict and keeps the file and its management
- **AND** Pi’s ability to discover `CLAUDE.md` cannot prevent ordinary retirement of that separate file
- **AND** [proved absence](#requirement-retire-management-after-confirming-absence) still permits qualified record-only retirement

#### Scenario: Release one contribution in a shared document

- **WHEN** the selected contribution can be independently managed
- **THEN** the contribution and document are left intact, and the management, claims and bindings needed by surviving members stay in effect

### Requirement: Retain an installation used by a released dependent

When a consumer leaves management, daem SHALL preserve each managed installation that it still uses and that would otherwise retire with its users. With no survivor, return the installation too. Otherwise leave it in place when this period of management ends. Do not transfer this duty to a replacement or new takeover. A dependency with its own installation request keeps its own management. Do not infer arbitrary host dependents.

#### Scenario: The user takes back the dependency itself

- **WHEN** the user selects a separately releasable installation and satisfies its own exclusion, active-request and authority rules
- **THEN** give it back once, including when a dependent is also being released. Do not erase evidence on any remaining consumer. [A script](../hooks/spec.md#scenario-release-just-the-asset) can leave management while a handler still names its address. A surviving reference conveys no right to recreate the file
- **AND** this does not split a shared instruction, a skill installation or a whole-document claim

#### Scenario: A remaining managed consumer moves to a replacement

- **WHEN** the installed dependency was shared with a consumer released earlier and the last managed consumer switches to a new installation
- **THEN** the old installation stays in place without an own management claim, and only the new installation is managed for the remaining consumer

### Requirement: Qualify management entry from current authority

Daem SHALL decide entry for the same unit and placement it can release. When management has ended, apply the [ordinary entry checks](#requirement-compare-desired-output-installed-baseline-and-live-evidence-separately) afresh. A recipe, a prior release, equal contents or a sibling claim cannot restore permission. Unknown, foreign or unsettled authority is not vacancy. Existing route limits on adoption and moves still apply.

#### Scenario: An excluded peer could use the same installation

- **WHEN** daem considers an existing unowned instruction or copied skill
- **THEN** daem SHALL require [explicit adoption](../effect-commands/spec.md#requirement-use-explicit-consent-for-the-selected-operation) if a peer’s exclusion covers the same installation or the excluded peer has no recipe and could install the resource here in this scope
- **AND** a recipe that places the peer elsewhere does not restrict entry here

#### Scenario: An excluded target can install at either location

- **WHEN** Codex requests a matching unowned `AGENTS.md` and the same project instruction excludes Antigravity CLI without specifying a recipe for it
- **THEN** `apply --manage-existing` cannot adopt the file because Antigravity CLI could install there
- **AND** if its excluded recipe instead identifies `GEMINI.md`, ordinary adoption of `AGENTS.md` can proceed under the usual checks

#### Scenario: Two workspaces end with the same recipe and matching file

- **WHEN** both initially managed their own `AGENTS.md`, only one applied an intervening exclusion, and both now select the same active recipe and current lock with no exclusions
- **THEN** the workspace that skipped the exclusion continues with its own baseline
- **AND** the workspace that released its copy needs fresh adoption consent through `adopt` or ordinary `apply --manage-existing`; a matching file alone is insufficient

#### Scenario: Exact adoption followed by release

- **WHEN** a workspace adopts an eligible unowned file and then releases it without any intervening edit or change of owner
- **THEN** the same file remains, and the workspace again has neither management of it nor a claim acquired for it
- **AND** subsequent omission cannot delete it on the strength of the former adoption

#### Scenario: A workspace skips the release before the recipe disappears

- **WHEN** both the recipe and its exclusion are now gone, but this workspace never applied the exclusion
- **THEN** its still-managed installation is subject to ordinary retirement checks, including possible removal
- **AND** a workspace that already released its copy leaves that copy alone

#### Scenario: A user edits the file before handing it back to daem

- **WHEN** an instruction differs from the recipe, is explicitly released, and is later requested again with the same recipe
- **THEN** release keeps the edit and later apply refuses to take over the differing file even with `--manage-existing`

#### Scenario: A released file is no longer present

- **WHEN** the user deletes a released file while all uses are excluded and later reactivates one use
- **THEN** it stays absent until an active use requests it; ordinary apply can then create it after approval and the usual checks, never by adopting old contents
