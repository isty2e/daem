# Extension carrier declarations

## Purpose

Declare exact host plugin or package relations. Declaration, lock, observation, and authority to act on a host store are separate.

## Requirements

### Requirement: Declare one host relation and admit scope explicitly

An extension SHALL have a stable ID and exactly one effective target matching its carrier. The current forms are implemented by the [extension catalog](../../../internal/hostsurface/catalog/extension.go) and [lock profiles](../../../internal/realization/lock/delegated_relation_profiles.go):

| `carrier` | Effective target | Admitted scope | `source` |
| --- | --- | --- | --- |
| `claude-code-plugin` | `claude-code` | project or explicit global | `{ marketplace = "<plugin>@<marketplace>" }` |
| `codex-plugin` | `codex` | explicit global only | `{ marketplace = "<plugin>@<marketplace>" }` |
| `opencode-plugin` | `opencode` | project or explicit global | `{ host_source = "<host-native-source>" }` |
| `pi-package` | `pi` | project or explicit global | `{ host_source = "<host-native-source>" }` |
| `antigravity-cli-plugin` | `antigravity-cli` | explicit global only | `{ host_source = "<host-native-source>" }` |

A global `[[extension]]` SHALL set `scope = "global"` on the declaration itself, even if the manifest defaults to global. Claude Code public `global` lowers to host `user` only at invocation; public `scope = "user"` is rejected and Claude Code `local` is deferred. Codex project is unsupported (`host-unavailable`). Pi direct extension resources are not the Pi package relation. A declaration chooses one source form, never both.

#### Scenario: Inherit a set of several targets

- **WHEN** an extension's effective target list contains several hosts
- **THEN** none of them is implicitly selected to give a single carrier broad authority

### Requirement: Preserve the selected source grammar and prevent credential-bearing arguments

A marketplace selector SHALL contain the admitted plugin and marketplace identity. A host-source operand is one structured argv element, not a command line. The [carrier grammar](../../../internal/desired/extension) admits one source kind, checks raw and bounded canonical forms, and rejects option-shaped arguments, passwords, HTTP userinfo, URL query fields, assignment-style fragments, inline credentials and raw host config. Punctuation such as `:` and `@` has the meaning of its selected grammar; an inert fragment such as `#v1` is not itself a credential.

Pi local identities are normalized lexically in the selected context (project-relative or global absolute), without requiring existence or resolving symlinks. Alias spelling does not prove exact external relation evidence. Registry package identities and npm aliases retain their outer name identity. Generic Git classification supports checkout and removal identity checks; it does not rewrite the locked argument into Pi package syntax. Ambiguous same-scope identities are refused.

#### Scenario: A Pi source is recognized as Git but uses a bare spelling

- **WHEN** a declared Pi source uses an advisory bare Git form such as `github:owner/repo`
- **THEN** add, status and apply give the corresponding nonblocking spelling diagnostic without echoing the source or testing Pi's parser
- **AND** the locked host argument is not silently converted and `lock`/`outdated` do not acquire a new warning or admission gate

### Requirement: Keep exact declaration separate from host invocation and authority

Manual and CLI-authored declarations SHALL use the same locked relation and route facts. `add extension` takes one opaque source operand under the selected row and may omit the target only if unambiguous. `remove extension` selects the ID, with optional target and scope as safety filters, not defaults. Both edit the declaration and lock without invoking the host. [Carrier lifecycle](../carrier-lifecycle/spec.md) governs adoption, invocation, removal and refresh.

#### Scenario: Remove a recipe or exclude its relation

- **WHEN** the user removes the declaration with no covering exclusion
- **THEN** omission requests absence on apply
- **AND** `unmanage extension` instead keeps the recipe and requests release on apply; neither command releases a claim

#### Scenario: Import identifies exact carrier sources

- **WHEN** import declares supported exact Codex, Claude Code, OpenCode or Pi source rows
- **THEN** it preserves source spelling and relative order without installing, locking or adopting
- **AND** provider-owned hooks, skills, MCP and other contributions do not become standalone declarations

#### Scenario: Host inventory shows a plugin without its source

- **WHEN** Antigravity CLI lists an installed relation but supplies no exact source suitable for import
- **THEN** daem reports an import skip rather than declaring or claiming a source it cannot identify
