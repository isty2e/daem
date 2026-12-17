# Command hooks and hook assets

## Purpose

Manage a command's configuration and explicitly declared file inputs separately. The agent decides whether to trust or run a configured hook.

## Requirements

### Requirement: Lock a supported command contribution without claiming its executable

A `[[hook]]` SHALL select a unique name, event and command, with the admitted `command` handler type. The manifest parser owns the field grammar, scope and target selection, and target-override validation. An override belongs to the containing declaration, names a declared target once, and can set the supported target condition and matcher; it is not a separate CLI mini-language. A timeout of zero omits a manifest-level timeout.

On admitted Codex and Claude Code rows, daem locks a canonical `/hooks` contribution for each selected subject, not a source artifact for the command. It does not resolve a command string into a managed script, interpreter or tool. Warning-only diagnostics about timeout, shell syntax, broad interpreters, PATH and trust do not block the admitted row. OpenCode and Pi are lock-only bridge diagnostics; Antigravity direct hooks are not reconciled and are refused by `add hook`. Manual lock-only declarations and their removal are not permission to render hooks.

#### Scenario: A command uses a relative script path

- **WHEN** a supported hook's command is `python3 hooks/check.py` without a hook-file reference
- **THEN** the contribution is lockable but daem does not read, ship, or claim `hooks/check.py` on that basis

### Requirement: Keep each managed hook distinct in a shared settings file

Daem SHALL track each hook as its own `hook/<name>` subject even when several hooks share `/hooks`. The [hook codec](../../../internal/realization/aggregate/codec/hook) compares the event, matcher and command handler, including its options. Managed handlers must still occur in their recorded order within each event. If an edit cannot distinguish a managed occurrence from another handler, daem SHALL refuse the edit. Preserve the relative order of unmanaged handlers, their matchers and unrelated settings.

#### Scenario: Two declarations render the same handler

- **WHEN** two managed hooks in one `/hooks` projection would have the same event, matcher and complete handler, including options, after expanding script paths
- **THEN** refuse to create or change the managed set, even on first installation or with `--ignore`. This is an invalid desired output, not host drift. The host stores neither declaration name
- **AND** keep previously recorded duplicates readable. An unchanged set can be applied again, and the user can release all of them together without editing the host file. Never assign one occurrence's history to another by position. If only the requests change, each unchanged subject keeps its own history and records its own newly verified inputs
- **AND** an occupied script path or malformed host file does not make duplicate declarations deferrable. With distinct handlers, `--ignore` can still defer the host conflict and prepare the requested script independently

#### Scenario: Adopt an unowned aggregate

- **WHEN** daem first adopts an unowned aggregate
- **THEN** it requires an exact match and explicit consent

#### Scenario: Remove a managed handler

- **WHEN** daem removes a managed handler
- **THEN** it removes `/hooks` only if no handlers remain, and the containing file only if no unrelated settings remain

#### Scenario: Select the settings file for a hook

- **WHEN** daem reconciles project or global hooks
- **THEN** Codex writes `.codex/hooks.json` for the project and `hooks.json` in the selected Codex home for global hooks
- **AND** a same-layer inline Codex `[hooks]` in `config.toml` blocks reconciliation of `hooks.json`
- **AND** Claude Code writes `.claude/settings.json` for the project and the selected profile's `settings.json` for global hooks

#### Scenario: Select a global Claude Code profile

- **WHEN** daem admits the first global Claude Code hook installation
- **THEN** it selects `CLAUDE_CONFIG_DIR` or `~/.claude` and records the selected settings file, including the directory target of a profile symlink
- **AND** preview shows the file and output inventory identifies the resolved path
- **AND** later changes follow the recorded profile until the last managed hook leaves management, including for legacy installations at the default location

#### Scenario: Change global Claude Code keys and hooks together

- **WHEN** global native-key and hook changes would write different physical settings files
- **THEN** daem refuses the combined change and reports both paths

#### Scenario: A different shell selects another Claude profile

- **WHEN** a manifest with already-managed global hooks runs under a different `CLAUDE_CONFIG_DIR`
- **THEN** ordinary hook changes keep the recorded file, and daem does not silently combine the hook transaction with keys in the other file

#### Scenario: Two managed handlers have changed order

- **WHEN** a user reverses the order of two managed handlers in one event
- **THEN** daem reports drift even if both commands still match
- **AND** an unrelated handler between two managed handlers does not by itself count as drift

