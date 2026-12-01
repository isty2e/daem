# Agent configuration

## Purpose

Define native configuration declaration, projection, and editing semantics. Consent, ownership transitions, settlement with delegated host commands, and recovery follow the native document lifecycle. Config convergence is not proof that the agent has loaded the settings.

## Requirements

### Requirement: Identify a native document and its grammar

A declaration SHALL identify one effective target, one scope, a unique ID, a canonical slash-separated `path` relative to the selected configuration root, and a supported regular-file source. Absolute paths, `..`, `.`, empty components, and backslashes are rejected. Local sources use vendor mode; Git and S3 sources use file forms. The [profile](../../../internal/realization/profile/agent_config.go) and [native paths](../../../internal/output/hostpath/native) implement these roots:

| Target | Project root | Global root |
| --- | --- | --- |
| `pi` | `.pi` | `PI_CODING_AGENT_DIR`, default `~/.pi/agent` |
| `codex` | `.codex` | [Selected Codex home](../workspace-selection/spec.md#requirement-select-one-global-codex-home-per-operation) |
| `claude-code` | `.claude` | `CLAUDE_CONFIG_DIR`, default `~/.claude` |
| `opencode` | Manifest directory | `opencode` under `XDG_CONFIG_HOME`, default `~/.config/opencode` |
| `antigravity-cli` | Unsupported | `~/.gemini/antigravity-cli` |

OpenCode project paths must be under `.opencode/` or name a root `opencode.json`, `opencode.jsonc`, `tui.json`, or `tui.jsonc`. The selected root itself cannot be changed by `path`.

Codex `config.toml` and global `<name>.config.toml` use TOML. Pi `settings.json` is strict JSON; global `models.json` permits line comments. Other admitted paths can infer a grammar from `.json`, `.jsonc` or `.toml`. The explicit `syntax` values are `json`, `jsonc`, `json-line-comments` and `toml`. A selector cannot override a known file's required grammar or promise validity under the agent's own settings schema. Preview does not create missing directories; confirmed apply can create them, and empty scaffolding can remain after removal or rollback.

#### Scenario: An explicit syntax disagrees with the known file

- **WHEN** a declaration tries to interpret known Pi `settings.json` using a permissive JSONC reader
- **THEN** daem refuses the override rather than writing a shape the known file does not admit

### Requirement: Own values without claiming their surrounding document

The default `ownership = "keys"` requires a supported structured grammar. It SHALL select each leaf of a nonempty table or object, with scalars, nulls, arrays and explicit empty objects treated as atomic values. Disjoint declarations may share a document. Physical aliases do not bypass the nonoverlap check, including against an out-of-selection owner.

`ownership = "document"` selects an entire eligible dedicated file and is not available for shared settings files. An admitted file with no inferred or explicit grammar, such as a Pi agent Markdown file, is managed as opaque bytes. Where a grammar applies, whole-file ownership still requires the source to parse in that grammar.

Both ownership modes exclude host-owned files and directory subtrees listed in the [configuration catalog](../../../internal/realization/profile/configuration/catalog.go), such as authentication files, caches and installed code. Both also exclude paths reserved by [dedicated resources](../../../internal/realization/profile/agent_config.go). In shared settings, leave the reserved keys to those resources. Absence from the reserved sets does not make a key safe for credentials in source or lock files.

#### Scenario: An array is selected as a setting

- **WHEN** the source supplies an array under a managed key
- **THEN** the array is one owned value; declaration selection cannot acquire one positional element as an independent key

### Requirement: Limit structured editing to the selected values

Daem SHALL preserve unselected content and skip unchanged assignments, even when another assignment changes. JSON-family edits retain the order and layout of unedited keys and the trailing-comma preference of nonempty objects. The [document codec](../../../internal/encoding/configdocument) uses the available layout for local edits; details such as default indentation, compact arrays and whitespace in a newly emptied object depend on the renderer.

A changed whole value may be serialized again. Comments are retained but may move; retained CRLF line-comment endings survive, lone CR can normalize on edit, and an edited document can gain a final LF. Recovery does not itself imply formatting undo.

TOML dotted siblings keep their representation; adding and removing a child of an implicit parent does not introduce a redundant explicit header. Adding and removing an atomic child in an existing newline-terminated ordinary section preserves prior bytes if it did not create a parent. A section header at end of file can retain the separator newline needed for its first child.

A new shared or dedicated config file uses `0600`. Editing or removing a managed hook, MCP binding or key in an existing shared file preserves that file's current permissions. A dedicated whole-file update likewise preserves the current file mode; a chmod alone does not make its contents drift.

#### Scenario: Edit a key beside an unchanged key

- **WHEN** one managed value changes and a sibling assignment already matches
- **THEN** the sibling is not rewritten merely because the containing object needs an edit
