# Inspection commands

## Purpose

Define which facts a query returns and what its result means. A declared item, a known location, a current managed output, and a live runtime result are different observations. The [CLI presenters](../../../internal/cli/present) implement exact fields and rendering.

## Requirements

### Requirement: Report executable identity offline

`version` SHALL report embedded identity without selecting a workspace, checking the running platform, resolving sources or launching a host CLI. It exposes the module version, full revision, revision time, VCS, source state, Go toolchain and build OS/architecture as applicable to the result. Missing facts remain unknown; a pseudo-version is not promoted to a release. Revision time is source provenance, not build time. Embedded identity does not prove verification, trusted publication or checksum validity.

#### Scenario: Run a development build without a manifest

- **WHEN** `daem version --json` runs outside a workspace
- **THEN** it reports the executable's available build facts rather than requiring an installed project or official release tag

### Requirement: Compare lock identities without confusing them with effects

`lock`, `update` and `outdated` SHALL report comparable identity changes using their shared [lock-comparison family](../../../internal/cli/present/lock_json.go). Distinguish `comparable` from `missing` (an empty comparison baseline), `legacy` and `damaged` (new counts without comparison; comparison members are `null`). `outdated` and `update --dry-run` compare the same selected upstream candidates, including revision changes without active outputs. Report changes to recorded group revisions in `skill_listing_changes`, with the declaration fingerprint and both revisions. A new format alone does not change `has_changes`. Both need a comparable lock, including valid schema 6, and use disposable caches. Use `lock --dry-run` for working edits. Each preview follows the [local file-set admission rule](../interrupted-operations/spec.md#requirement-keep-declaration-transactions-and-journal-authority-separate). `--check` fails if the new exact identities would change. An old or damaged file's replacement is admitted only by the [lockfile rules](../lockfile/spec.md).

Identify named resource and placement without inventing a primary target for shared consumers or a target for exact source-only facts. Reasons distinguish exact source ID, resolved ref, content kind and hash in order, use broader exact Supply change when a facet cannot be decomposed, and retain separate derivation, environment, provider and other named contract changes.

Default human `lock`, `lock --dry-run`, `update`, `update --dry-run` and `outdated` SHALL use the same change list for the same comparable delta. The list uses labeled changes and before/after values where both values can be safely shown; otherwise it identifies the changed fact without exposing those values. `--verbose` keeps the detailed reason list. `--check` does not select a different human list.

In this default list, a changed entry SHALL report a change to its exact Supply without a duplicate derivation reason when the recorded derivation on each side is a direct resolution of that side's exact Supply. Omit the duplicate only when the entry displays the corresponding Supply change. Retain the separate derivation reason for other derivation changes.

For a matched agent configuration resource entry with a recorded destination in both snapshots, human output SHALL name a change to that destination path alongside any other named changes. This applies to whole-document and key ownership without disclosing the old or new path in the reason. A changed entry with no named reason still receives a general locked-contract reason.

Report changed order classes without sorting their members by declaration name. Default human output omits unchanged details; verbose adds bounded safely disclosed evidence. Grammar-proven public carrier identities can remain literal; local or opaque ones are deterministically redacted with their marker. An exact mode of zero is not omission. No comparison result promises a host write or predicts one solely from a changed source hash.

#### Scenario: A readable schema 6 lock has no source change

- **WHEN** `outdated --check` compares a valid old snapshot against the same exact facts
- **THEN** the old readable wire version alone is not an outdated source; with no exact identity change, the check exits 0 without writing the lock

#### Scenario: An agent configuration destination changes independently of its source

- **WHEN** two comparable snapshots contain the resource entry for the same agent configuration declaration but record different destination paths
- **THEN** the default and verbose human summaries of `lock` and its preview name the path change on that entry, whether or not the source also changed
- **AND** any named source changes remain visible, without implying that any host file has moved or been written

#### Scenario: An agent configuration setting changes at the same destination

- **WHEN** a comparable lock has an agent configuration entry whose syntax declaration changes without changing its destination path
- **THEN** the comparison does not report a destination path change, and if there is no named reason for the entry's change, the general locked-contract reason remains

#### Scenario: Direct resolution repeats a source revision change

- **WHEN** `lock`, `update` or `outdated` compares a matched entry with a changed resolved source revision and both derivations directly record their corresponding exact Supply
- **THEN** the default summary names the revision change once instead of adding a separate derivation reason
- **AND** the detailed reason list still reports both changes

#### Scenario: An instruction source gains an executable bit

- **WHEN** the original source gains an executable bit and the instruction still requires a non-executable output
- **THEN** the default summary keeps the derivation reason for the new file-mode transform alongside the source change, without implying a host-file update

### Requirement: Distinguish recorded lock changes from agent changes

Default human lock output SHALL identify its result as a lockfile change before listing it. The default comparison list distinguishes whole-resource additions and removals from changes to the placements of a resource that remains locked. Changed facts, distinct placements, all affected consumers, and the scope of each realized or scoped file-use entry remain identifiable without implying that any agent was changed. A target set change describes coverage before and after; a removed placement alone does not imply that a target lost coverage.

#### Scenario: One skill is removed and another loses one consumer

- **WHEN** a successful lock compares a removed skill with another skill that retains locked coverage for a different agent
- **THEN** the removed resource and the dropped placement appear as different changes, and the output says before the list that no changes were applied to agents

#### Scenario: A removed resource has a scoped file source

- **WHEN** a successful lock removes all locked entries for a resource with a scoped file source
- **THEN** the output identifies whole-resource removal and preserves the file source's scope and all previously locked placements

#### Scenario: The old lock cannot be compared

- **WHEN** the old lock is replaceable but lacks comparable facts
- **THEN** the output reports why no comparison exists without inventing added or removed entries

#### Scenario: A removed placement still has a covered target

- **WHEN** a resource loses one placement while another locked placement of that resource continues to cover the same target and scope
- **THEN** the default comparison identifies the removed placement without reporting that the resource or its coverage of that target and scope was removed

### Requirement: Count declarations separately from outputs and paths

`list resources` SHALL use the selected normalized manifest without resolving sources or requiring a lock. It reports declaration keys, installed names, scope, targets and known explicit skill-group membership, not discovered selector matches. The group position is not a persistent ID. Agent-config declarations and their keys are not resource rows. Hook assets are listed once, using the full declared reference-target union; a target filter selects by overlap without shortening the union, and unreferenced assets remain visible with an empty target value. No resource row itself grants an add/remove command or executable route.

`list outputs` reports independent managed, unmanaged and ownership-blocked rows from state, claims and selected live paths/documents. It does not resolve source updates or probe a host, provider or order. A whole shared document has no aggregate row hash. Codec evidence is required for an unmanaged contribution; a document blocker does not invent an existing sibling. Shared paths retain their complete consumer set. A managed copied-skill hash covers shipped content; an unmanaged tree is examined as a whole. Native key names are arrays of literal segments, not aggregate pointers. Return all selected inventory rows, not a truncated convergence report.

`list paths` describes admitted default/selected writes, discovery, runtime, configured and delegated locations for the modeled scopes. It derives selection from catalogs and declarations without checking existence, contents, readiness or writability. Discovery is not write authority and unsupported requests do not imply generic overrides. The flat JSON location row has one applicable payload: path, route with operation, or unsupported reason/details. Its ordering follows the human tree. Actual installed hook files can differ from the portable location, as with global Claude bindings.

#### Scenario: A shared path has a single target filter

- **WHEN** one consumer matches the selected target for a shared managed output
- **THEN** the row remains selected and still reports its complete consumer set

### Requirement: Report recorded settings until local management ends

`list outputs` SHALL report each selected local record for an MCP server entry, hook handler or individual agent configuration key once in `managed` until local management ends. A pending release alone MUST NOT prevent an otherwise valid query. The command MUST NOT change the manifest, lock, host files, management records or ownership claims.

#### Scenario: Exclude one setting before releasing it

- **WHEN** `unmanage` excludes one of two managed settings in a file and the user lists outputs before local release
- **THEN** both remain managed, even after `daem lock` drops the excluded setting or its live value disappears
- **AND** text and JSON retain independent outputs. A target filter selects matching rows without truncating shared consumer lists

#### Scenario: A recorded hook has no remaining recipe or lock

- **WHEN** an excluded handler is still recorded locally but its recipe and the lock are absent
- **THEN** the inventory retains the handler and the recorded uses of its managed script

### Requirement: Apply exclusions to requests before selecting documents

For MCP entries, hook handlers and individual configuration keys, `list outputs` SHALL consider only settings still recorded or currently requested for management. Apply exclusions only to requests, by resource, target, scope and, for keys, literal segments. Excluding a configuration also excludes its keys. A lock can supply details of an active request but MUST NOT create one.

#### Scenario: The old lock still includes a released key

- **WHEN** the user excludes `theme` in a key-managed configuration, releases that key without relocking and leaves its value in the file
- **THEN** that key contributes no managed, unmanaged or blocked row. Other keys still qualify independently
- **AND** dropping only the excluded supply by relocking leaves the result unchanged under the same selection, bindings and observations

#### Scenario: An excluded request never became managed

- **WHEN** the workspace has no record for an excluded setting and a valid old lock still names it, even at a former location
- **THEN** that lock entry alone neither selects the old document for inspection nor reports the setting, even if the value matches or another workspace owns it
- **AND** if the user requests management again, the setting qualifies on the same terms as any other active request

#### Scenario: Only an old lock names a native configuration

- **WHEN** the lock still names a whole-file configuration or individual keys at a location that no selected record, active request or other required check needs
- **THEN** listing does not require access to that document or its configuration root solely because of the lock. Mandatory command checks still apply
- **AND** listing still succeeds if another selected document needs inspection. A recorded whole file at the old location would still require inspection even if the declaration has moved or now manages only keys

#### Scenario: The recorded and requested formats differ

- **WHEN** a manual exclusion leaves a current-format Pi server or a new configuration grammar in the lock while the workspace still manages the setting in the previous format
- **THEN** the inventory reports the original record once and preserves independent rows without requiring a relock, upgrade or release

### Requirement: Classify settings independently of write restrictions

`list outputs` SHALL report an active request in `unmanaged` exactly when ownership checks establish that the contribution is unowned and fresh codec evidence confirms its presence. It SHALL report established ownership blockers in `blocked` for recorded and requested placements. A block rules out `unmanaged` for that contribution but does not erase a management record. Restrictions on combining writes MUST NOT hide independent observations.

#### Scenario: A new server shares a file with an older installation

- **WHEN** an excluded legacy Pi server is still managed and the same file contains a distinct, unowned server matching a current request
- **THEN** the old server is managed and the new server is unmanaged, even if the two changes could not be applied together
- **AND** releasing the old server leaves the independent finding intact

#### Scenario: Another workspace owns the new server

- **WHEN** an older managed Pi entry shares a file with a requested server that another workspace owns globally
- **THEN** the inventory reports it as blocked with the ownership reason and bounded detail, not as unmanaged. The older record stays visible

#### Scenario: Occupancy is uncertain

- **WHEN** a selected handler cannot be matched unambiguously or a requested key has a different live value
- **THEN** the inventory makes no unmanaged claim for it and retains other supported rows, including independently established ownership blockers

#### Scenario: One hook lacks a locked script path

- **WHEN** a requested hook has a known destination but its command cannot be expanded, and another hook in the same file has an independently verifiable match
- **THEN** the first hook can still show an ownership conflict, but its unexpanded command cannot establish occupancy
- **AND** the missing path does not prevent classification of the second hook

### Requirement: Check overlapping ownership without transferring scope

For selected direct settings, `list outputs` and `status` SHALL account for relevant local records and overlapping claims in the selected shared registry by actual location and footprint. Inspecting project settings neither requires a global claim of their own nor transfers authority from one.

#### Scenario: Another workspace owns a matching entry

- **WHEN** a project request for an MCP entry matches live content and another workspace holds an overlapping global claim
- **THEN** report `ownership_conflict` in `blocked`, not `unmanaged`. Keep any selected local record in `managed`. A different global root selected by the caller does not hide a claim at this address
- **AND** an active global claim of this same workspace also conflicts with an overlapping project request. A reservation held by this workspace blocks it as `ownership_reserved`. A project record needs no global claim; its absence is not `ownership_claim_missing`

#### Scenario: The selected global root does not overlap the project

- **WHEN** another workspace holds a global claim at the requested project entry, the caller's own placement checks pass and the entry is locked or recorded
- **THEN** `status` reports `ownership_conflict`, not an ordinary live conflict, even for an exact match or an existing project record. The corresponding apply preview cannot offer adoption or an update under the [single-owner rule](../shared-ownership/spec.md)

#### Scenario: The location is known but the contents are unreadable

- **WHEN** a locked project key and another workspace's active claim overlap at a qualified entry and only the document read fails
- **THEN** `status` and `list outputs` still report `ownership_conflict` for the key, never `unmanaged`. The collision cannot be deferred to run independent work with `apply --ignore`
- **AND** if the only claim covers a disjoint key and other checks pass, retain the ordinary live failure in status. Inventory cannot infer a match. Independent results survive in either case
- **AND** when the same unreadable document also has a disjoint key, keep both reasons. The ownership blocker takes precedence over the live failure in the document summary regardless of key order

#### Scenario: A dedicated file cannot be read

- **WHEN** the qualified destination of a requested or previously managed dedicated file is unreadable or has the wrong type
- **THEN** report an established ownership blocker even without live content. Otherwise, if all earlier checks pass, report `missing_live_observation` in status and omit any unproved occupancy in inventory. Do not infer retirement or allow deferral from this missing evidence

#### Scenario: An old global home becomes a project location

- **WHEN** the selected global Codex home changes and a project key shares the old document but not the recorded global MCP entry's footprint
- **THEN** inspect both selected subjects even if the MCP recipe has gone. Preserve the global ownership failure for the changed home and the managed record. Evaluate the key independently without reporting a competing claim solely because it shares that document
- **AND** if the old claim cannot be reconciled with the document membership required to change the key, `status` and apply preview report `ownership_state_conflict` for that transition, even for a named apply. This does not put the disjoint key in the inventory's `blocked` list
- **AND** a current key can stay current, but an apply that needs the same document for successor publication still cannot proceed on an inconsistent baseline. Deferring a read failure cannot remove this membership requirement

#### Scenario: A change of ownership mode lacks the file image

- **WHEN** a locked declaration switches between a dedicated file and keys at the same placement but the file cannot be read
- **THEN** status blocks the transition together with its prior records. Preserve the applicable ownership reason or use `missing_live_observation` if only the read failed. Do not offer removals, additions or deferral of individual keys
- **AND** inventory still describes the recorded units and independently established blockers, not the proposed conversion

#### Scenario: A registered project record loses its active claim

- **WHEN** inspection can proceed and the claim for a recorded project `agent_config` unit has been replaced by this owner's reservation or another owner's active claim
- **THEN** report `ownership_reserved` or `ownership_conflict` respectively on that unit. Keep the managed record visible, including when the installed file is absent
- **AND** report `ownership_claim_missing` only for an established absence of a required registration, never for lack of a global claim on a project setting. A pending operation that prevents inspection still takes precedence
- **AND** if the expected active claim remains but its required document binding is missing or disagrees with the recorded placement, report `ownership_state_conflict` on the record, not a competing owner

#### Scenario: A whole document spans several claims

- **WHEN** a project request covers both a key reserved by this workspace globally and a key owned by another workspace
- **THEN** report the conflict regardless of claim order. A request for a disjoint key does not inherit it

#### Scenario: A write restriction remains after the global claim is released

- **WHEN** a project Pi entry still fails the two-way separation rule, but its own admitted inspection confirms the locked match, no local management and no overlapping claim
- **THEN** show it in `unmanaged` even though adoption remains forbidden. This is an observation, not an offer of adoption
- **AND** if its own read is not qualified or cannot confirm the match, omit the unmanaged row even if a sibling read the same bytes. Missing required ownership evidence yields `ownership_observation_missing` in `blocked`. Preserve independent results. Selecting an independent `agent_config` alongside the Pi entry leaves these findings unchanged.

### Requirement: Attribute an exact global claim before diagnosing a missing record

For an exact active claim by this workspace at a requested global unit, `list outputs` and `status` SHALL distinguish an incompatible recorded participant, a proved lack of backing records and insufficient evidence. Target selection limits the report, not the records considered.

#### Scenario: An unselected participant accounts for the claim

- **WHEN** a global Pi MCP record accounts for the active claim on `/mcpServers/demo` in `mcp.json` and a global OpenCode configuration requests that key through an alias
- **THEN** report `ownership_conflict` on the request whether selecting OpenCode alone or both targets. Do not report the Pi record as missing or the key as unowned

#### Scenario: The previous location cannot be established

- **WHEN** a Pi record for the same key has no retained file address and its current location differs from the claim, with no other evidence to confirm or exclude the match
- **THEN** report insufficient ownership evidence on the request unless a stronger blocker applies. This holds even if the operator never moved the Pi root. Do not assert that the root changed or that the record was lost
- **AND** a recorded Codex home alone cannot rule out a file reached through an earlier symbolic link. An unrelated key does not explain the claim

#### Scenario: The current path no longer names the recorded file

- **WHEN** a recorded configuration now resolves to X, its required binding identifies a distinct historical entry Y, and this workspace has an active claim at X for the same unit
- **THEN** retain the binding conflict on the record. Account for present overlap at X without treating that record as the historical backing for X. Check the other records before diagnosing an unexplained claim. Do not infer which file moved or which record was damaged
- **AND** an absent file with exact comparison evidence follows the same rule. Neither history nor the current path authorizes a write on its own

#### Scenario: No local record can explain the claim

- **WHEN** an exact active claim by this workspace covers the requested global unit and complete local history rules out every candidate
- **THEN** report `ownership_state_conflict` for the missing record unless independent competition takes precedence. If the State file itself is confirmed missing, inventory identifies the missing file where inspection can proceed. Keep command refusals where State is required
- **AND** at an absent entry require an exact historical match for either diagnosis. An overlap with a provisional ancestor alone is insufficient

### Requirement: Count existing coverage before reporting unowned configuration

`list outputs` SHALL compare a configuration request to existing management of that same ID, target, scope and qualified destination. Self-overlap alone establishes neither fresh unowned occupancy nor a competing owner. Inventory neither authorizes a transition nor reads new source values to predict one.

#### Scenario: A whole file still covers the requested keys

- **WHEN** the workspace manages a whole file, relocks the same configuration as two keys there and has not yet applied the change
- **THEN** in both scopes show the managed file once, without unmanaged keys or self-conflicts. After successful narrowing show the retained key records instead
- **AND** if inspection can proceed but the recorded global file's own claim is missing or reserved, report `ownership_claim_missing` or `ownership_reserved` once on the file, not once per covered key. Preserve independently established blockers on the units they affect

#### Scenario: Coverage is partial

- **WHEN** the request instead selects the whole file over its recorded keys, or an atomic key replaces its ancestor or descendants
- **THEN** show the existing records without declaring the replacement unit unowned or already managed. A disjoint requested key can still qualify independently
- **AND** a different participant, changed binding or foreign claim is not self-coverage. Widening still needs the exact file, consent and absence of other participants required by the transition rules

### Requirement: Distinguish unowned handlers from changes to recorded hooks

`list outputs` SHALL account for exact matches to recorded handlers first within each physical `/hooks` location. Match the event, matcher and full handler including options, with multiplicity. A requested handler may qualify as `unmanaged` only if its occurrence is unique, no other active request matches it and it is outside management under every remaining interpretation. Declaration names and execution order do not identify installed occurrences.

#### Scenario: A global claim covers more than one handler

- **WHEN** this workspace still holds the claim for `/hooks` and manages A pending release, and the file contains A and a distinct, uniquely requested B with current lock evidence
- **THEN** report A as `managed` and B as `unmanaged`. B needs no separate management record to account for the claim
- **AND** if another workspace holds the claim instead, keep A managed and report the ownership conflict for both, with no unmanaged row for B

#### Scenario: A missing handler could have been edited into the requested one

- **WHEN** A is recorded, the file contains only B, and B matches an active request
- **THEN** keep A in `managed` and withhold B from `unmanaged`. A could have been removed or edited into B, even across events in that location
- **AND** if the file contains B and C instead, neither can be identified individually as unowned. Keep independently established ownership blockers and findings at other locations

#### Scenario: A change prevents editing but leaves an independent match

- **WHEN** A and C are recorded in that order in one event, the file contains C, A, B, and B otherwise qualifies as unowned
- **THEN** report B in `unmanaged` despite the changed order
- **AND** with only A recorded and A, A, B in the file, report B without choosing which A is managed
- **AND** with A, B, B in the file, do not report B as unmanaged

#### Scenario: The declaration name and installed handler change independently

- **WHEN** a new name requests the same unique handler A that is still managed at that location
- **THEN** the new name alone adds no unmanaged row
- **AND** if the original name instead requests a distinct B beside the recorded A, and B meets the ownership and presence checks, report the recorded A in `managed` and the requested B in `unmanaged` under that name

### Requirement: Report all recorded consumers of a managed hook asset

`list outputs` SHALL distinguish recorded users, preparation, unattributed older targets and unresolved evidence for each managed installation. A hook present only in a declaration, lock or unmanaged file adds no recorded consumer. A missing or changed live script does not erase recorded uses. Selection for inspection grants no authority to make a change.

#### Scenario: Read a managed script in output inventory v9

- **WHEN** inventory reports a managed hook asset
- **THEN** show [the remaining preparation and older evidence](../durable-management-formats/spec.md#requirement-preserve-script-evidence-independently-of-file-management) as `prepared_targets` and `legacy_targets`. Project the older `consumer_targets` only into the latter of these two arrays
- **AND** show `substitution_targets` for inputs verified for the recorded commands at this exact address, `referencing_targets` for verified recorded references and `candidate_targets` for unknown inputs or references, including possible matches inside compound arguments. Keep possible last structural matches discoverable as candidates even if a root now names a verified different project
- **AND** decide per handler before combining targets. A target may have more than one role. `targets` is the union of `prepared_targets`, `legacy_targets`, `substitution_targets` and `referencing_targets`. Candidate status alone adds no target to that union. Keep every array sorted and distinct, including `[]`
- **AND** filter on `targets` or `candidate_targets` without shortening any list. Without a filter include the managed script even when all lists are empty. Explain which work remains separately selectable and which matches are uncertain. Other output kinds keep their rules

#### Scenario: A surviving handler still has a path after handback

- **WHEN** a managed hook retains evidence of v1 but the user has taken back the file
- **THEN** do not invent a managed script row or transfer the target to v2. On fresh takeover of v1 include that target again, even when the file has an open preparation. This target need not be requesting the file or accepting it now

#### Scenario: A recorded hook uses an asset missing its target in older state

- **WHEN** a recorded Claude Code hook references a managed asset whose path record lists only Codex and the desired hook and asset declarations have been removed
- **THEN** `list outputs --target claude-code` lists the asset once. Show Claude Code as a reference and Codex as legacy coverage. Include both in `targets` without asserting a Codex substitution
- **AND** the query leaves the host and management records unchanged

#### Scenario: A recorded root alias stops resolving

- **WHEN** a script has no preparation or legacy targets and its only structural match is a Codex literal whose root alias is lost or redirected
- **THEN** `list outputs --target codex` still finds the installation. List Codex as a candidate, not a confirmed reference. Distinguish an unverified root from a verified different project. Neither observation changes retention or management

#### Scenario: No target remains on an installation

- **WHEN** the last user left while another request remained and that request has since disappeared
- **THEN** unfiltered inventory still reports the managed file. Do not assign either former target to it. A subsequent literal user appears through its own reference, without reviving the earlier target list

#### Scenario: A newly declared hook is not yet managed

- **WHEN** a locked change would add a new target’s hook to an already-managed asset but that hook is not yet recorded as using the asset
- **THEN** the new hook does not add that target to the managed asset row

#### Scenario: A replacement is locked at a different destination

- **WHEN** the recorded path has an ownership conflict and a different locked destination is occupied by an unmanaged file
- **THEN** report the recorded path even if its file is absent. Select the blocker using recorded coverage, unresolved candidates and matching locked projections at that placement. Keep the latter distinct from recorded users
- **AND** report the unmanaged file at the proposed path only for its own selected targets

### Requirement: Keep recorded hook outputs visible across lock drift

When a selected hook lacks a matching locked asset path, `list outputs` SHALL still report selected recorded outputs and observable ownership conflicts. It SHALL NOT infer unmanaged hook occupancy from an unexpanded command. The human inventory SHALL explain how to refresh the selected manifest's lock. The JSON inventory keeps its existing row categories.

#### Scenario: A managed hook is moved to another target before relocking

- **WHEN** a recorded hook references an asset and the manifest moves the hook to another target without updating the lock
- **THEN** the inventory retains the selected recorded hook and asset with their recorded targets and still reports ownership conflicts at observable placements
- **AND** the new hook is not reported as unmanaged on the basis of its unexpanded command
- **AND** the query leaves the host, management records, and lock unchanged

#### Scenario: A newly referenced asset has not been locked

- **WHEN** a selected hook references a declared asset for which no locked path is available
- **THEN** the human inventory reports the known outputs and directs the user to run `daem lock` for the selected manifest

### Requirement: Isolate configuration placement failures during inspection

When a valid workspace assessment can identify the affected configuration, daem SHALL keep its placement failure local to dependent results. A known prohibition differs from a missing observation. Invalid workspace inputs and failed command-wide prerequisites still prevent assessment.

#### Scenario: A project and agent root name the same Pi MCP file

- **WHEN** a selected locked or recorded Pi entry fails the physical separation check and an independent OpenCode entry can be assessed
- **THEN** ordinary `status` shows the blocked Pi entry and the OpenCode result and exits 0. `status --check` exits 1 with the same findings. Both JSON forms return the ordinary plan with `check_clean: false`, not `cli_error`
- **AND** the same applies to either Pi scope selected alone. Selecting only OpenCode does not add a Pi blocker. A diff request neither changes the decision nor grants access to unqualified content

#### Scenario: A required check fails

- **WHEN** the selected placement violates scope protection, a physical document rule, required separation or a prohibition on scope transfer
- **THEN** report `destination_conflict` for the affected work, with bounded detail distinguishing the cause. Use `missing_live_observation` instead when required location evidence cannot be obtained. Retain distinct lock and ownership reasons for failures of those checks
- **AND** neither placement outcome is an ordinary output conflict. Neither `--ignore` nor consent can make refused work executable

#### Scenario: Two settings need the same unavailable evidence

- **WHEN** the required location cannot be qualified for two selected settings but an independent skill can be assessed
- **THEN** report both dependent checks as unavailable and the skill on its own evidence. Do not invent a locked action for an addition outside the assessed lock and records

#### Scenario: A key change has no joint operation

- **WHEN** a selected declaration would exchange a managed atomic parent for a child or vice versa in one document, or would move the same key between two files without an admitted joint operation
- **THEN** show both affected locations or units as blocked. Report `destination_conflict` for the incompatible change. Keep any direct lock mismatch or independently established ownership failure on its own side. Distinguish a required source that could not be verified from a change to its locked value
- **AND** do not report a competing owner from self-overlap alone, suggest relocking a verified replacement, or offer removal of the old key. Preserve independent inspection results. Even if the live value has drifted, the incompatible change is a placement failure, not an ordinary conflict under the [apply deferral rule](../effect-commands/spec.md#requirement-defer-ordinary-output-conflicts-for-an-apply-invocation)

### Requirement: Inspect a change of ownership mode as one transition

`status` SHALL assess a [change between whole-file and key management](../native-document-lifecycle/spec.md#requirement-transition-key-and-whole-document-ownership-explicitly) when either side is selected. Selecting neither adds no finding. Target selection cannot authorize removal, release or installation. An explicit [exclusion](../manifest/spec.md) applies only to the units it covers.

#### Scenario: The configuration also moves

- **WHEN** the change of mode also changes target, scope or destination without an explicit handoff and at least one side is selected
- **THEN** block the conversion in either direction. Report the selected units at their own destinations. Preserve specific lock, ownership and placement failures. Otherwise report `destination_conflict` for the incompatible placement. Keep independent results
- **AND** selecting only the former target does not offer deletion or retirement, even if the old file is absent. Selecting only the new target does not offer installation

#### Scenario: The selected side has no unit to display

- **WHEN** the recorded file belongs to Codex and a blocked change to OpenCode keys has no selected file or key row because only OpenCode is selected and there are no locked keys
- **THEN** report the selected configuration and cause in human output and JSON `diagnostics`. Distinguish a verified empty set at an incompatible placement from a failed placement check, a stale lock or unavailable verification. Do not infer emptiness from failure
- **AND** the error sets `has_errors: true`. The selected blocker makes `check_clean: false` without adding to `action_count` or inventing a narrowing. Ordinary `status` exits 0 and `status --check` exits 1 when assessment succeeds. A command-wide input failure still prevents assessment
- **AND** a verified empty set at the original placement can qualify for in-place narrowing. A locked source alone is not a request

#### Scenario: The former target is explicitly excluded

- **WHEN** the workspace explicitly excludes the whole recorded Codex configuration and requests the same ID as keys at a separate OpenCode destination
- **THEN** selecting only Codex shows a qualified management release, not deletion. Selecting only OpenCode leaves the conversion blocked. With both selected show the release and any independently qualified conditional work separately. Do not classify active OpenCode keys as residual lock entries

#### Scenario: The declaration was removed after locking the new placement

- **WHEN** the manifest no longer declares the configuration or an exclusion, but the lock still projects a key for OpenCode and the recorded Codex file is at a separate location
- **THEN** selecting OpenCode reports the undeclared locked key and blocks any combined plan. Selecting only Codex assesses the recorded file for ordinary removal. The unrelated projection alone neither authorizes nor blocks deletion

#### Scenario: Only the new target is excluded after locking

- **WHEN** the workspace excludes the entire new OpenCode placement before relocking, with a residual locked key there and no request or exclusion at the separate recorded Codex placement
- **THEN** there is no active conversion. The residual key blocks a plan that selects OpenCode. Selecting only Codex still assesses ordinary removal, not release. The exclusion does not transfer to Codex

### Requirement: Report status and check cleanliness independently

A valid `status` report SHALL succeed even when its rows report blockers. `--check` succeeds only for a present lock, known-clear owner permission protection, no pending or blocked output, no pending native narrowing, exact extension order, and no blocked relation, adoption or extension-removal action. Merely selected missing relations and observe-only relations do not fail the check. Error-grade diagnostics contribute to `has_errors` but do not independently determine `check_clean`. Human and JSON use the same check predicate. Both status JSON forms carry `check_clean`; apply preview omits it. A clean status is not runtime readiness, permission to apply or a prediction that a process will succeed.

Status does not mutate managed settings or state. For Pi MCP entries, report the selected projection and ownership without invoking Pi. In `mcp_statuses`, `provider_prerequisite` and `host_prerequisite` are `not_applicable`; omit `current_provider_version`. Report `effective_shadowing` as `unobserved` with `EFFECTIVE_OBSERVER_UNSUPPORTED`. Unsupported effective observation is distinct from a supported observer that could not observe; neither proves no shadow. Attempt history is not current relation or runtime proof. A failure that prevents assessment or delivery, or a usage error, still prevents success.

If the selected Codex plugin home cannot be verified, or its inventory cannot be read or interpreted, report the affected plugin observations as unavailable and preserve independent results. An unchanged acquisition may retain its existing management without verifying the plugin at the selected home. Retention alone does not fail the check; unavailable evidence needed to check a selected plugin does.

If the selected home for global Codex instructions, MCP servers or hooks cannot be verified or differs from the recorded home, `status` and `list outputs` SHALL report the home conflict on the affected outputs. A missing file location does not hide the failed home check. A copied skill outside that home does not inherit the conflict.

For every supported host, `status` and `list outputs` SHALL keep a denied open of the identified configuration file or a confirmed wrong entry type local to that document. Report dependent checks as unavailable rather than treating a missing image as proof of absence. Preserve independent results and apply each reader's access rules and limits even when readers share an image. Cancellation, exhausted limits and changes during a read remain command failures.

When selected Codex work shares a configuration document that cannot be read or parsed, the same rule applies to all dependent checks. An unavailable check on selected work makes `--check` nonclean.

If a required configuration source cannot be acquired, status SHALL report the affected locked or previously managed outputs as blocked and preserve independent results. A failed check does not establish that a key is absent. Distinguish an unavailable source (`missing_live_observation`) from a confirmed lock mismatch (`stale_lock`), including when the previous installation is pending removal.

Check the [selected values](../native-document-lifecycle/spec.md#requirement-verify-the-keys-needed-by-the-selected-operation) and the [reason for each live removal](../effect-commands/spec.md#requirement-recheck-the-reason-for-a-removal). If only one key differs from the lock, distinguish that key from its siblings blocked by the shared document (`aggregate_lock_blocked`). Leave independent additions for `lock` to discover.

#### Scenario: An independent key or skill appears after locking

- **WHEN** a working source gains an independent key or a new matching skill and the selected installation is otherwise clean
- **THEN** `status --check` succeeds whether the verified set of active items for that source is empty or not
- **AND** `lock --dry-run` can show the addition, but `status` does not enroll it

#### Scenario: A pending deletion no longer has a confirmed basis

- **WHEN** `status` finds that a key or skill slated for deletion has returned, or cannot check the required source
- **THEN** it distinguishes the need to relock from an unavailable check, keeps independent results visible and reports `check_clean: false` under `--check --json`

#### Scenario: An independent instruction and a setting pending removal

- **WHEN** the lock no longer includes a managed setting and status cannot verify its source
- **THEN** the setting is blocked rather than scheduled for deletion, the independent instruction still has a result, and `--check --json` reports `check_clean: false`

#### Scenario: A plan is pending but has no errors

- **WHEN** a valid status report has one pending output, with no error-grade diagnostics
- **THEN** ordinary status can succeed, `--check` fails, and JSON distinguishes `check_clean: false` from `has_errors: false`

#### Scenario: An unavailable Codex inventory does not erase other status rows

- **WHEN** the selected Codex plugin inventory cannot be read but an independent target can be observed
- **THEN** ordinary status reports both results and `--check` returns nonzero with `check_clean: false`

#### Scenario: Only a Pi record needs upgrading

- **WHEN** the approved operation would change management but leave the Pi file intact
- **THEN** show the pending management change without predicting a file write. The check is not clean until the record is current

#### Scenario: One Pi document cannot be changed as requested

- **WHEN** a would-be namespace collision or incompatible combination of old and new work affects a Pi document but other outputs can still be assessed
- **THEN** report the blocked work and the independent results. Ordinary status can succeed. `status --check` fails and reports `check_clean: false` in JSON. A known blockage is not an unreadable workspace

### Requirement: Present scoped facts without inflating counts

Status and apply presentations SHALL count managed paths once, including shared outputs, and count aggregate subjects independently even in one file. Output actions, routes, order, adoption, removal, and permission facts remain distinct. Human output groups by public resource/target/scope with stable tie ordering; arrays whose ordering expresses execution or precedence retain it. Routine current/no-op rows can be compacted, while blockers, uncertain attempts, changing terms and required work remain visible. Compact output does not omit detailed admitted facts from verbose or JSON.

Default `status` and `apply` SHALL use the same resource, target, and scope notation for subject references, including in blocked plans and apply results. Names remain safely disclosed, and otherwise indistinguishable subjects keep enough information to tell them apart. Status describes observation and pending work; apply distinguishes prospective effects, blocked work, confirmed results, and attempt history. A `status --diff` comparison stays attached to the subject it describes.

Owner `permission_protection` is independent of `--target`. An omitted field can mean clear or unchecked. Observed pending records, failed observation and unavailable platform support are different from no records. A pending owner record makes `--check` nonclean without proving that an unrelated change would be blocked. Its `next_step` points to a recovery preview with the same manifest; it [does not authorize recovery](../cli-protocol/spec.md#requirement-preserve-argument-identity-without-disclosing-unsafe-input). Same-name retained skill discovery warnings do not claim which copy the host loads or authorize its removal.

#### Scenario: Several settings share a physical document

- **WHEN** one shared document has two distinct managed config subjects and one blocked subject
- **THEN** the report retains each subject's own status rather than counting the file as one action or labeling every key changed

#### Scenario: A managed key is removed from a shared document

- **WHEN** a recorded managed key is absent from a readable shared document and that absence blocks ordinary apply
- **THEN** report the missing key without labeling other keys missing just because the document is blocked
- **AND** a suggested `replace agent-config` preview selects only keys diagnosed as needing replacement, even when more than one key is missing

#### Scenario: The same pending output is inspected and previewed

- **WHEN** `status` and an apply preview describe the same pending managed output
- **THEN** they identify its resource, target, and scope using the same notation, while status reports the pending output and the preview identifies the proposed effect
- **AND** requesting a comparison in status keeps it with that subject

#### Scenario: Apply is blocked before approval

- **WHEN** an apply preview refuses a plan with blocked work
- **THEN** the blocked work uses the same resource and location notation as other default apply rows, and the report retains the refusal rather than presenting the blocked work as approved or completed

### Requirement: Run passive diagnostics without invoking the host

`doctor` SHALL check selected effective capabilities with a manifest or general prerequisites without one; `--all-targets` and explicit `--target` are alternatives. It never launches host CLIs, credential helpers, package managers, plugins or runtime/network probes. It can use bounded disposable scratch files or trees when the workspace runtime prerequisites are met. Existing outputs and managed state are unchanged, and this does not prove concurrent exclusion or durability. An active apply interruption on this path blocks before host inspection. When [workspace runtime prerequisites](../platform-and-distribution/spec.md#requirement-preserve-the-unsupported-platform-diagnostic-boundary) are unavailable, retain the platform finding and report only independent checks.

Typed check status differs from ordinary diagnostic severity. Human default output lists warnings, errors, skipped and unsupported checks and counts successes; verbose expands success evidence. Warnings/skips/unsupported checks alone do not fail the command. Errors fail. JSON retains all typed checks and the separate reported error status.

For [Pi MCP entries](../pi-mcp/spec.md), report passive reader evidence without running `pi --version` or using that evidence to approve a write.

#### Scenario: A reader or its metadata cannot be confirmed

- **WHEN** a selected Pi server's settings or scoped configuration cannot be read
- **THEN** distinguish unavailable evidence from an excluded builtin, a configured Adapter or the same name observed at both scopes. Do not qualify a reader against old version ranges or infer trust, activation, connectivity or tool availability

#### Scenario: A storage scratch check succeeds

- **WHEN** doctor verifies a disposable operation on a qualified root
- **THEN** it can report that operation's result without claiming concurrent-writer or post-crash recovery guarantees

### Requirement: Inspect differences without constructing a write plan

Human `status --diff` SHALL explain differences within the ordinary status selection even when apply is blocked. Compare the current observation with the output rendered from verified locked input. Identify what the installed record establishes independently. Do not change status counts or the check decision, perform a host effect, fetch missing supply, or convert an inspection result into write approval.

#### Scenario: Host and locked input both changed

- **WHEN** a file was installed as A, the current file is B and the lock now renders C
- **THEN** show B to C as a comparison, distinguish the recorded digest from either, and do not label individual lines as edits since A or claim to have A's bytes

#### Scenario: A blocked file and an unrelated pending update coexist

- **WHEN** ordinary apply refuses the plan due to one conflict
- **THEN** report each selected row on its own evidence, including the unrelated pending change; no row says that the diagnostic will write it

### Requirement: Compare only the managed subject

Status SHALL compare a shared document at the contribution level and a copied skill at the level of shipped members. Keep existing typed relation, order or delegated observations where bytes or values are not the product's contract. Distinguish missing, changed, unobservable and omitted detail. Insufficient evidence for one comparison does not suppress independent rows in an otherwise valid status assessment.

#### Scenario: Another key blocks the shared document

- **WHEN** missing managed keys are the only blockers in a shared document, and another key in it has a qualified observation, an installed baseline and verified locked input
- **THEN** `status --diff` still compares the other key within the existing disclosure limits and keeps the comparison on that key

#### Scenario: Equal display masks hide different values

- **WHEN** two managed values differ but their bounded, masked renderings are identical
- **THEN** report the difference without revealing either value or including unrelated entries or context from the shared document

#### Scenario: No authority to inspect an occupied path's contents

- **WHEN** another manifest owns the destination or the selected output is unclaimed
- **THEN** report the evidenced status without printing the occupant's contents as a managed diff or reading the other owner's state to reconstruct a baseline

#### Scenario: An unclaimed native key has an explicit takeover route

- **WHEN** status finds an unclaimed native configuration key
- **THEN** show occupancy and direct the operator to an explicit replacement preview, which alone evaluates key takeover and its disclosure; do not expose the occupant's value in status

#### Scenario: A managed file entry has become a symlink

- **WHEN** an expected regular-file entry now points elsewhere
- **THEN** ordinary status reports a blocked kind mismatch and a nonclean check without opening the referent; apply remains blocked. A legitimately linked shared document keeps its established authority checks; inability to qualify the root is not mere kind mismatch

#### Scenario: Content is not a comparable runtime fact

- **WHEN** a host installation is known only by its observed relation, or that observation is unavailable
- **THEN** report the supported facts or unknown state, without claiming byte equality or triggering a probe

### Requirement: Bound content disclosure in diagnostic comparisons

Body disclosure SHALL be opt-in and limited to the qualified subject and bounded evidence. Compare actual values before masking sensitive structured fields. For a raw file comparison, if either side contains recognized credential syntax or cannot be inspected within the disclosure limits, omit both bodies, including unchanged context. Raw historical state, unrelated settings and unqualified referents are not diagnostic output.

#### Scenario: Text body contains a recognized credential

- **WHEN** the current or desired file contains recognized credential syntax, regardless of how the value continues
- **THEN** report the file difference without printing either body; the baseline comparison and check result are unchanged. Neither ordinary status nor JSON gains a file body. Arbitrary secret detection is not promised

#### Scenario: Only an extra content read fails

- **WHEN** the normal status result is available but the extra read changes underfoot or exceeds its work budget
- **THEN** preserve the row and check result with the cause of unavailable or omitted detail, without retrying via a less qualified source

### Requirement: Distinguish declared intent from local management

`status` SHALL distinguish a selected exclusion from a pending local release, and a request to manage from established ownership. A pending or blocked transition is not clean under `--check`. A qualified exclusion with no local work is not itself a blocker. Keep independent rows visible when an observation is unavailable. Inventory of a recipe, an exclusion or an installed output alone does not prove a transfer.

#### Scenario: The configuration source is unavailable but the instruction is independent

- **WHEN** `status` can assess a Codex project instruction but cannot obtain the required source for a selected setting in the same project
- **THEN** it reports the instruction and identifies the affected setting and why it could not be checked
- **AND** `status --check --json` reports `check_clean: false` without treating the setting as absent or removed

#### Scenario: An independent key or skill appears after locking

- **WHEN** a working source gains an independent key or a new matching skill and the selected installation is otherwise clean
- **THEN** `status --check` succeeds whether the verified set of active items for that source is empty or not
- **AND** `lock --dry-run` can show the addition, but `status` does not enroll it

#### Scenario: A pending deletion no longer has a confirmed basis

- **WHEN** `status` finds that a key or skill slated for deletion has returned, or cannot check the required source
- **THEN** it distinguishes the need to relock from an unavailable check, keeps independent results visible and reports `check_clean: false` under `--check --json`

#### Scenario: Two workspaces read one exclusion

- **WHEN** one workspace has released its instruction and the other still manages its copy
- **THEN** only the latter reports a pending release, even if the two files have identical contents
- **AND** neither `status` nor `list` changes either copy or its management

#### Scenario: A recipe is active again

- **WHEN** the declaration and lock select a previously released instruction that still exists without an owner
- **THEN** status distinguishes an occupied unowned path from a current managed file or a missing file to create
- **AND** an inability to establish ownership or observe the required content is not evidence of absence

#### Scenario: A shared file still needs an update for the remaining target

- **WHEN** a targeted apply drops the Codex use of `AGENTS.md` but leaves the older content in place for Pi
- **THEN** `status --target pi` shows the pending update against the newer locked source

#### Scenario: A declared peer is not yet recorded

- **WHEN** both Codex and Pi request a shared current file but only Codex has applied
- **THEN** `status --target codex` shows Pi’s declared use separately from the recorded Codex use, without counting Pi’s pending join as Codex work
- **AND** `status --target pi --check` reports the pending join, not a missing file or an adoption

#### Scenario: An excluded peer shares the requested destination

- **WHEN** Codex requests a skill tree and Pi is explicitly excluded at the [same destination](../managed-output/spec.md#requirement-resolve-shared-uses-before-changing-an-indivisible-output)
- **THEN** `status --target codex --check` identifies both targets and reports a pending update if the tree is already managed for Codex and qualifies for that update
- **AND** if the workspace has no management of the tree, status distinguishes a missing tree eligible for creation, an existing match requiring `adopt` rather than `--manage-existing` and a conflict that prevents entry

#### Scenario: The last use is unresolved

- **WHEN** the project instruction recipe is gone, only Pi is excluded and both Codex and Pi are still recorded at `AGENTS.md`
- **THEN** `status --check` reports a [hold](../managed-output/spec.md#requirement-decide-the-last-use-of-a-shared-output), names the conflicting uses and explains how to request release
- **AND** it does not report a pending deletion or a completed handoff

### Requirement: Check ordinary managed paths against visible claims in both scopes

For instructions, copied skills and other ordinary managed paths, `list outputs` and `status` SHALL check overlapping claims in the selected registry at the actual installation, including project destinations. Distinguish a local record from exclusive control. An ordinary project installation requires no registration. Check both active and reserved claims, including those for `agent_config` in either scope.

#### Scenario: A second workspace manages the project instruction file globally

- **WHEN** a project has a record for `AGENTS.md` and a second workspace has an active global claim on the same file through its Codex home
- **THEN** keep the project record visible in `managed` and report the conflict in `blocked`, not `unmanaged`. Status reports the conflict whether the bytes match the installed baseline, differ or match the new desired file. Neither adoption nor update is available
- **AND** `status --diff` withholds the file comparison. An independently qualified comparison remains available
- **AND** if the project later excludes the entire installation, `status` can show a qualified release of the local record alone. This does not authorize removal or affect the other workspace’s claim

#### Scenario: A copied skill lacks evidence of control

- **WHEN** inspection can proceed and either another owner claims the skill tree or a required overlap check for that tree is unavailable
- **THEN** distinguish the conflict from missing evidence. Withhold member details and do not offer replacement or removal. An unrelated claim does not by itself prevent comparison
- **AND** if a missing tree could contain a registered path but the intersection cannot be proved, report insufficient evidence rather than naming a competitor on that basis alone

#### Scenario: The registration no longer overlaps

- **WHEN** the other workspace has released its claim and a fresh check establishes no interference
- **THEN** assess the project record against its own baseline. Neither require a global claim nor infer that the live output still matches
