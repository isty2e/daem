# Interrupted operations

## Purpose

Define which interrupted effects daem can settle and which evidence must remain. [Durable formats](../durable-management-formats/spec.md) define the records; the [recovery workflow](../../../internal/workflow/recover), [journal execution](../../../internal/effect/journal) and [file-set transactions](../../../internal/effect/fileset) interpret and settle them. The [recovery execution tests](../../../internal/workflow/recover/execute_test.go) exercise revalidation and the distinction between active recovery and cleanup-only authority.

## Requirements

### Requirement: Recover an active journal from recorded authority rather than desired state

Journal-covered apply SHALL write complete recovery evidence before reserving new global output claims or changing covered host files or state. The journal describes one interrupted operation, not an archive or a request to replay the current manifest. Select it under its original workspace and verify the recorded scope, leases, guarded host/state/ownership facts, provenance and backups. Normal desired source content need not be available. An eligible `--baseline-tree` proof verifies the recorded older skill digest; recovery restores bytes from the verified backups, not from that proof tree.

| Active classification | Admitted result |
| --- | --- |
| `clean_before` | Recognized pre-operation host, state and ownership; only eligible cleanup remains. |
| `clean_after` | Recognized committed host, state and ownership; only eligible cleanup remains. |
| `needs_rollback` | Restore guarded changes to the recorded before-state. |
| `needs_finalize` | Host and state committed; finalize the prepared claims without replaying host writes. |
| `blocked` | Current evidence cannot be reconciled with a legal state; retain evidence without writing. |

