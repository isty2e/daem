# Manifest

## Purpose

Define how daem reads a declaration and resolves its defaults. The [TOML decoder](../../../internal/declaration/toml_decode.go) and [manifest loading](../../../internal/declaration/manifest) implement those checks. Resource-specific capabilities give the admitted forms; the [manifest guide](../../../docs/manifest.md) shows how to use them.

## Requirements

### Requirement: Read a versioned declaration

Daem SHALL accept integer `version = 1` as the manifest schema, not a daem release version. It SHALL reject unknown fields, invalid TOML types, and declarations that cannot form a valid resource. It reads a [bounded, stable regular-file referent](../../../internal/declarationartifact/artifact.go) and applies the decoder's TOML structure bounds. Recognizing a resource or target name does not imply that every operation on it is supported.

#### Scenario: The manifest selects a Codex home

- **WHEN** the optional top-level `codex_home` is present
- **THEN** require a nonempty path string and use it for [global Codex placement](../workspace-selection/spec.md#requirement-select-one-global-codex-home-per-operation) without changing the workspace or State location

#### Scenario: An editor accepts a non-integer version

- **WHEN** a manifest has `version = 1.0`
- **THEN** daem rejects it even if an editor's schema check accepts the value

### Requirement: Resolve defaults without broadening a declaration

The manifest SHALL define a nonempty default target set. Target values are `codex`, `claude-code`, `opencode`, `pi` and `antigravity-cli`, with no duplicates within a declared set. A resource that accepts `targets` inherits it when omitted or empty; a nonempty resource set replaces it. Hook assets have no target field; selection comes from their consumers.

The scope values are `project` and `global`. An omitted or empty scope defaults to `project` unless an inherited or specialized default applies. For example, `[instructions.global]` defaults to global even in a project-default manifest. Global [MCP servers](../mcp-configuration/spec.md#requirement-select-a-single-admitted-stdio-binding) and [extension carriers](../carrier-declarations/spec.md#requirement-declare-one-host-relation-and-admit-scope-explicitly) require `scope = "global"` on the declaration itself.

An omitted or empty skill `install_mode` defaults to `copy` unless an inherited or specialized default applies. Skills admit `copy`, `symlink` and `hardlink` as `install_mode`; instruction renderings admit `copy` and `symlink` as `mode`. The manifest and lock can represent those non-copy modes, and status can inspect them. If selected `apply` work would need to carry out a non-copy placement, daem refuses to present it as an executable plan or mutate the host. A human dry-run can show a non-executable preview before returning failure; JSON reports the pre-result refusal.

Non-copy apply support is deferred until placement, recovery-journal, and statefile semantics are supported together.

#### Scenario: Select one target at execution

- **WHEN** a resource inherits `codex` and `pi` and the caller selects `pi`
- **THEN** the operation considers the Pi placement without changing the declaration or adding targets to other resources

#### Scenario: Decode an unsupported skill install mode

- **WHEN** a valid locked skill selects `symlink` and would need a new installation
- **THEN** both `apply --dry-run` and confirmed apply refuse the installation

### Requirement: Keep editor validation advisory

Daem SHALL determine admission from runtime decoding and the operation's checks, not editor validation. The optional [editor schema](../../../schemas/daem.schema.json) currently describes structural syntax in a portable Draft 4 subset. A matching schema can assist editing; daem does not configure or check the association. A schema pass says nothing about source availability, lock freshness, mutation authority or runtime readiness.

#### Scenario: A resource passes a structural check but has an invalid reference

- **WHEN** editor validation does not catch an invalid target-specific placement or cross-resource reference
- **THEN** the normal daem command still checks that placement or reference before relying on it

### Requirement: Declare the desired management state

For each exact unit, the manifest SHALL retain its recipe and explicit exclusions independently. A covering exclusion means unmanaged, regardless of the recipe. Otherwise a supplied unit requests management and an unsupplied unit is omitted. Omission retains its [ordinary retirement meaning](../managed-output/spec.md). None of these declarations establishes current ownership or host presence.

#### Scenario: A whole unit is declared unmanaged

- **WHEN** its identity is valid and it has no source or recipe
- **THEN** daem accepts the unmanaged declaration without resolving a source, creating an output, or asserting that the output exists

#### Scenario: An explicitly unmanaged member comes back from the source

- **WHEN** the recipe again supplies the same independently manageable member
- **THEN** the existing unmanaged declaration still applies to that member and does not change sibling management

#### Scenario: The unmanaged and managed parts overlap

- **WHEN** a managed parent value would cover an unmanaged child or a managed child would write part of an unmanaged parent value
- **THEN** daem refuses the conflicting selection rather than using source shape or declaration order to decide which state wins

#### Scenario: An exact recipe is kept for possible re-selection

- **WHEN** an exclusion covers the entire recipe, rather than just the keys or skills discovered so far, and nothing else needs that input
- **THEN** the recipe contributes no pin, install, provider prerequisite or order effect, and recipe edits do not change that unit's unmanaged state

#### Scenario: Remove the last covering exclusion

- **WHEN** two units were both excluded and the user clears their exclusions, but only one still has a recipe
- **THEN** only that unit requests management; the other is omitted
- **AND** restoring a recipe alone while an exclusion remains cannot reactivate the unit

#### Scenario: A whole configuration and a specific key are excluded

- **WHEN** the user drops just the whole-configuration exclusion and the key-owned recipe still supplies two keys
- **THEN** the specifically excluded key stays unmanaged and the other key requests management

### Requirement: Address unmanaged units without recipe-specific syntax

Each `[[unmanaged]]` row SHALL list exact public references in `resources`, with explicit `scope` and `targets` for target-bound resources. Targetless resources use a separate row. Valid selections combine as a set. `keys` selects non-root JSON Pointers of one key-owned agent configuration at one target. Reject empty lists and invalid selectors.

#### Scenario: Several resources share an unmanaged scope

- **WHEN** a manifest lists multiple resource references in one row instead of separate rows at the same scope and targets
- **THEN** the rows resolve to the same unmanaged set, preserve literal names, and do not extend the selection to additional targets