#### Scenario: One of two managed handlers is released

- **WHEN** a user releases one handler, then changes or removes the other handler under the same `/hooks` container
- **THEN** the released handler stays in place and an independently identifiable managed handler can still be reconciled

### Requirement: Manage only selected explicit regular-file assets

A `[hook_asset.<name>]` SHALL describe one regular `kind = "file"` source: an admitted local string or structured `vendor`/`link` path, a regular file at a Git path and resolved commit, or an S3 regular-file object. Directory assets, invented entrypoints, implicit path rewriting, and bundled hook installation are outside this form. Import does not infer an asset from a host command. Only selected supported hooks with an explicit requirement can request installation, update or repair.

#### Scenario: A hook references an asset

- **WHEN** a hook command refers to an asset
- **THEN** a supported hook can use `{hook_file:<name>}` to select an asset in the same effective scope
- **AND** a missing, cross-scope, malformed or unsupported reference fails before mutation, including a reference to a deleted declaration

#### Scenario: Create an asset or change its executable flag

- **WHEN** daem creates an asset file
- **THEN** the [hook asset profile](../../../internal/realization/profile/hook_asset_placement.go) determines placement and creation mode: `0600` by default (`executable` is false) or `0700` when true
- **AND** changing the flag selects a different asset path and leaves the existing file's permissions intact

#### Scenario: Adopt an existing asset

- **WHEN** an existing file matches the asset bytes exactly
- **THEN** require explicit consent through `adopt` or eligible `apply --manage-existing`. Keep the file’s permissions

#### Scenario: Remove the last reference

- **WHEN** a selected change ends the last use of an installed script
- **THEN** status and apply consider the recorded file and handlers even after the declaration disappears. Check for surviving users, applicable demand and retention before ordinary retirement

#### Scenario: A declaration is locked but no selected hook refers to it

- **WHEN** an asset remains declared but none of the selected supported hook commands reference it
- **THEN** its lock entry does not authorize a new host file

### Requirement: Preserve hook and asset dependencies during deferral

A deferred asset SHALL defer hook changes that need it. Daem SHALL distinguish current demand, inputs verified for these exact command bytes on this managed occurrence, verified path references and requests actually accepted in this phase. A recorded substitution or verified reference protects a managed installation against ordinary retirement and replacement. Neither authorizes supply, repair or a new claim. Check the scope of the operation and the right to delete separately.

#### Scenario: An unselected hook still requests the script

- **WHEN** an active hook target requires `{hook_file:guard}` in this scope
- **THEN** its request conflicts with exclusion of `guard` even if the handler is absent, unselected or waiting. Check the declaration independently of this target’s ability to write. An excluded target makes no request. A literal, a file definition, a lock pin or a recorded substitution alone makes none
- **AND** only selected, supported requests with qualified resolution can cause file work. Resolution failure is not withdrawal. Continue validating names, scope and syntax independently of exclusion

#### Scenario: Two hooks name the same file

- **WHEN** daem compares the uses before and after a change
- **THEN** identify each hook by ID, target and scope and each installation by owner, asset, scope and destination. Decide per pair before combining targets. Removing one handler need not remove another
- **AND** keep the previous contribution and its dependencies for filtered, blocked or deferred work. Count a repeated explicit requirement once per installation without losing handler order or multiplicity

#### Scenario: Adopt a script and then one of two hooks

- **WHEN** active, supported hooks A and B explicitly request the same eligible installation and the user approves `adopt hook_asset guard`
- **THEN** require a current lock, an exact match and at least one such requirement. On entry show the qualifying targets and record the preparation. Take over neither handler and accept no request on either handler’s behalf
- **AND** if only A enters management, excluding and releasing A gives back the file too, absent another managed user. This is the same outcome as adopting A with the script. B’s declaration cannot keep it managed, even on another target
- **AND** if both enter management, releasing A keeps the installation for B, even when both use the same target

#### Scenario: Adopt only a handler

- **WHEN** A and B have the same explicit requirement but the user adopts only A on an unowned installation
- **THEN** qualify A and all its explicit dependencies together. Record substitutions for A, without enrolling B or adding a target solely for B. A redundant target filter does not change the result
- **AND** a new handler can use an existing managed installation. Preserve its baseline, address, mode policy, recorded mode, claims, other users and retention. Reject a batch needing a repair, a move or an unrelated change
- **AND** bind the observed mode at file takeover. For a continuing script with creation-only permissions, a mode change alone does not invalidate a new use on either the same or another target. Recheck eligibility and the exact match