Recover rechecks the current candidate and its required observations before effects. An unrecognized selected value, changed namespace, corrupt or missing required backup, or unqualified mount/boot witness is not permission to overwrite. If an interrupted first Claude global hook install has not yet saved its settings location, qualify the original `CLAUDE_CONFIG_DIR` or original default; another profile cannot redirect recovery. Prepare and authorize the current recovery kind according to the [effect interface](../effect-commands/spec.md#requirement-select-only-the-admitted-recovery-authority).

Pending permission protection fences the selected recovery effects according to the [permission recovery selection rule](../permission-protection/spec.md#requirement-recover-access-without-recovering-file-contents-or-replaying-the-command).

#### Scenario: Host writes and state committed but a prepared claim remains

- **WHEN** the current evidence qualifies finalization of that operation
- **THEN** settle the prepared claim without restoring old host content or running the host write again

### Requirement: Qualify every removal intent before retirement

Before retiring an active journal, recovery SHALL reconcile every persisted removal intent, including work outside the selected recovery subset. A clean host/state classification does not establish cleanup. Before promoting full residue into cleanup, prove its complete recorded state. Once promoted, resume qualified partial deletion without demanding an untouched original tree.

Validate exact private locations, parent namespace and identity, durability and complete intent coverage. Missing, surplus, malformed or conflicting evidence, or a missing/replaced parent, blocks this work. Validation does not create a replacement parent. Do not infer deletion authority from a reserved name or prefix; exact private-name evidence does not protect against deliberate same-user forgery.

| Work scope | Current limit |
| --- | --- |
| Removal intents per journal | 4,096, with at most before and expected-after whole-path states per intent |
| One bound physical path | 256 components |
| One recovery tree | 100,000 entries, 64 descendant-directory levels, 4 GiB |

One planning budget includes guarded host paths, backups, cleanup and authority observations, including alias resolution. Separate maxima need not compose. Before the first recovery effect, qualify and reserve sufficient work for all reachable effects; refuse to proceed if the work cannot fit the budget. Verify backup content during restoration, and refuse growth beyond the fresh cleanup ceiling, even if that ceiling is zero. A budget failure does not grant partial authority or justify discarding unsettled evidence.

The [current work budget](../../../internal/effect/physicalwork/budget.go) counts namespace and slot observations per removal intent and includes [extra observation passes for native recovery](../../../internal/effect/physicalwork/capture.go). Each allocation limits the work charged across its passes to 400,000 recursive entry visits and 16 GiB of regular-file content. Root and path component visits have a limit of 67,108,864, which can be shared across allocations. Unknown costs are charged at their admitted maximum. These totals bound work, not the size of a single recovery tree.

#### Scenario: A clean-before journal has cleanup in a lost parent namespace

- **WHEN** a persisted removal intent no longer has its qualified parent
- **THEN** retain the journal and backups rather than creating a new parent or treating the visible clean state as completed recovery

### Requirement: Separate retained journal cleanup from terminal garbage collection

Daem SHALL revalidate retirement identity, content and durability. Unavailable or changed evidence stops retirement and retains the relevant recovery artifacts. Revalidation is not atomic exclusion against an external writer racing afterward.

An already-retired but incomplete journal can leave `journal_cleanup_incomplete` with `retained_cleanup_residue` and `finalize_journal_cleanup`. This action touches only the exact correlated recovery root, retirement control, residue and final collection name; it acquires no host, state, ownership, manifest or lock authority. Preflight entry/depth and mount continuity before advancing the control or deleting the first residue child. FIFO, socket and device children block before deleting earlier siblings. Do not follow symlinks; revalidate and remove the link itself where admitted.

After semantic retirement, best-effort garbage collection can fail and leave private control metadata, not retired journals or backups. Report that failure without recreating a recovery action or fencing later commands. A name alone grants no restart-time deletion authority. Pre-1.0 `.daem-tombstone-<32 lowercase hex>` entries are recognized only to block; malformed entries in that reserved namespace also block. Current daem does not inspect, rename, migrate or delete them. Resolve a valid old tombstone with its writer when safe, and do not discard it without independent evidence that no interrupted apply or backup remains.

#### Scenario: Physical garbage collection fails after semantic retirement

- **WHEN** journal and backups are already retired and only control metadata remains
- **THEN** report failure without authorizing another recovery of that operation

### Requirement: Keep declaration transactions and journal authority separate

Daem SHALL distinguish a published file-set transaction, markerless residue, census overflow, invalid evidence, and unprovable StateDir access. Ordinary Apply recovery may proceed beside a separate valid transaction, residue or overflow without clearing that fence. Invalid evidence or unprovable StateDir access blocks active recovery. Retired-journal cleanup does not require a StateDir census. Preserve known evidence when the other axis is unknown and honor cancellation during replan.

#### Scenario: Select the recovery command

- **WHEN** a key or whole-document `replace agent-config` leaves an Apply journal
- **THEN** use `recover` in the original workspace. The separate [selected file and skill journals](../durable-management-formats/spec.md#requirement-verify-selected-file-and-skill-journals) have no active `recover` route.
- **AND** interrupted `import agent-config` requires its own approved [capture recovery](../native-value-commands/spec.md#requirement-recover-a-selected-capture-transaction-independently-of-new-capture) for source and declaration files. User relocation and metadata conversion each have their own [migration recovery](../metadata-migration/spec.md).

#### Scenario: Retry an interrupted edit

- **WHEN** the owning command admits retry
- **THEN** restrict it to files identified by the original selection and [check the recorded targets and evidence](../durable-management-formats/spec.md#requirement-bind-interrupted-file-set-transactions-to-the-recorded-variant)
- **AND** policy edits cannot repair a legacy transaction covering State or a registry. Without a matching release journal, preserve it for the original writer.
- **AND** local markerless `.daem-tmp-*`, `.metadata-stage-*`, `.daem-tombstone-*` and `.daem-cleanup-*` residue has no automatic recovery. A name cannot authorize retry or disposal.

#### Scenario: A verified transaction has already completed

- **WHEN** confirmed apply finds a retired journal or a completed selected manifest and default lockfile transaction
- **THEN** it can clear verified evidence. If both need cleanup, verify both first, retire journal evidence first and recheck the approved plan. Keep completed cleanup if later work stops. Preview only reports it.
- **AND** a `lock` write can clear that verified completed transaction and a verified retired journal blocking it. Synchronize the settled files with compatible choices. [Lock preview](../lockfile/spec.md#requirement-preview-the-lock-from-the-selected-files-without-settling-recovery) does not select cleanup.
- **AND** neither command finishes an interrupted declaration write or restores its files. `outdated` and `update`, including preview, require a clear local file-set fence even when `lock` could clear a completed record.

#### Scenario: Both retired journal cleanup and completed declaration cleanup are selected

- **WHEN** the declaration record no longer qualifies at the joint preflight
- **THEN** apply does not clear either record on the strength of the retired journal alone

### Requirement: Settle a declaration pair without replaying the edit

`recover --declarations` SHALL select the ordinary local file-set record for the selected manifest and adjacent default lockfile. Resolve the two referents independently of the record. Admit only the exact pair, without State, registry or other targets. Verify the recorded before and after states and restorable backups; execution revalidates the selected entries, referents and record under the target and recovery leases. An absent record, a different pair, unrecognized contents, or evidence that cannot be verified gives no write authority. A pending journal or shared metadata fence must be handled separately.

Preview reports whether an authorized call would restore the recorded before-state or clear a completed record, without doing either. Execution settles that one record and stops. It does not interpret the interrupted edit, resolve declared sources, or generate a lock. An already completed pair is left in place without rewriting either file. Apply-journal recovery remains separate.

#### Scenario: Lock encounters a partially published authoring transaction

- **WHEN** a lockfile-only write cannot settle a partial declaration pair in its own scope
- **THEN** it leaves both files and the record alone and points to explicit declaration recovery; the authorized recovery restores the pair without rerunning either edit or lock generation

### Requirement: Recover native management release without replaying host changes

For a legacy `unmanage agent-config` journal, `recover` SHALL settle the release’s own manifest, default lock and State transaction before deciding whether to finish release. It cannot settle an independent declaration fence, alter host content or take a new owner’s claims. Keep later manifest and lock edits, including re-added declarations.

#### Scenario: Verify a legacy combined release

- **WHEN** a workspace presents a native release journal
- **THEN** require the recorded State and original control-file locations, including selected symlink referents. Pending protection for the release scope or a control file the transaction could restore blocks recovery.
- **AND** a file-set record covering State without the journal needs the [original writer](#requirement-keep-declaration-transactions-and-journal-authority-separate). Current `unmanage` writes policy, not a release journal.

#### Scenario: The declaration was added again after the release's file-set settled

- **WHEN** recovery qualifies the remaining release of only the old management
- **THEN** it leaves the new declaration, lock and host content unchanged and does not take a new owner's claim

### Requirement: Recover a common management release without replaying host changes

`recover --dry-run` SHALL preview a common management release without writing. Under its leases, recovery settles only the approved direction and exact recorded targets, including symlink referents. Pending protection on the release or a control it may restore blocks recovery. A matching v28 cleanup seal belongs to this action. A v29 release requires a clear file-set fence. The witness selects whether to keep old management or release matching old claims and bindings in their original registries.

#### Scenario: Apply stops after an interrupted release

- **WHEN** `apply` finds an active release journal with a `ready` witness before the local write
- **THEN** it reports the interruption and leaves management and installed paths unchanged for `recover`

#### Scenario: Preview a release rollback through a manifest symlink

- **WHEN** rollback can restore the symlinked manifest and only needs to verify State
- **THEN** the preview identifies the selected manifest path and its referent, distinguishes restoration from verification, and shows State as confirmation only

#### Scenario: The pending release has unexpected file-set evidence

- **WHEN** preview or the last check under lease finds a foreign entry, a missing or damaged backup, or incorrect permissions in the unsealed transaction directory
- **THEN** recovery refuses before changing any control file, witness, registry or recovery evidence

#### Scenario: The pending transaction no longer matches the approved direction

- **WHEN** the current file-set evidence supports finalization but the invocation was approved to roll it back, or vice versa
- **THEN** that invocation stops without taking the other direction

#### Scenario: The user edits the declaration after the local transaction settles

- **WHEN** recovery resumes a committed release after later manifest and lockfile edits
- **THEN** it leaves those edits and installed data unchanged

#### Scenario: One registry has already settled

- **WHEN** one registry has already settled and another still has matching selected records
- **THEN** recovery settles the remaining selected records and preserves unrelated registry changes

#### Scenario: An original registry cannot establish settlement

- **WHEN** active recovery cannot qualify an original registry or encounters a contradictory selected record
- **THEN** it stops the release and retains the journal without undoing already-settled changes

### Requirement: Restore State for the recorded release phase

For an active [v29 release](../durable-management-formats/spec.md#requirement-retain-exact-state-bytes-for-one-management-release), daem SHALL confirm the local State result and its parent are durable before moving `local/ready` to `local/committed` without replacement. Recovery SHALL verify a clear file-set fence and the single phase file before relying on it. Do not reverse a committed release on cancellation or a later error.

`ready` requires the pre-release State and unchanged selected claims. `committed` requires the released State and permits only the remaining recorded reductions in the original registries. Retained State and recorded absence apply to both phases. Check all selected stores before effects. Confirm persistence of the phase and required State or absence before changing registries or retiring the journal.

Only `recover` may repair the interrupted release. It SHALL confirm a match without rewriting it. For a missing required file, recreate the selected exact bytes at `0600` only on proved absence in the verified existing parent. The only permitted replacement is undoing the exact proposed image under `ready` before retirement preparation. Guard the observed file identity and preserve supported metadata. Refuse an unexpected file, link, unprovable absence or conflicting authority. Never derive lost bytes from the manifest, lock, host or registry.

The human and JSON previews SHALL identify the selected State action (confirm, recreate or undo) and whether management stays or ends. Execution SHALL honor that distinction. Check the approved action and phase, original entry, leases, protection and evidence immediately before writing. Do not switch actions within the invocation. Active v28 and v29 releases block ordinary re-entry and missing-State ownership release. Direct the user to recover the recorded operation with its original selection.

#### Scenario: The replacement reached disk before the phase rename

- **WHEN** an uncommitted release still has `ready`, the original claims and the exact proposed State
- **THEN** recovery can undo that replacement and keep the old management

#### Scenario: State is missing before commitment

- **WHEN** a release that recorded an existing State has `ready` and the original claims but State is now absent
- **THEN** recovery selects recreation of the original bytes and keeps the old management

#### Scenario: State disappears between registry writes

- **WHEN** the release committed, one registry settled and the other still has the selected old facts
- **THEN** recovery recreates the released State, confirms its persistence and finishes only the outstanding reductions
- **AND** it preserves unrelated claims, later declaration edits and installed content

#### Scenario: An existing file appears before recreation

- **WHEN** the approved recovery would recreate missing State but a file is present at the final absence check
- **THEN** stop without replacing it, even if its contents match the required image
- **AND** a new invocation can confirm a match without another write

#### Scenario: State was retained rather than replaced

- **WHEN** the release kept State unchanged and the file disappears while the journal is active
- **THEN** either phase selects the same exact bytes but only `committed` permits registry reductions

#### Scenario: An old release records only a digest

- **WHEN** a settled v28 file-set no longer supplies the missing State image
- **THEN** recovery retains the active journal and refuses to guess the bytes or release outstanding claims

### Requirement: Use the recorded Codex destination to settle interrupted work

Daem SHALL recover interrupted Codex work only using its recorded destination authority. A changed ambient or manifest home is not a substitute. Preserve an unlocated pending carrier record rather than inferring settlement from a different or unproven home.

#### Scenario: The operator selects a new home after interruption

- **WHEN** an interrupted operation has a recorded Codex destination and the current selection differs
- **THEN** recovery uses the recorded authority subject to its qualification requirements

### Requirement: Recover the handoff without granting new management

[Release recovery](#requirement-recover-a-common-management-release-without-replaying-host-changes) SHALL settle only the recorded handoff. It cannot adopt, remove or update installed outputs, replay completed work, or start the remainder of an interrupted apply. Preserve the evidence needed to distinguish an unsettled effect from a refused one. Requalify any new management request in a separate invocation.

#### Scenario: The recipe is active again before recovery

- **WHEN** the local release committed, a registry still needs settlement, and the user now requests management again
- **THEN** recovery finishes only the original reductions, preserving later declaration edits and unrelated claims
- **AND** a subsequent apply checks the current eligibility for entry, without using the old claim

#### Scenario: An apply stopped before the skill update

- **WHEN** recovery confirms the instruction was released but the approved skill update had not started
- **THEN** it keeps the release and does not update the skill; a new apply must qualify and authorize that work

#### Scenario: A control rename may have reached the server

- **WHEN** a filesystem such as [NFS](../host-mutation/spec.md#requirement-preserve-the-supported-nfsv3-single-client-boundary) reports an ambiguous rename and the release outcome cannot be proved
- **THEN** stop before any follow-on work and retain candidate recovery material
- **AND** neither the error nor an unverified absence permits cleanup, re-entry or an assumption that the write did not happen
