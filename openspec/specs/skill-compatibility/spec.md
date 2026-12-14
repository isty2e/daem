# Skill compatibility

## Purpose

Keep target-specific loader compatibility separate from the validity of a skill artifact. Permit small, replayable transformations only when the declaration opts in.

## Requirements

### Requirement: Check the artifact before interpreting its metadata

A normal skill artifact SHALL be a directory with an exact uppercase `SKILL.md` that is a regular, non-symlink file. The [compatibility loader](../../../internal/supply/compat/skill) accepts up to 1 MiB before newline, BOM or YAML processing. The limit also applies to casing candidates and repaired bytes, not to every file in the artifact. Oversized input produces `skill-document-too-large`, not truncated metadata or a partial repair.

#### Scenario: A lower-case document exceeds the raw budget

- **WHEN** an opt-in skill has a repairable filename spelling but that document is over the compatibility limit
- **THEN** the casing option does not bypass the budget

### Requirement: Check selected target policy without turning warnings into refusals

Daem SHALL check the `---` frontmatter envelope using the [YAML reader](../../../internal/supply/compat/skill/frontmatter.go) and the selected [compatibility profiles](../../../internal/supply/compat/skill/profile.go). The reader accepts an empty envelope or a YAML mapping and rejects duplicate top-level fields. Input BOM and line endings are normalized for parsing. `name` and `description` are strings when present; empty and null values count as missing. Codex, OpenCode, Pi and Antigravity CLI require both; Claude Code requires frontmatter but a missing description is a warning. Missing required fields and other selected-profile errors block a lock unless an admitted repair resolves them. They do not permit a partial authoring write or a host mutation. Fields not recognized by the selected profile produce compatibility warnings, not lock refusals.

OpenCode requires the name to match the installed directory, match `^[a-z0-9]+(-[a-z0-9]+)*$`, and not exceed 64 characters; the description is limited to 1,024 characters. For Pi the name format and those lengths are warnings, not blockers. Pi does not require the name to match the installed directory.

#### Scenario: Claude Code has frontmatter without a description

- **WHEN** the Claude Code profile receives otherwise valid skill metadata without a description
- **THEN** diagnosis can recommend a description without refusing the lock for its absence

#### Scenario: OpenCode has a nonmatching installed name

- **WHEN** an OpenCode skill's frontmatter name and installed directory name do not match
- **THEN** daem checks the selected OpenCode policy rather than applying a more permissive profile from another target

### Requirement: Generate repair only for an opted-in lock

Daem SHALL generate repair only during lock generation, including prospective authoring locks, for a declaration with `compat_repair = true`. Preview can disclose a repair without publishing it. A group passes the policy to each child; the recipe belongs to that child's locked input/output. Doctor and other non-generating paths can diagnose mechanical versus manual repair but do not infer a new recipe for replay.

The [repair registry](../../../internal/supply/compat/skill/repair) owns the exact operations: the admitted `skill.md`/`SKILL.md` rename, exact recorded byte replacement, and exact edit of a string in existing frontmatter. Every operation needs identifiable before and after states. Missing descriptions cannot be generated; semantic, lossy, script, asset and reference changes remain manual. Name repair cannot guess an OpenCode install name that daem does not control. Diagnostics distinguish `repairability=mechanical`, with the opt-in next step, from `repairability=manual`, with the needed source edit.

For each opted-in skill with at least one managed target, daem SHALL generate a single artifact for all installations. A declared target contributes a mechanical repair if it needs the edit and passes its compatibility checks after repair, even when that target is excluded from management. A target that still needs a manual fix cannot justify an edit. Every managed target must accept the result. An excluded target cannot block the lock or add an installation.

At fixed source identity, declaration and compatibility rules, changing which targets are managed SHALL preserve the repair recipe and output identity while at least one managed target remains and the lock succeeds.

#### Scenario: An opt-in has no fully determined repair

- **WHEN** the source needs an author-written description or other semantic edit to meet a managed target’s profile
- **THEN** lock reports the manual blocker rather than writing generated prose or inventing a new recipe operation

#### Scenario: A declared target needs a name change

- **WHEN** an opted-in skill installed as `oracle` declares Codex and OpenCode, and changing `name: legacy` to `name: oracle` satisfies both profiles
- **THEN** locking for Codex alone after excluding OpenCode produces the same repaired skill as locking for both
- **AND** the lock has no OpenCode installation while that target is excluded

#### Scenario: A name change would not suffice

- **WHEN** the same skill has a 1,025-character description and OpenCode is excluded
- **THEN** the Codex lock keeps `name: legacy` because OpenCode would still reject the description
- **AND** a lock with OpenCode managed fails

### Requirement: Replay the stored transformation and verify its identities

The lockfile SHALL retain original exact source identity, ordered versioned recipe and digest, and exact repaired identity as separate facts. The [recipe codec](../../../internal/realization/lockfile/repair_conversion.go) defines the wire fields and byte encoding; [locked subject validation](../../../internal/realization/lock/locked_subject_contract_validate.go) checks identity, algorithm, and execution-domain agreement. Unknown or inconsistent records are rejected rather than repaired in memory. The transform and recipe refer to the same input and output, and the locked exact Supply is the output. Replaying or reversing an operation must check the recorded state at every step; operation order matters.

Repair replay checks exact normalized paths, file/directory kinds, bytes and recorded modes. It does not promise to preserve inode identity, links, ownership, timestamps, ACLs or other xattrs. `apply` installs the verified repaired artifact, and `status` evaluates that artifact rather than the unrepaired upstream bytes. Replay uses recorded source facts and no fresh inference from floating upstream content. Source integrity and the installed-content baseline are separate checks; an installed mode change does not by itself change its installed digest.

#### Scenario: Original bytes no longer match a stored recipe

- **WHEN** a locked repair's source identity or operation precondition fails verification
- **THEN** daem reports stale or corrupted evidence instead of trying a new repair or installing unverified bytes
