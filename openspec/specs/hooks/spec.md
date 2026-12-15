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

Release ends management without removing the handler. The release scenarios below describe the internal workflow. Public manifests cannot yet request a release.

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

- **WHEN** the workflow releases one handler, then changes or removes the other handler under the same `/hooks` container
- **THEN** the released handler stays in place and an independently identifiable managed handler can still be reconciled

### Requirement: Manage only selected explicit regular-file assets

A `[hook_asset.<name>]` SHALL describe one regular `kind = "file"` source: an admitted local string or structured `vendor`/`link` path, a regular file at a Git path and resolved commit, or an S3 regular-file object. Directory assets, invented entrypoints, implicit path rewriting, and bundled hook installation are outside this form. Import does not infer an asset from a host command. Status and apply select only assets referenced by selected supported hooks.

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
- **THEN** adoption requires `--manage-existing` and keeps the file's permissions

#### Scenario: Remove the last reference

- **WHEN** no hook references the asset anymore
- **THEN** ordinary managed-output removal authority remains unless release retained the installation

#### Scenario: A declaration is locked but no selected hook refers to it

- **WHEN** an asset remains declared but none of the selected supported hook commands reference it
- **THEN** its lock entry does not authorize a new host file

### Requirement: Preserve hook and asset dependencies during deferral

A deferred asset SHALL defer hook writes that need it. An asset used only by a proposed replacement can still change independently.

Apply SHALL retain a managed asset as long as a recorded hook uses its installed path. Target filtering and deferring a hook leave its reference intact. Removing one hook does not require removing the others.

Apply SHALL record a new consumer of an unchanged asset path only when a recorded or newly applied hook references that path.

#### Scenario: Release a hook that still uses an asset

- **WHEN** a released hook still uses a recorded asset path
- **THEN** if no managed hook still uses that path, the same release ends management of the script without deleting it
- **AND** otherwise daem [records retention](../durable-management-formats/spec.md#requirement-select-the-statefile-encoding-from-the-facts-it-must-retain) so the last managed hook can later leave without deleting the script

#### Scenario: Release just the asset

- **WHEN** the workflow selects only the asset for release
- **THEN** release requires that no remaining managed hook needs daem to provision the asset

#### Scenario: A hook cannot switch to its replacement asset

- **WHEN** its new asset conflicts and apply defers that conflict
- **THEN** the installed hook and its previous asset both remain in place

#### Scenario: A later apply selects only the other target

- **WHEN** a previous apply deferred removal of a Claude Code hook that shares an asset with Codex, and a later `apply --target codex` removes the Codex hook
- **THEN** that apply can remove the Codex hook and complete its other independent work
- **AND** the Claude Code hook, the shared file, and its management remain in place

#### Scenario: The last installed hook stops using the asset

- **WHEN** the last recorded hook switches to a different path or is removed, including in the current apply
- **THEN** apply can retire the previous asset under the ordinary managed-output rules, without removing an installation retained by release

#### Scenario: A released hook still uses an old script

- **WHEN** a released hook refers to the recorded script and the last managed hook switches to a new script path
- **THEN** the old file stays in place and only the new installation remains managed
- **AND** later managing the hook again does not by itself grant ownership of the old script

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

### Requirement: Qualify hook entry independently of a sibling's management

When a requested handler is already present but unowned, apply SHALL require explicit adoption and an unambiguous exact aggregate match even if daem manages another handler in the same container. Apply the same rule whether the user supplied that handler or a previous release left it in place. Do not duplicate or overwrite it to establish management.

#### Scenario: The user adds B beside managed A and later declares B

- **WHEN** the installed `/hooks` already matches the newly requested A+B and only A is managed
- **THEN** ordinary apply cannot register B as a missing handler or a refresh of A
- **AND** eligible `--manage-existing` adoption can record B without a host write

#### Scenario: The subject name changes without adding an unowned handler

- **WHEN** a uniquely identified managed handler changes declaration name without changing the installed contribution or releasing it
- **THEN** daem can update the recorded membership without a host write or a new adoption
