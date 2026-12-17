# Mutation authority

## Purpose

Define the evidence that makes a planned effect legal and keeps it within the selected operation. The [operation plan](../../../internal/operationplan), [recovery gate](../../../internal/recoverygate), and [mutation revision checks](../../../internal/effect/mutation) implement those boundaries.

## Requirements

### Requirement: Bind effects to the selected work and current authority

Before its first external or visible effect, an operation SHALL qualify the selected paths and routes, acquire the applicable leases, and reserve sufficient physical work for reachable effects. Refuse before effects if the reservation cannot fit the applicable limits. Compare physical conflicts as well as logical owners; declared path spelling, an unrelated lease, or a current observation alone does not authorize a write. For branches proven to be mutually exclusive, the current compiler can reserve the maximum in each work category rather than adding up the demands of those branches.

Revalidate the applicable declaration, lock, destination, project root, permission and storage evidence at the operation's boundaries. This includes post-effect or pre-publication checks where a change could invalidate a continued effect or durable successor. Do not broaden approved work, use an exhausted reservation, or reconstruct a spent reservation from an earlier plan. Compensation for an already attempted effect uses the owning operation's evidence.

Replanning may account for the effects of a completed, approved phase. It must still match the authorized remaining work, fit the reservation and preserve the applicable effect order. A package command does not authorize changes to the rest of the plan. A cleanup-only recovery requires only recovery-root authority and does not borrow the active operation's host, state, or lock authority. See the Operation-Safety compiler in the [LikeC4 model](../../../architecture/model.c4) for the internal plan identities.

Cancellation or lost authority prevents later forward effects. Preserve a completed effect, a known process attempt or an uncertain publication as such; a later barrier failure does not establish that no effect happened or make a retry safe.

#### Scenario: A package command changes the remaining protected work

- **WHEN** an independently requested package changes the protected native work that remains after its command, or that work no longer fits the reservation
- **THEN** daem stops before the newly proposed effects and retains the known command outcome

#### Scenario: A Pi entry changes after a management-only upgrade was approved

- **WHEN** the selected address, ownership, recorded baseline or live entry no longer matches the evidence for the approved transition
- **THEN** stop before replacing the management row. Approval does not extend to editing the document, taking ownership or changing a package

#### Scenario: Approval includes the deletion of a different Pi entry

- **WHEN** the operator approved a record upgrade and the ordinary removal of a sibling in one document
- **THEN** recheck the retained entries in both formats, removal authority, expected document and ownership under the same leases. Capture the actual before and after images. A changed sibling cannot turn that approval into a replacement of the retained entry
- **AND** if the operation is interrupted, qualify recovery against the recorded projections, State and claims, without rebuilding intent from the manifest. Recovery cannot write a retained entry merely to finish its conversion

#### Scenario: The omitted sibling is already absent

- **WHEN** an approved Pi record upgrade accompanies retirement of an already absent sibling and no entry needs deletion
- **THEN** record both changes against the same unchanged file and mode. Verify the old and new State for the retained subject and the departure of the absent sibling. Neither change grants permission to write the document

### Requirement: Keep the state-directory and recovery barriers independent

Authoring, local adoption and release, import/init publication, prepared MCP probe execution, apply and refresh SHALL recheck the applicable journal and file-set barriers before their effects. Report each independently. A shared-data conversion fence is separate from both. A selected operation may compensate its own work after forward effects stop.

#### Scenario: State directory evidence changes

- **WHEN** a previously absent StateDir appears unexpectedly
- **THEN** report `stale_snapshot`
- **AND** if a bound directory or mount is lost or replaced, report `file_set_access_unprovable`

#### Scenario: Inspect without write authority

- **WHEN** a command is read-only
- **THEN** use its own admission rules without granting writer authority. [Interrupted operations](../interrupted-operations/spec.md#requirement-keep-declaration-transactions-and-journal-authority-separate) specifies what apply and lock may clear and what needs the owning recovery command.

#### Scenario: An unrelated active journal exists during lock generation

- **WHEN** only the selected lockfile is to be generated and the applicable file-set barrier is clear
- **THEN** that journal does not require lock generation to perform recovery

### Requirement: Record freshness evidence at the granularity of the operation

An operation SHALL observe the facts needed to detect stale authority. Required-absence checks do not traverse a newly appearing entry. Directory inventories that require only names and kinds do not read descendant contents. When complete directory content is needed, one tree allows 100,000 descendants, 64 descendant-directory levels and 4 GiB of regular-file bytes. Each observation pass, including incremental observations, allows 400,000 descendant entries and 16 GiB of regular-file content.

Initial capture and freshness checks use the same limits and honor cancellation in enumeration and streaming. Overflow is a resource failure, not a partial, identity-only or timestamp-only proof. A single complete file, a required absence or an immediate listing does not inherit the per-tree byte limit. Declaration artifacts, host inventories and physical recovery work have their own limits.

#### Scenario: Complete-content revalidation exceeds its bound

- **WHEN** a replacement requires the old directory's full content and revalidation cannot capture that content within its limits
- **THEN** the visit does not establish a matching revision or permit that replacement
