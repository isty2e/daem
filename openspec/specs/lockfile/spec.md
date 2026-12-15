# Lockfile

## Purpose

Record resolved input and realization contracts for later operations. The [lockfile codec](../../../internal/realization/lockfile) owns exact wire grammar, field names and correlations; [contractversion](../../../internal/contractversion/current.go) owns the current version. A lock is not installed-state or runtime evidence.

## Requirements

### Requirement: Resolve a complete lock against the selected declaration

`lock` SHALL normalize the whole manifest, resolve and validate lockable sources, expand groups, and compute authorized repairs. It writes the selected workspace's adjacent lock by default. `add` and `remove` use the same prospective generation and commit with the declaration as one authoring transaction. Preserve compatible Git and immutable S3 choices on regeneration. Resolve new or changed source requests and refresh working inputs. Direct TOML edits and ordinary import do not automatically regenerate a lock. A failed build preserves the prior lock. `lock --dry-run` uses the same synchronization rules without writing a lock or persistent cache and removes temporary resolution data.

#### Scenario: A declaration is removed and the lock regenerated

- **WHEN** a successful lock no longer includes a previously declared skill
- **THEN** the stale lock entry is removed without inspecting or removing the installed output

### Requirement: Advance only selected version choices

`update` SHALL require a compatible lock. Follow moving Git refs and S3 selectors with a previously recorded immutable version and no declared version. Keep unselected inputs. On migration, verify retained legacy key sets against their exact source. Refuse differences. Never accept working edits, apply outputs or rewrite declarations. If the selection cannot be checked completely, refuse without publishing a candidate.

#### Scenario: One source advances and another is unavailable

- **WHEN** a named update advances an instruction and an unrelated source is unavailable
- **THEN** keep that other locked input and report all affected placements of the instruction
- **AND** a whole update that needs the unavailable source fails without a partial lock

#### Scenario: An older lock lacks a floating group revision

- **WHEN** the same moving Git group is still declared but the old lock has no root choice
- **THEN** synchronization must ask for an explicit selection; a whole update can establish the new choice

### Requirement: Keep supply, output projections, and order facts distinct

A lock SHALL order subjects deterministically by entity and subject identities. Exact source facts, including resolved revision and content kind/hash, remain distinct from consumer-specific projections or aggregated host relations. Source paths from the cache are not serialized as artifact identities. Command-only hooks lock canonical contributions on admitted targets, not a source file for the command. Aggregate `key_path` is the canonical non-root JSON Pointer in the current schema; it is not ownership or permission. Host package recognition can produce a `pin_policy`; a version-like tag, range or unknown input does not by itself prove an immutable pin.

Actively managed instructions and skills retain an exact source and the manifest/profile-derived projection set. Physical placements with multiple consumers use the complete canonical set rather than one primary target; destination facts are portable, not machine-expanded paths. Exact permission mode, including mode `0000`, is distinct from omission. Instructions have a non-executable file-use contract and deterministic materialization. A supplied artifact does not waive structural or contextual projection checks. Selector-backed skills retain their declaration provenance; direct entries do not.

#### Scenario: Two targets share one physical skill directory

- **WHEN** two target routes admit the same placement
- **THEN** the locked projection identifies that output and both consumers without choosing a primary target

### Requirement: Lock declared extension order, not current host order

For admitted order classes, daem SHALL lock the class's host-load identity contract, its runtime meaning, and the exact members in manifest order. Classes with fewer than two members are omitted. Class IDs sort independently of member order. Duplicate host identities, dangling or cross-class members, incomplete coverage and changed profile meanings are rejected. Pi runtime precedence and OpenCode config order are distinct contracts. They neither report current sequence nor grant authority to reorder unmanaged content.

Current-lock consumers rederive the context-sensitive identities. If a relocation makes one stale, `status`, `apply`, `refresh` and `probe` refuse until relocking. `lock` can use the previous snapshot for comparison without treating its old path context as current authority.

#### Scenario: Move a workspace with context-sensitive member identities

- **WHEN** a persisted identity no longer matches the current selected workspace
- **THEN** a current-lock consumer refuses and lock comparison can still help regenerate the snapshot

### Requirement: Preserve strict reading and bounded regeneration across schemas