#### Scenario: A direct request would only add a user

- **WHEN** a script is already managed and an additional explicit use has been declared
- **THEN** if the file still qualifies and matches, `adopt hook_asset` is satisfied on the same or another requesting target. Neither relocking nor repeating takeover extends the preparation or enrolls a hook
- **AND** a separate unowned match needs `adopt hook` or eligible `apply --manage-existing`. Reconcile changes to a managed handler through ordinary apply

#### Scenario: The file settles while its handlers wait

- **WHEN** ordinary apply can create an unmanaged file or adopt an eligible match with consent for selected explicit demand without displacing an installation or depending on a pending change
- **THEN** disclose the independent file action and its qualified request targets. If all requesting handlers wait, early or late, recheck the approved action. Record a completed file-only entry as one preparation covering those targets. No hook gains substitution evidence
- **AND** this can include a separate script needed only by a proposed replacement. Never convert a coupled switch or a deferred join to an unchanged file into independent file work

#### Scenario: Recreate a missing managed file

- **WHEN** selected explicit demand qualifies a repair at the same managed installation and the requesting handler cannot settle
- **THEN** allow the approved repair only if it does not depend on any pending transition. Restore the managed file without starting management again. The repair itself changes no handler evidence, claim, retention or target evidence
- **AND** a literal or an earlier preparation alone does not request repair. Do not repair a file as part of a named handoff

#### Scenario: A handler never enters management

- **WHEN** the file is managed but A was never taken over and the user excludes A
- **THEN** neither standalone release of A nor the release phase of apply has a handler or dependency to return for A. To give back the prepared file itself, exclude and release the asset
- **AND** excluding A can end demand. Ordinary reconciliation can separately propose withdrawal of outstanding file work. Failed resolution or observation is not proof of withdrawal or absence

#### Scenario: Withdraw part of a preparation

- **WHEN** daem has prepared the file alone for Codex and Claude Code, neither request has settled with a handler, both recipes disappear and the user applies only for Codex
- **THEN** withdraw only the Codex part. Keep management, the file and the Claude Code part. A later Claude Code apply can find and withdraw that part without a recipe
- **AND** withdraw a part only if the caller selected it, the work can settle and no request on that target still needs this installation. A literal does not fulfill the preparation. Removing a literal alone cannot withdraw an unselected part
- **AND** if only the target evidence changes, verify the current authority, placement, claim and record. Preserve the baseline, recorded mode, retention and claim. Edited or missing content alone does not prevent that reduction. Continue to report drift or absence. Never use this rule to bypass the checks for retirement, repair or a new acceptance

#### Scenario: Accept a request for a prepared file

- **WHEN** a selected handler enters by adoption or settles in ordinary reconciliation with an active explicit request for this installation
- **THEN** require the current lock, verified handler contribution, all its qualified dependencies and approval. Count an acceptance only if those changes settle together. For entry or open preparation this can include ordinary reconciliation of an unchanged handler with the same recorded substitutions. Show the acceptance even then
- **AND** the first such acceptance during this period of file management fulfills the preparation for the whole file, even from a different target. File-only adoption, old evidence, a literal, deferral, repair alone or a satisfied retry cannot do so. Do not manufacture an acceptance just to rewrite older records
- **AND** if Codex A waits and Claude Code B settles, removing B after both recipes disappear has the same effect whether B joined a preparation or entered with the file. When A still needs that installation, ordinary removal of B leaves the file managed without reserving it for A

#### Scenario: Only some new requests settle on an older installation

- **WHEN** an older record lists Codex and Claude Code and both hooks would settle with the script
- **THEN** consume only the targets of actual acceptances. If just Codex settles, preserve Claude Code. If both wait, preserve both. A literal cannot substitute for acceptance
- **AND** separately withdraw only selected, nondeferred legacy targets with neither a remaining request nor a surviving managed user there. Do not infer preparation, use or permission to delete from the older list

#### Scenario: Ordinary reconciliation reaches an installation without a handler

- **WHEN** the last managed user leaves but an uninstalled hook still requests this installation, and that request later disappears
- **THEN** ordinary reconciliation covering the whole scope can retire the installation even if no target remains. Derive coverage from the request, not a saved flag. A target filter listing all available tools or an unrelated named request does not confer whole-scope coverage
- **AND** for an asset without its own exclusion, a narrower operation reaches retirement through a selected, verified departure or a final withdrawal. Neither closes an unselected part of a separate preparation or older list. A proposed replacement alone cannot retire the old address

