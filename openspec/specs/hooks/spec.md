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

Daem SHALL track each hook as its own `hook/<name>` subject even when several hooks use one physical `/hooks` aggregate. Observation uses the current [hook codec](../../../internal/realization/aggregate/codec/hook), not a whole-document hash. Unrelated top-level values are preserved. Existing unmanaged hooks block unless the selected aggregate exactly matches and the caller requests adoption. Removal addresses the owned contribution; after the last one it removes `/hooks` and removes the containing file only when no unrelated settings remain. A same-layer inline Codex `[hooks]` in `config.toml` blocks reconciliation of `hooks.json`.

Codex writes `.codex/hooks.json` for the project and `hooks.json` in the selected Codex home for global hooks. Claude Code writes `.claude/settings.json` for the project and the selected profile's `settings.json` for global hooks.

The first admitted global Claude Code installation selects `CLAUDE_CONFIG_DIR` or `~/.claude` and records the selected settings file, including the directory target of a profile symlink. Preview shows the file; output inventory identifies the resolved path. Later changes follow the recorded profile, including legacy installations at the default location, until the last hook is removed. Combined global native-key and hook changes require the same physical settings file and refuse with both paths when they differ.

#### Scenario: A different shell selects another Claude profile

- **WHEN** a manifest with already-managed global hooks runs under a different `CLAUDE_CONFIG_DIR`
- **THEN** ordinary hook changes keep the recorded file, and daem does not silently combine the hook transaction with keys in the other file

### Requirement: Manage only selected explicit regular-file assets

A `[hook_asset.<name>]` SHALL describe one regular `kind = "file"` source: an admitted local string or structured `vendor`/`link` path, a regular file at a Git path and resolved commit, or an S3 regular-file object. A supported hook can refer to a selected asset in the same effective scope with `{hook_file:<name>}`. A missing, cross-scope, malformed or unsupported reference fails before mutation. Directory assets, invented entrypoints, implicit path rewriting, and bundled hook installation are outside this form. Import does not infer an asset from a host command.

The [hook asset profile](../../../internal/realization/profile/hook_asset_placement.go) determines placement and creation mode. `executable` defaults to false; initial modes are `0600` or `0700` when true. Changing that flag selects a different asset path; an existing file keeps its current permissions. Status and apply select only assets referenced by selected supported hooks. Removing the last reference leaves normal managed-output removal authority; a remaining reference to a deleted declaration is not allowed. Exact-byte adoption needs `--manage-existing` and keeps permissions.

#### Scenario: A declaration is locked but no selected hook refers to it

- **WHEN** an asset remains declared but none of the selected supported hook commands reference it
- **THEN** its lock entry does not authorize a new host file

### Requirement: Preserve hook and asset dependencies during deferral

A deferred asset SHALL defer hook writes that need it. An asset used only by a proposed replacement can still change independently.

Apply SHALL retain a managed asset as long as a recorded hook uses its installed path. Target filtering and deferring a hook leave its reference intact. Removing one hook does not require removing the others.

Apply SHALL record a new consumer of an unchanged asset path only when a recorded or newly applied hook references that path.

#### Scenario: A hook cannot switch to its replacement asset

- **WHEN** its new asset conflicts and apply defers that conflict
- **THEN** the installed hook and its previous asset both remain in place

#### Scenario: A later apply selects only the other target

- **WHEN** a previous apply deferred removal of a Claude Code hook that shares an asset with Codex, and a later `apply --target codex` removes the Codex hook
- **THEN** that apply can remove the Codex hook and complete its other independent work
- **AND** the Claude Code hook, the shared file, and its management remain in place

#### Scenario: The last installed hook stops using the asset

- **WHEN** the last recorded hook switches to a different path or is removed, including in the current apply
- **THEN** apply can retire the previous asset under the ordinary managed-output rules

#### Scenario: A deferred hook leaves a new target with no use of the asset

- **WHEN** apply defers the only proposed hook that would use an unchanged managed asset on a new target, including when the conflict is found after approval
- **THEN** apply does not add that target to the asset's management record
- **AND** the existing file and its other uses remain in place and independent work can proceed

### Requirement: Replace a shared asset only when its installed hooks can release the old path

Apply SHALL NOT replace a shared asset's installed path unless every managed hook that uses the old path can switch away from it or be removed in the same apply. Otherwise it reports an output conflict and identifies the remaining targets in human output. With `--ignore`, apply defers the replacement and hook writes that need it and continues independent work.

#### Scenario: One selected hook needs a new path for the shared asset

- **WHEN** a shared asset changes and the apply selects only Codex while an installed Claude Code hook still uses the previous path
- **THEN** apply reports that the asset is still in use
- **AND** with `--ignore` it leaves the asset and dependent hook unchanged and applies independent work

#### Scenario: A command names a different file inside quotes

- **WHEN** a recorded hook uses a quoted filename such as `asset backup`, next to a managed entry named `asset`
- **THEN** it does not keep the `asset` entry in use merely because the names share a prefix