Daem SHALL write schema 9 for every newly generated lock and read valid schema 6, 7 and 8 plans without rewriting them. It translates schema 6 aggregate paths in memory and validates all three older formats under current rules. Schema 7 remains comparable and cannot contain schema 8 membership rows. Invalid UTF-8, unknown keys or facets, invalid identities, missing required correlations or permission data, and unknown versions are not usable as plans. New incompatible wire grammar requires a new version.

Lock generation and admitted transactional authoring can replace schemas 3–6 without requiring a readable body. Retain usable choices from a valid schema 6 plan even when reporting opaque replacement; schemas 3–5 are not plans. Unknown earlier or future schemas are preserved. Only standalone `lock` can rebuild a schema 7, 8 or 9 lock with an intact version header and a malformed TOML body. It revalidates the checked destination and ownership of the write; unreadable files and valid TOML with unrecognized contents are not damaged-body rebuilds. `apply`, `status`, `outdated`, `update` and paired authoring do not rebuild such a lock.

#### Scenario: A current header survives a malformed body

- **WHEN** `lock` validates the intact current header and identifies a malformed TOML body at a safe selected destination
- **THEN** it may preview or write a complete rebuild; ordinary plan consumers still reject the damaged input

#### Scenario: Read a valid old plan and preview replacement

- **WHEN** schema 6 contains a valid locked plan
- **THEN** a current-lock consumer can read it without writing, and standalone lock can generate a replacement without reporting a comparison against the old body

#### Scenario: A schema 7 lock has an unfamiliar field

- **WHEN** a schema 7 file contains valid TOML with an unknown field
- **THEN** neither standalone lock nor paired authoring replaces it as an opaque legacy file

### Requirement: Distinguish a complete locked key set from a partial one

For new locks, daem SHALL verify the complete set of active key projections for the declared source, grammar, placement and exclusions independently of later working edits. Validate the prior set before contracting it offline. Preserve the existing exact checks where older locks need them. If older evidence cannot distinguish a lost projection from a new addition, require relocking for the affected work.

#### Scenario: A projection is missing from the lock

- **WHEN** a key was active at lock time but its projection is missing on read
- **THEN** daem refuses the inconsistent lock rather than treating that key as a later addition
- **AND** a verified empty set remains usable without reading the source solely to prove it is empty

### Requirement: Retain selector membership separately from installation authority

A schema 8 or 9 lock SHALL identify each expanded skill and its selector declaration exactly once. An active skill retains its correlation on the exact Supply subject. A fully inactive member carries only its skill identity and the declaration identity, with no Supply or output projection. Reconstructing the group checks the declaration, selector and direct declarations without listing the source. Membership alone cannot activate a skill. Schema 9 also records each root request, its selected revision and the discovery digest. Verify member correlation and key expansion when reading. Never infer a moving root revision from a legacy child.

#### Scenario: All selected members are inactive

- **WHEN** a selector matches children but none has a managed target
- **THEN** the lock records their membership without pinning their contents, and consumers can distinguish the group from a missing expansion

#### Scenario: A target becomes active again

- **WHEN** the current recipe requires a managed target for a member recorded only as inactive
- **THEN** the locked expansion is refused until the user regenerates the lock with the active source and placement

### Requirement: Preview the lock from the selected files without settling recovery

`lock --dry-run` SHALL validate the selected manifest and resolve its sources, then compare the candidate with the lockfile as it stands where comparison is available. It does not consult the selected workspace's local recovery records to admit the preview, settle a transaction, or update the persistent source cache. Legacy user-state and shared metadata checks still apply. The preview does not qualify a later lock write.

#### Scenario: An earlier declaration write stopped between the two files

- **WHEN** the visible manifest and lockfile are independently readable but a local record remains for an unfinished update
- **THEN** lock preview uses the visible files and leaves them and the record in place

### Requirement: Do not convert source identity into output authority

The lock SHALL describe resolved inputs and admitted projections, not current output, cache ownership or execution readiness. Apply refuses host mutations whose physical path equals, contains or is contained by a local source consumed by the manifest. A lock write is also refused if its destination would overwrite the manifest or a source. The content compared by exact Supply can include executable class; managed content may still be current after only that source fact changes.

#### Scenario: A local source overlaps an output

- **WHEN** an apply mutation would edit a consumed local source or its containing tree
- **THEN** daem refuses it instead of relying on the already captured source identity