#### Scenario: An excluded script still lists the selected tool

- **WHEN** `guard` is excluded, has no active requests and `apply --target codex` updates an unrelated instruction
- **THEN** leave `guard` pending whether Codex appears in preparation, older targets, recorded use or none. The filter selects neither the asset’s own release nor ordinary withdrawal or retirement of the excluded file. Its outstanding handoff by itself does not block the update
- **AND** select that exclusion through whole-scope apply or explicit asset release. A selected handler handoff still requires its own dependency decisions, even through a filter. Releasing the last managed user can therefore return the script with it

#### Scenario: A literal user joins before or after the last requesting user leaves

- **WHEN** B has settled with `guard`, A requests it but has not joined, and L enters management naming its path literally, either before or after B’s ordinary removal
- **THEN** either order leaves L protecting the same file without a supply request. No record change is due solely to the interval without a managed user
- **AND** once A’s request disappears, removing L by its target can retire the file in either order, absent other work. If L stays, an unfiltered apply has no extra bookkeeping to perform for that interval

#### Scenario: End management and decide what happens to the file

- **WHEN** ordinary reconciliation covers retirement of a managed script
- **THEN** use the proposed commands. Check every surviving user and active request at this address across the scope. Either keeps the installation managed. If missing evidence could change the decision, hold the affected work. Losing a reference through a change of root alone is not a departure
- **AND** skip ordinary retirement for an excluded asset. For ordinary retirement, leave a retained file untouched. Otherwise require verified absence or a matching baseline and removal authority. When retirement cannot settle, do not first erase the evidence needed to select it again
- **AND** settle the end of management and relinquish the claim together. A newly deferred user that still needs the file prevents retirement. A deferred arrival cannot authorize a retirement that was not approved

#### Scenario: Adopt a literal user and a handler that requires the same script

- **WHEN** a Codex handler names the installed path literally and a Claude Code handler uses a placeholder for it
- **THEN** adopting both together or in either order records a substitution only for the Claude Code handler. Inventory includes both targets, a retry does no work and status proposes no provisioning for Codex
- **AND** releasing Claude Code keeps the script managed for the literal user. Later removal of that user leaves the file in place

#### Scenario: Add a literal user after the asset declaration is gone

- **WHEN** only literal users remain and an eligible handler names the same file after the asset has left the manifest and lock
- **THEN** adopting that handler does not require the script to exist or match its baseline. Leave its management record, claim and file alone
- **AND** inventory includes the new reference and inspection still reports a missing or changed file

#### Scenario: A path is attached to an option

- **WHEN** one handler uses `awk -f{hook_file:guard}` or its literal expansion and another requires the same installed script
- **THEN** recognize a complete static attached path in old and new records, including a quoted path through a verified root alias. Use the same rule for a quoted `"-f/…/asset"` extracted inside an argument list as for separate `"-f", "/…/asset"` arguments
- **AND** a static longer filename such as `asset.bak`, a verified different project or an unrelated dynamic word such as `$HOME` does not establish a reference. Test possible substitution separately. A verified substitution protects the installation even without a recognizable operand
- **AND** releasing either user keeps the installation for the other and rules out later deletion. Ordinary departure protects the surviving user against removal or replacement without itself forfeiting deletion

#### Scenario: Distinguish a path from an opaque argument

- **WHEN** daem checks a recorded command for references to a particular installation
- **THEN** compare whole decoded static operands, including adjacent literal and quoted fragments of the same shell word. Apply the same test to complete quoted values extracted from embedded text. A path may stand alone, follow the first `=` of a nonempty slash-free, whitespace-free assignment name, or follow a slash-free option prefix starting with `-` and containing no whitespace or `=`. Recognize `file://` only at the start of the whole path value, including an assignment value. Do not search inside another prefix for it. If the first slash of an attached option is part of `://`, treat the word as opaque. For example, `-xfile:///proj/…/asset` is a candidate, not proof of a reference
- **AND** a complete absolute path matching the placement and a verified scope root or physical alias confirms the reference. Compare the whole path before considering fragments. A confirmed match wins. Without a match, a candidate yields unknown. Only a successful assessment with neither gives a negative
- **AND** treat each full destination suffix in a dynamic, undecodable or otherwise opaque argument as a candidate. Check static values after decoding and unparsed fragments in their original text. Count each occurrence in its own field. A definite negative for one path cannot settle a different occurrence. An unrelated dynamic expression without this footprint adds nothing
- **AND** for a recognized absolute path a verified different root or a longer final filename rules out that occurrence only in a single path value. If the value includes another complete placement, a slash after this suffix or a possible list separator (comma, colon or semicolon after removing any leading `file://`), keep an unmatched occurrence as a candidate. Do not split the value into confirmed paths or interpret the host program. A matching suffix with an unverifiable root remains a candidate
- **AND** for example, `file:///proj/…/asset` and `--file=file:///proj/…/asset` can confirm `/proj/…/asset`. `xfile:///proj/…/asset` cannot. A single `/proj/…/asset.bak` or quoted `/proj/…/asset backup` names a different file. `--scripts=/proj/…/asset,/other/…/asset` can leave both references unknown

