# Skills and skill groups

## Purpose

Define directory-skill declarations, placement selection and the membership of a locked group. [Skill compatibility](../skill-compatibility/spec.md) governs the content and optional repair. [Managed output](../managed-output/spec.md) defines installation reconciliation and rollback for these trees.

## Requirements

### Requirement: Distinguish a skill's identity from its installed name

A skill SHALL have a `name` that is one safe directory component: not empty, `.`, `..`, `~`-prefixed, or containing `/` or `\`. An optional `id` is a safe resource identifier; otherwise `name` is the ID. IDs must be unique across normalized skills, including group children. Equal install names are allowed when IDs and target/scope destinations do not conflict. The [skill model](../../../internal/desired/skill) enforces the identifier grammar.

Each skill requires a structured local, Git, or S3 archive source (`tar` or `tar.gz`, not an S3 regular-file object). Lock covers the entire selected directory, not just `SKILL.md`. For a Git source with `path = "."`, that directory is the repository root. `portable` defaults to true; project-scoped local link sources require an explicit false. `compat_repair` defaults to false.

#### Scenario: The same name is used by separate targets

- **WHEN** two declarations use the same installed name, distinct IDs, and different, nonoverlapping destinations
- **THEN** they remain separately addressable by ID

### Requirement: Choose a cataloged write root

Daem SHALL place a skill as one direct child of the selected write root, named by `name`. The [skill profile](../../../internal/realization/profile/skill_profile_rows.go) defines default and optional roots for each target and scope. An `install_to` override must name one of those roots for a target in the declaration. Project values are canonical project-relative slash paths; global values are home-relative `~/` paths, not arbitrary absolute or escaping destinations. Discovery and runtime locations do not grant placement permission.

The `install_mode` declaration recognizes `copy`, `symlink`, and `hardlink`; only the copy form is executable, as specified in [Manifest](../manifest/spec.md#requirement-resolve-defaults-without-broadening-a-declaration).

| Target | Project default | Project alternatives | Global default | Global alternatives |
| --- | --- | --- | --- | --- |
| `codex` | `.agents/skills` | — | `~/.agents/skills` | `~/.codex/skills` |
| `claude-code` | `.claude/skills` | — | `~/.claude/skills` | — |
| `opencode` | `.opencode/skills` | `.agents/skills`, `.claude/skills` | `~/.config/opencode/skills` | `~/.agents/skills`, `~/.claude/skills` |
| `pi` | `.pi/skills` | `.agents/skills` | `~/.pi/agent/skills` | `~/.agents/skills` |
| `antigravity-cli` | `.agents/skills` | — | `~/.gemini/config/skills` | — |

#### Scenario: Select a compatible root for one target

- **WHEN** a Pi declaration chooses its admitted project `.agents/skills` root
- **THEN** the Pi projection uses that root and appends the skill name, without changing other target selections

### Requirement: Preserve permissions for copied skill entries that persist

For a newly copied skill, daem SHALL create regular files with mode `0600` or `0700` when executable in the locked source; new directories use source directory permissions. An update preserves current permissions on entries shipped at the same path and kind in both versions. A newly shipped entry uses its installation mode even if a local extra used the same path. A change only to source executable class does not chmod an existing installation.

This is distinct from the [managed-output rules](../managed-output/spec.md#requirement-check-shipped-skill-membership-without-claiming-the-extra-files) for baseline comparison, destructive replacement and rollback.

#### Scenario: A replacement ships a file that had been local only

- **WHEN** a new skill version ships a regular file at an extra file's path
- **THEN** daem does not inherit that extra file's permissions for the newly shipped entry

### Requirement: Expand explicit groups as ordinary skills

A group SHALL use a Git or local directory root and exactly one of nonempty `names` or nonempty `include`; `exclude` is available only with `include`. S3 is not a group source. Explicit names identify direct children and normalize to ordinary skills, with IDs equal to the names. Children inherit group targets, scope, placement, portability, and repair policy. Exact duplicate IDs or overlapping installations are rejected rather than chosen by declaration order. `add skill-group` creates explicit groups from `--member`; selector groups are hand-authored.

#### Scenario: An explicit group and a direct skill claim the same ID

- **WHEN** both normalize to the same skill ID
- **THEN** daem refuses the conflict rather than locking one of them

### Requirement: Resolve selector-backed membership at lock comparison

`lock` SHALL list direct child directories at the selected roots. Use the [retained version](../lockfile/spec.md#requirement-keep-the-version-used-to-discover-keys-and-skills) for synchronization. For each listing, apply the [selector grammar](../../../internal/desired/skill/selector.go) to direct child directory names. Record provenance by declaration, not position. Order results deterministically by resource name and source identity.

#### Scenario: Compare or update a moving source

- **WHEN** a user runs `outdated` or `update`
- **THEN** daem lists only selected moving Git groups
- **AND** if a named update would reselect other members, daem identifies the wider impact and requires a whole update

#### Scenario: Check an installation against locked membership

- **WHEN** a user runs `status` or `apply`
- **THEN** daem SHALL use locked membership and check local groups when removal depends on a skill still being absent

#### Scenario: Select directory names

- **WHEN** a user writes selectors for a group
- **THEN** `glob:` uses Go’s `path.Match`, including character classes and brackets for literal metacharacters, and forbids `/` and `\`
- **AND** `regex:` uses Go regular expressions with anchoring available for full-name matches
- **AND** selectors address names, not paths, and neither `name:` nor `[[skill_set]]` is an alternate public form

#### Scenario: Apply group filters before management exclusions

- **WHEN** daem expands a group, even if every installation will be unmanaged
- **THEN** lock generation still requires every `include` to match and the set after the group’s `exclude` filters to be nonempty, though an `exclude` need not match
- **AND** daem checks all selected IDs and destinations for conflicts but validates contents only for children with a managed target
- **AND** the group retains any immutable listing version without an installation input for inactive members

#### Scenario: An upstream child starts matching after the lock

- **WHEN** a new independent skill directory appears below a selector root after lock generation
- **THEN** `status` and `apply` use recorded membership without relisting for discovery and require the declaration identity to match
- **AND** `lock --dry-run` can see the addition in a local directory, and `outdated` can see it on a moving Git ref; synchronizing at the old commit cannot add it
- **AND** `doctor` shares one local listing view for its checks and does not expand remote groups

#### Scenario: A skill returns under another matching local group

- **WHEN** the user locks the departure of `beta` from one group, then restores it in another local `include` group that would supply the same installation
- **THEN** `status` and `apply` report the return and require relocking before removal, even if the first root still lacks `beta`
- **AND** a group whose filters or placements rule out that installation needs no listing for this check
- **AND** checking the direct child names does not select other new skills or fetch their contents

#### Scenario: Check a pending removal

- **WHEN** the last use of an installed skill ends without a locked successor
- **THEN** daem checks the direct child directory names of every local `include` group that could supply the departing use or the directory to be deleted
- **AND** if any required listing is unavailable, daem blocks removal
- **AND** neither a move to a locked successor nor retirement of an already absent directory requires this check

#### Scenario: A recipe disappears or its selector changes

- **WHEN** a removed recipe or a changed selector invalidates the locked provenance
- **THEN** the lock is stale and relocking can lead to ordinary removal under the rules for [managed outputs](../managed-output/spec.md)

### Requirement: Preserve management across skill declaration forms

Given the same host, management records and command selection, daem SHALL produce the same host actions and ownership changes for equivalent direct, `names` and expanded `include` skills. Compare expanded IDs, installed names, resolved content, targets, scope, placements, policies and management selections. Exclusions identify an installation by skill ID, target and scope. Neither group provenance nor the listing version is part of that identity. Regrouping alone does not transfer ownership.

#### Scenario: Rewrite a group before another workspace relinquishes management

- **WHEN** a group is replaced with equivalent direct skills and the same installation remains excluded from management after relocking
- **THEN** applying the change in another workspace that manages those skills releases only that installation, leaves its tree in place and keeps its siblings managed

#### Scenario: Two skills share an installed name

- **WHEN** independently declared skill IDs use the same installed name at distinct destinations with nonoverlapping target and scope pairs
- **THEN** a management declaration for one of those IDs does not apply to the other

#### Scenario: A local extra survives release but prevents new adoption

- **WHEN** a user adds a local file beside the unchanged shipped files of a copied skill with recorded membership
- **THEN** the extra alone does not make the managed skill drift, and releasing it keeps the entire tree
- **AND** if the same recipe is reactivated, the unowned tree with that extra no longer passes whole-tree adoption, even with `--manage-existing`

### Requirement: Release a recorded skill without expanding groups

Standalone `release skill` SHALL qualify each installation from the manifest and local authority without reading the lock, listing sources or scanning for installed members. A selector match cannot establish membership, select a placement or authorize release. If every recorded use here is selected and explicitly excluded, a possible new user alone warrants a [warning](../effect-commands/spec.md#scenario-a-group-might-request-a-directory-after-release), not refusal.

#### Scenario: Only the potential new user is excluded

- **WHEN** only Codex is recorded at `.agents/skills/debug`, its recipe is gone and the sole exclusion is for Antigravity CLI, whose `include` group could supply `debug` there
- **THEN** refuse the request, even with `--yes`, and identify the group, possible use and path. The group is the only possible covering recipe, so neither release nor a no-change result is justified
- **AND** refuse if resolving membership could select another recorded placement. Ignore an excluded candidate that adds nothing to an already qualified selection
- **AND** if an excluded direct declaration or `names` member covers this exact installation instead, the [last-use rule](../managed-output/spec.md#requirement-decide-the-last-use-of-a-shared-output) can authorize release when the covering exclusion and all departures are selected and no other use needs it

#### Scenario: Only the recorded user is excluded

- **WHEN** Codex alone is recorded at `.agents/skills/debug`, its recipe is gone, Codex is excluded and the only possible remaining request comes from an active Antigravity CLI `include` group
- **THEN** warn and allow the qualified release whether the group contains `debug` or only `lint`. Leave the tree intact and drop only this workspace’s management of that installation
- **AND** from the same starting point, ordinary `apply` uses [qualified membership](#requirement-resolve-selector-backed-membership-at-lock-comparison). With both targets selected and a matching baseline, it can switch users in place if `debug` is present or release the installation if absent
- **AND** after standalone release, if the group supplies `debug` and Codex remains excluded there, even a matching tree requires [explicit adoption](../managed-output/spec.md#scenario-an-excluded-peer-could-use-the-same-installation) for Antigravity CLI. `apply --manage-existing` cannot take it over

#### Scenario: An active request is already known

- **WHEN** a direct declaration or explicit `names` member actively requests the directory, even for another target outside the filters or under a different ID
- **THEN** refuse standalone release. Neither a pattern nor an explicit exclusion for a different use can override that request
- **AND** a selector matching an ID already fixed by a direct declaration or `names` member cannot supply that ID again in a valid expansion. Do not manufacture a second request or duplicate-ID error

#### Scenario: The installed directory differs from the ID

- **WHEN** `skill/debug` was installed as `pretty` and an active group could supply `skill/pretty` at the same directory
- **THEN** assess `pretty` with its own selectors, targets and exclusions. Disclose the possible request on `debug` without treating `pretty` as evidence for releasing `debug`
- **AND** a group that rules out the child or can only install it at an unrelated root creates no such warning
- **AND** after release, check entry for `skill/pretty` on its own terms. An exclusion for `skill/debug` alone does not prevent `apply --manage-existing` from adopting a matching `skill/pretty`

#### Scenario: A recorded use could move across scopes

- **WHEN** the same recorded target could move the same skill from project to global and determining whether the departure is independent requires group membership
- **THEN** refuse rather than using `--scope project` to split [the two ends](../apply-lifecycle/spec.md#requirement-keep-dependent-placement-changes-together). A possible new user at the old address does not relax that check

#### Scenario: Retry beside another installation

- **WHEN** OpenCode and Claude Code each have their own recorded `debug`, the recipe is gone, only OpenCode is excluded and no group can cover the other installation
- **THEN** select only OpenCode’s recorded copy. Its optional write root at `.claude/skills` cannot select the Claude Code copy
- **AND** after that release, the same unrestricted request reports no change, subject to the [usual authority checks](../effect-commands/spec.md#requirement-qualify-a-handoff-using-exact-retained-authority)

### Requirement: Bound group expansion without accepting a partial selection

Daem SHALL bound listing and expansion of selector-backed Git and local groups across the entire phase and honor cancellation. Each group counts toward the group limit and each canonical root counts once. All observed direct entries count, including files and links that cannot be selected. The [listing limits](../../../internal/supply/source/root_listing_budget.go) and size and count limits for expansion are inclusive; they are not manifest fields.

| Resource | Limit |
| --- | ---: |
| Group declarations and distinct listed roots, separately | 1,024 each |
| Direct entries | 100,000 |
| Direct-entry names in aggregate; one name | 32 MiB; 4 KiB |
| Selectors and total pattern bytes per group, including both `include` and `exclude` | 128 selectors; 64 KiB |
| Include selections across the phase (distinct names per group, counted before exclusions) | 4,096 |

Exceeding a capacity or work budget fails lock generation without a partial selection. A local doctor overflow reports the omitted selector-expanded checks and can still check direct skills.

The [current expansion budget](../../../internal/desired/skill/expansion_budget.go) also caps matcher work at 1,000,000 evaluations and 134,217,728 work units per phase, charging `pattern bytes × (name bytes + 1)` per evaluation. These are work counters, so being within the listed capacities does not guarantee that matching will finish within budget.

#### Scenario: Two individually small groups exceed their combined budget

- **WHEN** their combined phase exceeds an admitted limit
- **THEN** lock generation fails as a whole; a diagnostic run does not present unchecked children as checked

### Requirement: Import only admitted skill evidence

Skill import SHALL limit its search to modeled importable discovery and placement roots. It does not claim supplied, system, plugin, admin, or runtime roots. An admitted symlinked skill can be vendored as a local source without making its live destination managed. Same-name declarations from different targets merge only with identical content and retained source freshness for each contributor; otherwise they retain distinct IDs. Compatible names with no explicit IDs may share an explicit group when their normalized target and scope facts agree.

#### Scenario: Two targets expose different contents under one name

- **WHEN** an import observes different skill trees with the same install name
- **THEN** it does not merge them as one multi-target declaration
