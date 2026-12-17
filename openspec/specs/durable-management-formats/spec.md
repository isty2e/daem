# Durable management formats

## Purpose

Define how to interpret recorded management and recovery evidence across compatible versions. The [statefile codec](../../../internal/assurance/statefile), [output registry](../../../internal/output/ownership/store), [carrier registry](../../../internal/effect/storage/carrierclaim), [journal codec](../../../internal/effect/journal/record) and [file-set codec](../../../internal/effect/fileset) implement the exact field, ordering and encoding rules. Manifest, lock, CLI and durable data versions are independent. [State image tests](../../../internal/assurance/statefile/image_codec_test.go) cover mixed baselines and version selection; [file-set tests](../../../internal/effect/fileset/reference_test.go) cover reference-image validation and older-reader refusal.

## Requirements

### Requirement: Select the statefile encoding from the facts it must retain

Daem SHALL distinguish installed baselines, native document commits, pending carrier operations, claims and bounded attempt history. For each subject, target, scope, operation kind and route ID keep the latest recorded host-route attempt, regardless of request hash. Process outcome and post-attempt working-directory authority are separate. Diagnostics do not establish current installation or runtime readiness.

#### Scenario: Choose a statefile encoding

- **WHEN** daem writes a snapshot
- **THEN** choose the first applicable row by recorded facts, including [script evidence](#requirement-preserve-script-evidence-independently-of-file-management), rather than the highest version:

| Statefile contents, in precedence order | Without recorded statefile location | With recorded statefile location |
| --- | --- | --- |
| An encoded `hook_asset_evidence` or a script row with `prepared_targets` and `legacy_targets` (including empty arrays) | v22 | v23 |
| A hook asset retained for a released handler | v20 | v21 |
| Recorded ordinary Codex output home, plugin claim home, or pending operation home | v18 | v19 |
| Copied-skill shipped path membership | v16 | v17 |
| Installed-content digest without membership | v14 | v15 |
| Legacy baselines with selected Claude global hook settings path | v12 | v13 |
| Other state using legacy baselines | v10 | v11 |

Statefile v20 and v21 require at least one managed hook asset with `retain_installation: true` and no fact requiring v22/v23. Earlier formats cannot represent retention. When management ends, daem leaves a retained file in place. A replacement or later fresh takeover does not inherit this flag.

One snapshot may include both installed and older digests. Statefile v10 introduced RFC 6901 `key_path` for aggregate contributions. V8 and v9 remain readable without a rewrite; the v8 reader translates the old combined process/working-directory reason. A recorded lookup location is distinct from the filesystem comparison identity. Existing usable legacy files may keep their encoding; files may have different versions, but one registry uses one encoding.

The optional `native_document_commit` advances only on a real native file mutation that would otherwise leave recorded state unchanged. It distinguishes rollback from finalization. A no-op does not advance it.

#### Scenario: A native replacement restores the value already in state

- **WHEN** the host file needs a real mutation but state would otherwise compare equal
- **THEN** the committed state carries a new native document commit distinguishable from the before-state

#### Scenario: A shared script outlives its last managed hook

- **WHEN** daem gives back a handler with a confirmed use or [possible current reference](../hooks/spec.md#scenario-release-a-possible-reference-while-another-user-remains), another confirmed managed user remains and the installation itself is not being returned
- **THEN** record retention on that installation and preserve the surviving users even if the target list stays the same. Retention records a duty, not a new user or a verified input
- **AND** when management later ends, leave the retained file in place. Ordinary departure can leave outstanding demand or preparation. Once no installation needs retention, the next write selects the encoding for the remaining facts

### Requirement: Keep registry versions and reference roles independent

The output registry SHALL distinguish whole-path and native-key claims from document bindings. Output v4 separates those facts; v5 also records qualified lookup locations. Populated v2 and v3 remain readable without rewriting them; the next state-changing write using the legacy physical format upgrades them to v4. Output v2 key paths represent literal slash-separated segments, not JSON Pointer escapes. Carrier registries use v2 or the owner-located v3. A recorded Codex claim home selects v4 or the owner-located v5. A claim's Codex home is separate from its State owner reference. A carrier claim is not a document binding or an output claim. A comparison identity alone is not a filesystem locator.

Accept retired statefile v7 only when all seven known fact arrays are present and empty (`managed_paths`, `managed_aggregate_contributions`, `pending_carrier_installs`, `pending_carrier_removals`, `managed_carrier_claims`, `delegate_attempts`, `host_route_attempts`). Accept a retired output or carrier registry v1 only with present empty `claims`. Reading an empty retired artifact does not rewrite or delete it; an admitted state-changing write may replace it with the applicable supported encoding. Never synthesize missing filesystem witnesses for populated old artifacts by changing their version numbers. When the original writer can safely settle recovery and remove its own managed outputs through ordinary remove/apply, that retirement can precede re-declaring, locking and applying them with a current writer.

#### Scenario: An old registry contains a claim but lacks a current witness

- **WHEN** a v1 registry contains a claim rather than a present empty array
- **THEN** daem refuses authority rather than treating the registry as empty or upgrading its claim by inference

### Requirement: Preserve durable facts when choosing an encoding version

When adding a durable fact or changing the meaning of a recorded value, daem MAY keep the encoding version only if every earlier reader that accepts that version and can encounter the record either interprets it correctly and preserves its facts on any rewrite, or rejects the record before using it for mutation or recovery.

If an affected reader meets neither condition or its behavior cannot be established, daem SHALL choose a new version that the affected readers reject. A new version can also make a refusal report an unsupported format instead of an unknown field or value. A matching version number does not establish downgrade compatibility.

Pi pin transitions added `pending_pin` to claims without changing statefile v9 or carrier claim registry v2. When `apply` loads those records, the readers immediately before the change (`bc215a13^`) reject `pending_pin` as an unknown field and `pin_transition_observed` as an unsupported provenance value. This example establishes the behavior of those readers only. Use a binary that understands the recorded facts rather than editing the record to bypass refusal.

#### Scenario: An earlier reader would drop a new fact on rewrite

- **WHEN** a new fact must survive rewriting and an earlier reader would accept the unchanged version but discard the fact
- **THEN** write the record with a version that reader rejects

### Requirement: Use the journal format that supports its recovery obligations

Recovery SHALL interpret the recorded evidence with the matching codec, independently of the current physical statefile encoding. Ordinary format 15 uses canonical Snapshot v10 for its recovery fingerprints. Current readers recognize ordinary v15, v18, v20 and v23, and native v16, v17, v19, v21, v22 and v24. Native v16 is an older selected-document variant; v17 binds native host documents and roots.

| Required evidence | Current ordinary encoding | Current native or mixed encoding |
| --- | --- | --- |
| Baseline form without the obligations below | v15 | v17 |
| Recreation of an ordinary projection root deleted by the operation | v18 | v19 |
| Installed-content evidence, including applicable separate tree restoration modes | v20 | v21 |
| Whole-file configuration permissions that require the newer native rule | — | v22 |
| Claim release for a global contribution already confirmed absent | v23 | v24 |

Choose the applicable form covering combined obligations, not merely the newest version. The whole-file permission form lets rollback preserve a surviving file's permissions and use the recorded before-mode when it has to recreate the file. Apply the [durable fact compatibility rule](#requirement-preserve-durable-facts-when-choosing-an-encoding-version) to new recovery obligations. Native management release journals use a separate release-only record in v17, or v21 for installed-content evidence. Current daem blocks every pre-v15 journal and neither adopts nor rewrites it.

If using the writer of a v10 Linux journal, independently establish that capture was in the current boot and that no relevant filesystem was unmounted or remounted. That writer can accept a reused legacy mount witness. If continuity cannot be established, preserve the journal, backups and host state rather than using the older binary to bypass refusal. Other historic recovery and state retirement guidance belongs in [Troubleshooting](../../../docs/troubleshooting.md#pre-10-durable-authority-schemas).

#### Scenario: An older reader cannot recreate a deleted settings file

- **WHEN** an interrupted removal records the newer projection-root restoration format
- **THEN** that reader refuses the journal instead of offering an incomplete rollback

#### Scenario: A previously managed global contribution is already absent

- **WHEN** an interrupted apply records an absent global contribution's retirement and claim release
- **THEN** recovery uses the corresponding v23 or v24 format, including any other required recovery evidence
- **AND** a reader without support for that format refuses the journal

### Requirement: Verify selected file and skill journals

The journal inventory recognizes v26 for affected members of copied skills and v27 for selected instruction and hook-asset files. Both bind placements and before/after State fingerprints.

The publisher SHALL reopen the exact committed directory, match the record fingerprint and verify the size and SHA-256 digest of each listed image before returning a usable journal. It publishes only the journal. `daem recover` refuses active recovery of either format.

#### Scenario: A published image has the right size but the wrong digest

- **WHEN** the journal directory has been committed and a listed image fails verification on reopening
- **THEN** the publisher reports the commit outcome and the verification error, leaves the committed journal in place, and returns no usable journal

### Requirement: Bind a common management-release record to its phase file

New common management releases SHALL use v29. The record binds one operation, its State owner and namespace, the State transition and the selected old registry facts. The manifest and lock are inputs only. The v28 reader keeps its original local file-set and registry contract. Neither version grants authority to change installed outputs.
Carrier claims SHALL use the fixed carrier registry v5 row encoding.
Before staging with `local/ready`, the publisher SHALL qualify the selected inputs and verify the record is readable.
The reader SHALL require exactly one owned `0600` witness in `local/`, named `ready` or `committed`, with the record fingerprint.
`recover` SHALL use the recorded version to settle only this release. A v29 release has no separate file-set transaction or cleanup seal.

#### Scenario: Stop managing installed paths without other work

- **WHEN** `apply` runs an approved release of instructions or copied skills with no other effects
- **THEN** the v29 record binds the State replacement and any selected global claims to that approval
- **AND** installation paths and their contents stay unchanged

#### Scenario: The retained witness does not match the record

- **WHEN** an active v28 or v29 journal contains a phase file with a different fingerprint
- **THEN** the journal cannot select a local phase or authorize a registry reduction

#### Scenario: A release precedes adoption of an independent output

- **WHEN** apply publishes the release record before the proposed adoption
- **THEN** its scope covers only the release; recovery cannot infer approval for adoption from the record or a new lock

### Requirement: Resume cleanup of a settled management-release file-set

The v28 executor SHALL confirm terminal control files and the witness are durable before recording a cleanup seal in StateDir. The seal binds the exact format-3 marker and backups to the terminal phase and the retained witness. Recovery may remove only the matching evidence that remains. Confirm that both the evidence directory and the seal are durably absent before settling registries or retiring the journal.


#### Scenario: Recovery cannot confirm a restored control file

- **WHEN** the control file has the recorded before-content but recovery cannot confirm its persistence
- **THEN** the matching marker remains available for retry

#### Scenario: Local cleanup stops after removing the marker

- **WHEN** a retry finds the matching cleanup seal and terminal witness but not the original format-3 marker
- **THEN** it can finish clearing the proved file-set evidence without replaying control writes, before continuing the release

### Requirement: Retire a settled common management-release journal as a unit

After local settlement the executor SHALL verify any recorded State for the proved phase before registry effects and retirement, without rechecking later manifest or lock edits. In v28, settle the file-set and its cleanup before relying on the witness. Prepared v28 retirement does not replay effects. In v29, [qualify and restore State](../interrupted-operations/spec.md#requirement-restore-state-for-the-recorded-release-phase) when needed. Retire the record, witness and all retained images together only after settlement.

Prepared retirement SHALL require terminal registry facts and SHALL NOT repeat registry changes. While the journal is still active, v29 can recreate a missing required State file even at this point. After the directory moves to retirement residue, only cleanup is permitted.

#### Scenario: The recorded State changes after the local commit

- **WHEN** a surviving State differs from the image recorded for the committed phase
- **THEN** the active release stops without changing either registry or retiring the journal

#### Scenario: An original registry is unavailable during cleanup

- **WHEN** the v28 or v29 journal has become retirement residue and an original registry is unavailable
- **THEN** cleanup can finish without reading or modifying that registry or State

#### Scenario: State disappears after preparation but before the directory move

- **WHEN** an active v29 journal still has all its images, retirement is prepared and the original registries confirm settlement
- **THEN** recovery can recreate missing State for the proved phase and retire the journal without rewriting either registry

### Requirement: Retain exact State bytes for one management release

Before changing State or registry facts, the v29 publisher SHALL durably publish and reopen the complete private journal with `local/ready`. For replacement, store the original bytes in `state.before` and the proposed bytes in `state.after`. For retention, store only `state.before`. For proved absence, record that fact and store neither file. The record SHALL bind each required image by its role, byte count and SHA-256. Each image is subject to the Statefile limit. Include these files in capture, recovery and retirement work bounds.

The active reader SHALL verify the exact layout, original authority, phase file and every required image, including the image not selected for restoration. Require owned regular `0600` image files in the private `0700` journal directory. Missing, surplus, misbound or damaged evidence blocks settlement. Do not expose image contents in results or diagnostics.

#### Scenario: The original file has noncanonical whitespace

- **WHEN** the release will replace a valid State whose bytes differ from a fresh serialization
- **THEN** `state.before` contains the exact original bytes

#### Scenario: A committed journal has lost its before-image

- **WHEN** `local/committed` and `state.after` match the record but the required `state.before` is missing
- **THEN** recovery refuses without changing State, registry facts or the active journal

#### Scenario: A registry-only release starts with no State

- **WHEN** the publisher proves State is absent and a selected registry reduction is needed
- **THEN** the journal records absence explicitly and neither phase requires a synthetic State file

### Requirement: Bind interrupted file-set transactions to the recorded variant

A recovery route SHALL use the reader for its recorded file-set format. Match paths and recorded evidence, not the original command line. Preserve formats 1 and 2 for the corresponding writer. Do not interpret them as format 3.

#### Scenario: Select a recovery binding

- **WHEN** the record identifies a current variant
- **THEN** require its evidence:

| Format | Recovery binding |
| --- | --- |
| 3 | The record retains before-images and after-state evidence. Ordinary authoring retries require every recorded target to belong to the caller’s allowed paths. Policy edits cannot settle a legacy combined release covering State or a registry. Declaration-only recovery and completed-pair cleanup require the exact pair. User-state migration qualifies its exact target set. Native and v28 common management releases match the journal's target and image evidence. |
| 4 | Capture recovery matches the complete selected target set. Where required, the record retains one sized and hashed commit-point after-image bound to its target. |
| 5 | Shared metadata conversion recovery matches the qualified publication intent and marker revision. The marker binds the intent by size and hash; the intent records the before/after target facts. |

#### Scenario: Qualify restoration

- **WHEN** a recovery may need to restore targets
- **THEN** compare each target's recognized before/after content. Permissions alone do not make a manifest/lock pair a third version. Leave files and evidence intact on an unrecognized value, wrong namespace, invalid image or out-of-authority path.
- **AND** verify type, size and hash of restore inputs before writing. Do not restore a target already at its verified before-state.

#### Scenario: Decide the phase of a containing operation

- **WHEN** later effects depend on a format-3 commit point
- **THEN** settle the exact file-set first. Compare the independently selected entry with distinct Before and After images by presence, digest and permissions. Marker absence alone proves neither phase.
- **AND** if the last write creates a new `0600` file outside the disposable evidence, Before requires absence under its verified immediate parent
- **AND** if the operation moves an existing commit-point file, qualify both selected sibling names and the one exact owned image first. A foreign image, both names or neither name does not select a phase.
- **AND** on rollback restore the earlier name without deleting that image. Confirm the selected name is durable before clearing the marker.

#### Scenario: One declaration file contains a third version

- **WHEN** an interrupted file-set contains a manifest or lockfile matching neither recorded version
- **THEN** its owning recovery route refuses rather than replacing the unrecognized edit

#### Scenario: A file-set retains State and commits through a separate file

- **WHEN** a file-set retains State and creates an independently qualified commit-point file
- **THEN** the file does not establish a phase while the file-set fence is pending
- **AND** once the file-set settles, the exact file establishes After and its verified absence establishes Before

### Requirement: Bound storage evidence without turning it into partial authority

Daem SHALL create statefile, journal and registry records with `0600`. For an existing record, changing ordinary permissions alone does not invalidate it or reset those permissions on the next write. The applicable reader requires a stable regular file owned by the invoking user and refuses final links, special files, replacement during reading and oversized content. Keep durable records where only trusted users can write them. Declaration artifacts have their separate [stable referent rules](../workspace-selection/spec.md).

Durable JSON records use the exact ASCII `lower_snake_case` schema fields, not case-insensitive aliases. Reject unknown fields, missing required fields and null where the format does not admit it. An unknown newer statefile, registry, journal or file-set version is refused without rewriting or deleting it; use a reader that supports the version rather than applying the old-format retirement procedure.

| Evidence or document | Current limit |
| --- | --- |
| Manifest or lockfile, including physical read, decode and generated output | 64 MiB each |
| Metadata transaction target image or restored backup, before or after | 64 MiB each; 8 targets; 256 MiB total captured before-images |
| Statefile, carrier registry and output registry content | 16 MiB each |
| Recovery journal | 64 MiB |
| Individual regular-file recovery backup | 128 MiB |
| Managed Hook or MCP host document at observation, editing, recovery or codec output | 4 MiB |
| Hook document structure | 256 events, 4,096 groups, 4,096 handlers; 256 bytes per event name |
| Immediate recovery-root inventory | 4,096 entries |
| Journal directory inventory | 100,000 entries |
| One retirement control | 64 entries, no descendant directories, 1 MiB of regular-file content |
| Managed directory snapshot | 100,000 entries, 64 descendant-directory levels, 4 GiB of regular-file content |

Oversized state is refused before planning; oversized journals and backups are refused before covered mutation. Check generated evidence before publication. These bounds do not turn unfinished discovery, validation or backup into success. [Mutation revision bounds](../mutation-authority/spec.md#requirement-record-freshness-evidence-at-the-granularity-of-the-operation) and [recovery work budgets](../interrupted-operations/spec.md#requirement-qualify-every-removal-intent-before-retirement) cover work across observations and effects, not just serialized byte sizes.

#### Scenario: Serialized successor state exceeds the limit

- **WHEN** new state cannot be encoded within its limit
- **THEN** do not publish a truncated record or present it as a durable successor

### Requirement: Preserve recorded and unrecorded Codex location facts distinctly

Daem SHALL preserve the exact location authority of located Codex management facts in durable records. A reader preserves legacy facts with no recorded home as unlocated. Conversion and unrelated writes do not assign them a home, drop them, or use them as evidence that a newly selected home is owned.

#### Scenario: Another owner writes the shared carrier registry

- **WHEN** a registry contains an unrelated unlocated Codex claim
- **THEN** the write preserves that claim and does not attach it to the writer's selected home

### Requirement: Preserve script evidence independently of file management

Statefile v22 and v23 SHALL store the input addresses verified for the managed handler’s current command. The managed installation owns its baseline, preparation, unattributed older targets and retention. Validate each record and their common State owner. A handler can retain an address without a managed file there. Neither a substitution nor a path row establishes that a request settled in this operation.

#### Scenario: Record an installation without copying the handler population

- **WHEN** a script enters management or daem writes the new form of its path record
- **THEN** keep its portable destination, baseline, permission policy, mode and retention. Include both target arrays below. Use `[]` for an empty set. Neither records consumers or gives authority to act

| Field | Evidence retained on the installation | Reduction while management continues |
| --- | --- | --- |
| `prepared_targets` | Parts of one approved file-only entry still open to withdrawal | The first [acceptance](../hooks/spec.md#scenario-accept-a-request-for-a-prepared-file) during this period of management fulfills the preparation. Otherwise subtract only qualified withdrawals. |
| `legacy_targets` | Targets left from a record that did not identify their role | Account for each target separately through an acceptance there, a qualified withdrawal or the [release rule](../hooks/spec.md#requirement-preserve-hook-and-asset-dependencies-during-deferral). |

- **AND** require sorted, distinct, supported hook targets. Reject missing arrays in the new form, nulls, simultaneous nonempty arrays and any combination with `consumer_targets`. Start a preparation only at entry. Either array can overlap targets with substitution or reference evidence. Validate reductions against the approved transitions, not just the two sets of targets in the final snapshot
- **AND** do not serialize current demand, acceptance events, observed references, selection extent or another copy of the handler evidence on the script. A repair alone changes neither array. Other path kinds keep their own fields and validation

#### Scenario: Read older target lists

- **WHEN** a script row has only the older nonempty `consumer_targets` for target evidence
- **THEN** read it as unattributed `legacy_targets`, with no known preparation. Keep the old form on unrelated writes, including in a mixed snapshot. It does not by itself require v22/v23. Never expand it to hook identities
- **AND** on a continuing installation, convert its row when the target evidence changes or **any** explicit request settles there, even for a target outside the old list. Subtract only the older targets actually accounted for. A merely planned acceptance that waits causes no conversion. Reject a row without either form and new fields in older encodings. Reads need no recipe, lock, live file or rewrite

#### Scenario: A new tool joins an older installation

- **WHEN** the older script row lists only Codex, A’s history is unknown, and a new Claude Code hook B settles with that script
- **THEN** write `prepared_targets: []` and `legacy_targets: ["codex"]` on the script and the verified expansion on B. With no other confirmed substitutions, the old journal identity has Codex and the new one has Claude Code. Neither target replaces the other in inventory

#### Scenario: Record the inputs of one managed command

- **WHEN** daem records `hook_asset_evidence` on a managed hook contribution
- **THEN** encode `substitutions` as a sorted, distinct array of `{subject, destination}` and `complete` as a Boolean. Inherit owner and scope from the handler. Order by subject then portable destination in UTF-8 byte order. One address counts once even when the path occurs more than once. Do not record positions, word boundaries or copies of the command
- **AND** derive the possible addresses from all complete placement suffixes present verbatim anywhere in the decoded command before shell interpretation. Use the scope’s rendered placement, valid asset name, digest segment and final `asset`. This test does not require a right delimiter, a known live root, a manifest or a file row. It proves only possibility
- **AND** reject fields on other contributions, missing members, nulls, duplicates, noncanonical ordering, invalid placements, scopes, subjects or digests and entries outside this possible set. An address in the array is confirmed. An unlisted address is unknown only if it is possible and `complete` is false. Otherwise it is negative

#### Scenario: An older command has incomplete history

- **WHEN** a handler has no evidence field
- **THEN** read an empty set of confirmations. If any address is possible, coverage is incomplete. Otherwise the set is known empty, as for `npm test` or the directory name `hook-assets` alone
- **AND** omit the field exactly when omission reproduces those answers. Reject redundant encodings. With possible addresses, `complete: true` and `substitutions: []` distinguish a known literal from missing history. Use `complete: false` only if at least one possible address remains unknown. When none remains, coverage is complete
- **AND** preserve the distinction on reads, unrelated writes, migration and recovery. Do not certify a command by re-reading it. A verified input to an unchanged older command settles that address only. If two positions could refer to that same address the answer is still per address, not per position

#### Scenario: Change a command without guessing which words survived

- **WHEN** a handler settles in an approved operation
- **THEN** on new management or a change of decoded command bytes, record exactly the addresses verified by the renderer for explicit requests accepted with that handler. Coverage is complete, including for a literal-only command. For adoption verify the rendering against the installed contribution. Validate each acceptance against the exact managed or entering installation
- **AND** on the same continuing managed occurrence with byte-identical decoded command, preserve the prior answers and add only addresses confirmed by new acceptances. Keep unanswered addresses unknown. A proven rename alone preserves continuity. Do not transfer evidence by matching text between handlers or across an intervening command or release of the handler
- **AND** a blocked, filtered or deferred transition preserves the entire prior contribution and its evidence. A file action alone cannot alter them. Ending handler management ends the record. Reassess [references independently](../hooks/spec.md#scenario-distinguish-a-path-from-an-opaque-argument) before relying on a change of evidence

#### Scenario: Handback leaves a recorded address behind

- **WHEN** the user gives back just `guard` at v1 and A remains managed
- **THEN** preserve A’s evidence and drop the file row, including its baseline, both lists and retention. The evidence is valid on its own and alongside a managed v2. Reopening v1 creates a new row without restoring any of the old row’s facts
- **AND** keep the handler evidence through migration and recovery. Changing the command starts a new input set. Ending management of A removes it. Neither change writes a missing path row

#### Scenario: A managed script has no remaining target evidence

- **WHEN** both arrays are empty and no managed handler refers to this installation
- **THEN** preserve the managed row and its baseline. This is a valid result when the last user leaves but another request still needs the file. A missing row, not two empty arrays, means unmanaged. An empty scan never authorizes a change to either array
- **AND** validate owner, asset, scope, placement and destination without inventing a target or requiring a live root. At reconciliation check the [actual users and authority](../hooks/spec.md#requirement-preserve-hook-and-asset-dependencies-during-deferral) again. The record alone establishes neither vacancy nor permission to retire

#### Scenario: Recover a script effect with no confirmed substitutions

- **WHEN** a managed script path is qualified for ordinary or native forward work
- **THEN** protect the exact physical path even without a related tool. Exclude broad host operations only for tools related to the work at this address: confirmed or possible managed users before or after, outstanding or closing preparation or older coverage, and the requests authorizing the file effect. Profile support alone does not select a tool
- **AND** record the sorted distinct `hook_host_targets` separately from the per-image identities on new script entries, including `[]`. Restore the recorded conflict set on rollback and recovery without looking up current commands, declarations or aliases. A script with no related tools still conflicts with another writer of the same file. Keep the original protection rules for historic entries and the separate selected-file protocol

#### Scenario: An operation spans different State encodings

- **WHEN** ordinary or native forward recovery compares an operation with its before and after State
- **THEN** derive each managed script identity from its own image. For an old row use its original `consumer_targets`. For a new row use only the sorted, distinct targets of confirmed substitutions for the same owner, asset, scope and destination in that image. Do not substitute a preparation, legacy coverage, literal paths, accepted requests or a file action’s request targets
- **AND** a retained substitution without a path row yields no path identity. Distinguish this from an existing row with no confirmed substitutions. An empty projection neither authorizes nor forbids a qualified creation or repair. Use a distinct before identity when the projections differ, even at the same address
- **AND** preserve each image’s encoding, evidence and retention, including through v29 release. Read historic journals under their original rules without consulting current recipes or aliases. After the last new fact leaves, select the encoding for the remaining facts. An earlier reader must preserve the facts exactly or refuse before effects
