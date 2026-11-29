# Documentation

## Set Up And Make Changes

- [Install, Upgrade, And Roll Back](install.md) — install the executable, set
  PATH, choose a version, or restore the previous binary.
- [Getting Started](getting-started.md) — create and apply one project
  instruction file from a local source.
- [Use An Existing Environment](migration.md) — import live configuration,
  declare local sources, and decide which matching outputs to register.
- [Manage Selected Host Settings](manifest.md#manage-selected-settings) — manage
  individual keys without taking over a shared file. The examples use Codex and Pi.
- [Use Daem From Your Agent](../skills/daem/README.md) — install the daem skill.
- [Troubleshooting](troubleshooting.md) — respond to conflicts, drift, skipped
  imports, and interrupted operations.

## Understand The Model

[Concepts](concepts.md) explains how manifests, locks, ownership, and apply fit
together and defines [terms used in plans and output](concepts.md#terms-in-plans-and-output).

## Find A Reference

Use these guides for examples and entry points. The
[OpenSpec capabilities](../openspec/README.md) hold the corresponding product contracts.

| Reference | Questions it answers |
| --- | --- |
| [CLI](cli.md) | Which commands and flags exist? What do output and exit codes mean? |
| [Manifest](manifest.md) | Which TOML fields, source forms, and resource settings are accepted? |
| [Feature Support](features.md) | What can daem manage for each host? |
| [Host Integrations](host-integrations.md) | Which native operations run, and what may they leave behind? |
| [Platform Support](platforms.md) | Which OS/architecture pairs are supported, and what runtime limits apply? |
| [Skill Compatibility](compatibility.md) | Which skill formats and loading locations does each host support? |
| [Durable formats](../openspec/specs/durable-management-formats/spec.md) | What does daem store, and which format versions and size limits apply? |

## Examples

- [Minimal manifest](../examples/daem.toml).
- [Representative project](../examples/representative-project.toml) — local
  instructions, skill, hook asset, hook, and MCP declarations.
- [Skill placement](../examples/skill-placement.toml) — default and supported
  alternative roots.
- [Extension order](../examples/extension-order.toml).
- [Shared Pi MCP](../examples/pi-shared-project-mcp-stdio.toml): configure a server without selecting its reader.
- Legacy Pi Native MCP: [project](../examples/pi-native-project-mcp-stdio.toml) and
  [global](../examples/pi-native-global-mcp-stdio.toml).
- Legacy Pi Adapter MCP: [project](../examples/pi-project-mcp-stdio.toml) and
  [global](../examples/pi-global-mcp-stdio.toml), using an explicit provider.

## Contribute

See [Contributing](../CONTRIBUTING.md) for setup and verification, and
[Architecture](../architecture/README.md) to open the LikeC4 model and views.