#### Scenario: A recorded address cannot be verified

- **WHEN** a dynamic word, undecoded value or unparsed fragment contains the full destination suffix, or a matching static operand’s root cannot be verified
- **THEN** a confirmed reference in the same handler wins. Otherwise report the reference as unknown. Apply the [handback rule](#scenario-release-a-possible-reference-while-another-user-remains) before deciding whether the uncertainty matters. Block dependent changes without hiding independent results
- **AND** a lost or redirected root alone cannot retire the installation. If the same complete decoded path remains its only structural link and neither a verified departure nor a final withdrawal independently covers it, block automatic retirement even in the whole scope. Keep that candidate discoverable. A flag edit alone does not remove it. Restoring the alias can resolve the path. Always check unresolved surviving uses separately

#### Scenario: The user removes the last possible path

- **WHEN** ordinary whole-scope reconciliation removes A or changes its command so the last ambiguous or redirected path disappears, and no user, request or outstanding work remains for the old installation
- **THEN** allow [normal retirement](#scenario-end-management-and-decide-what-happens-to-the-file) subject to authority, retention and the applicable file checks. Whether A used the old address cannot change this outcome. If A waits, restore its earlier evidence and recheck any retirement or replacement
- **AND** a possible former use alone cannot select retirement under a target filter. If that uncertainty changes coverage, defer or refuse the dependent change before erasing the last evidence. Explain how to reconcile the whole scope. A separately qualified departure or final withdrawal can supply coverage. Release of A leaves its command installed and follows the handback rules instead

#### Scenario: Older records identify a path but not why it was used

- **WHEN** a managed handler verifiably names a script but its explicit dependencies were not recorded
- **THEN** preserve the file on release of that handler. A target cannot identify a hook. Unknown history alone causes neither a write nor a dirty status and does not require separate confirmation
- **AND** after applying the [protection for possible current references](#scenario-release-a-possible-reference-while-another-user-remains), compare the effects permitted by either answer for any remaining unknowns. Include retention, coverage, claims and deletion. Hold only work whose result differs. Name the affected handler and address. A named handoff must qualify as a whole
- **AND** if B definitely stays, A’s reference is ruled out and only A’s substitution is unknown, missing history alone cannot impose retention. Hold A’s release if deletion rights still depend on that history. Existing retention or another released handler can settle this question. Do not suggest excluding B when the user wants B managed. To take back the file instead, withdraw active requests and qualify [direct release](#scenario-release-just-the-asset). Do not use a later reconciliation to qualify an earlier handoff

#### Scenario: A recipe changes without changing the command text

- **WHEN** a placeholder becomes a literal spelling of its expansion, including within `--scripts={hook_file:guard},{hook_file:aux}`
- **THEN** end the corresponding request without erasing [substitution evidence](../durable-management-formats/spec.md#requirement-preserve-script-evidence-independently-of-file-management) for the unchanged managed command. The evidence can protect a script even if neither individual path is a recognizable operand. It does not request repair
- **AND** in the other direction, turning a known literal into a qualified explicit input adds evidence on approved ordinary settlement without rewriting the command. Missing history alone never requires a write. Preserve unrelated positives and unknowns. File-only takeover or a satisfied retry cannot change the handler
- **AND** a proven rename preserves continuity. A new managed occurrence starts with its own evidence. Do not copy evidence between identical occurrences by position

#### Scenario: Reuse a name while renaming handlers

- **WHEN** `beta` becomes `alpha` and `charlie` becomes `beta` in one edit, without changing either installed handler
- **THEN** each handler keeps its own input history, just as if the renames happened separately. Within the same projection, match unique, unchanged combinations of event, matcher and full handler before considering names
- **AND** only unmatched handlers can continue by the same name. A prior occurrence cannot supply history twice. Even on a match, changing the decoded command starts a new input history

#### Scenario: A different part of the command changes

- **WHEN** A replaces `guard` with its literal expansion in `--scripts={hook_file:guard},{hook_file:aux}` and adds `--verbose`, together or in successive approved changes
- **THEN** a change of decoded command starts a [new set of verified inputs](../durable-management-formats/spec.md#scenario-change-a-command-without-guessing-which-words-survived). Only `aux` remains a verified input. The compound argument still makes `guard` a candidate. Losing its earlier substitution does not prove that A stopped using it
- **AND** block retirement or replacement if the outcome depends on that candidate, even if the file left and re-entered management. Keep the prior contribution if the edit must wait. If a confirmed user stays, [protect the file on release of A](#scenario-release-a-possible-reference-while-another-user-remains). A direct handback of the file does not need this answer

#### Scenario: Two words contain the same path

- **WHEN** `runner {hook_file:guard} && echo /proj/…/asset` renders the same path twice and the user edits an unrelated flag
- **THEN** the explicit request can verify one address for the new command. Never mark the second word as a substitution. If the user then removes the first invocation, the remaining `echo` names the file literally but has no verified input. Reordering, repeating or retyping literals cannot add an input

#### Scenario: The new project path ends with the old project path

- **WHEN** a managed handler changes from `sh /proj/…/asset` to `sh /backup/proj/…/asset` or `sh '/backup'/proj/…/asset` without an explicit request
- **THEN** neither new command inherits a substitution. Both name the same external file. With a verified different root, neither supplies a reason to record retention for the original file on release. Accepting an explicit `/backup{hook_file:guard}` instead verifies the input even though the whole path can name a different file
- **AND** for an unchanged older command without evidence, that same external path rules out the reference today but the possible substitution remains unknown. Hold only effects that depend on this uncertainty. Keep the independent [last candidate rule](#scenario-a-recorded-address-cannot-be-verified)

#### Scenario: Release a hook that still uses an asset

- **WHEN** a released hook has a recorded substitution or confirmed reference to a managed installation not itself selected for release
- **THEN** if no confirmed or possible managed user of that installation survives the release phase, give back the script and relinquish its claim in that release without deleting the file. Use the same rule for standalone release and ordinary apply
- **AND** if a confirmed user remains, [record retention](../durable-management-formats/spec.md#requirement-select-the-statefile-encoding-from-the-facts-it-must-retain) even when the target set does not change. Decide separately for each script. Keep any retention until management of that installation ends
- **AND** on a continuing installation preserve any separate preparation. Remove a legacy target only for a confirmed departing user when no confirmed or possible managed user there survives. Otherwise preserve it. Do not consult the lock or source or register new preparation on release. If only possible survivors remain, hold the handoff because file ownership would differ. With all survivors ruled out, give back the installation even if preparation or demand remains
- **AND** do not reacquire the released installation in the remainder of the same apply. Report the overlap before approval, including a proposed record-only adoption. Refuse or defer the conflict under the applicable policy

#### Scenario: Release a possible reference while another user remains

- **WHEN** A leaves management without removal, its reference is unresolved, it has no confirmed substitution and the file itself is not selected for release
- **THEN** if managed B definitely uses this installation after the release phase, disclose that A may still need the file and set `retain_installation` on release. Keep management and the claim for B. This applies even on the same target, including a literal inside a compound argument after editing A. It requires no new substitution, acceptance or withdrawal. Check the same authority as for a confirmed departing user
- **AND** do not turn uncertainty into positive evidence or reduce a legacy list on that basis. Keep retention until this period of management ends. Neither observation nor an ordinary edit sets it
- **AND** without a confirmed survivor, a possible departing use alone cannot authorize returning the file. Hold the handoff if the answers differ. Apply [explicit asset release](#scenario-release-just-the-asset) first when selected

#### Scenario: Release just the asset

- **WHEN** a user requests asset-only release
- **THEN** select the resource and scope. Reject `--target` for both asset handoffs. Require the asset’s own exclusion, exact authority and no active request for that asset in scope. No old substitution, static reference or uncertainty about either can veto this decision
- **AND** end file management and relinquish its claim without changing the file or surviving handlers. Keep their evidence. If apply also selects handler release, qualify both selections, give back the file once and do not set retention on a returned file. A satisfied retry takes no action

#### Scenario: A different hook brings the same address back

- **WHEN** A remains managed after file handback, B requests `guard` and the user later authorizes fresh entry
- **THEN** if B needs the same address, A’s surviving substitution or reference protects that address immediately, even outside the selection. An uncertain use still matters if it would change a subsequent effect. A’s record cannot satisfy B’s request or close a new preparation. Do not restore the old claim, baseline or retention
- **AND** if B needs v2 and v1 is unmanaged, A’s v1 evidence cannot block v2 or authorize any action on v1. Releasing A while v1 is unmanaged creates no file record or future retention obligation. In either case qualify the address and ownership independently

#### Scenario: A hook cannot switch to its replacement asset

- **WHEN** its new asset conflicts and apply defers that conflict
- **THEN** the installed hook and its previous asset both remain in place. A managed literal at the old address also blocks replacement. Daem manages only one version of this asset per scope. Resolve the old use or withdraw the conflicting requirement before releasing the old script alone
- **AND** if A needs both `aux` and `guard` and cannot switch `aux`, preserve A’s evidence for the old `guard`. A second hook B cannot replace that shared installation until A can leave it

#### Scenario: A later apply selects only the other target

- **WHEN** a previous apply deferred removal of a Claude Code hook that shares an asset with Codex, and a later `apply --target codex` removes the Codex hook
- **THEN** that apply can remove the Codex hook and complete its other independent work
- **AND** the Claude Code hook, the shared file, and its management remain in place

#### Scenario: The last installed hook stops using the asset

- **WHEN** the last managed user switches away or is removed and ordinary reconciliation qualifies retirement at the old address, including in the current apply
- **THEN** apply can retire the previous asset under the ordinary managed-output rules, without removing an installation retained by release

#### Scenario: A released hook still uses an old script

- **WHEN** a released hook refers to the recorded script, the last managed hook switches to a new script path and no other responsibility remains at the old address
- **THEN** the old file stays in place and only the new installation remains managed
- **AND** later managing the hook again does not by itself grant ownership of the old script

#### Scenario: A deferred hook leaves a new target with no use of the asset

- **WHEN** apply defers the only proposed hook that would use an unchanged managed asset on a new target, including when the conflict is found after approval
- **THEN** neither add a target nor record a substitution or acceptance for that hook. A literal on the same target cannot stand in for the deferred request
- **AND** recompute dependent changes from the hooks that can settle. Withdraw an unsupported change rather than substitute a new effect. Keep the existing file and its other uses and allow independent work to proceed

### Requirement: Replace a shared asset only when its installed hooks can release the old path

Apply SHALL NOT replace a shared asset's installed path unless every managed hook that uses the old path can switch away from it or be removed in the same apply. Otherwise it reports an output conflict and identifies the remaining targets in human output. With `--ignore`, apply defers the replacement and hook writes that need it and continues independent work.

#### Scenario: One selected hook needs a new path for the shared asset

- **WHEN** a shared asset changes and the apply selects only Codex while an installed Claude Code hook still uses the previous path
- **THEN** apply reports that the asset is still in use
- **AND** with `--ignore` it leaves the asset and dependent hook unchanged and applies independent work

#### Scenario: A command names a different file inside quotes

- **WHEN** a recorded hook uses a quoted filename such as `asset backup`, next to a managed entry named `asset`
- **THEN** it does not keep the `asset` entry in use merely because the names share a prefix

### Requirement: Qualify hook entry independently of a sibling's management

When a requested handler is already present but unowned, apply SHALL require explicit adoption and an unambiguous exact aggregate match even if daem manages another handler in the same container. Apply the same rule whether the user supplied that handler or a previous release left it in place. Do not duplicate or overwrite it to establish management.

#### Scenario: The user adds B beside managed A and later declares B

- **WHEN** the installed `/hooks` already matches the newly requested A+B and only A is managed
- **THEN** ordinary apply cannot register B as a missing handler or a refresh of A
- **AND** eligible `--manage-existing` adoption can record B without a host write

#### Scenario: The subject name changes without adding an unowned handler

- **WHEN** a uniquely identified managed handler changes declaration name without changing the installed contribution or releasing it
- **THEN** daem can update the recorded membership without a host write or a new adoption
