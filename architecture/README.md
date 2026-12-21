# Daem architecture

The LikeC4 model shows the Go CLI, the owners of its decisions and data, and its effects on host processes and files. Open the views from the repository root:

```sh
likec4 start architecture
```

Start with **Daem in context** and **Semantic ownership and data flow**. The **Host-Surface catalog** view shows where static host facts come from and who uses them. **Operation-Safety and the State Barrier** shows how typed work gets authority to act. **Host and durable boundaries** separates installed outputs, state, claims and recovery records.

## Domain model

Open **Domain model overview**, then choose the view for the identity or boundary you are tracing. The [LikeC4 sources](domain/) link to the actual Go types, constructors, and tests. A domain arrow describes a relationship between data or decisions, not a package import or the order in which code runs.

| To understand | Open these views |
| --- | --- |
| Why one declaration can produce several lock rows, or be locked without any installed file | **Declarations, identities, and exact supply**; **Source-backed skills, instructions, and hook assets** |
| How two codecs can update disjoint parts of the same Codex `config.toml`, and why that differs from whole-file ownership | **Native documents, ownership modes, and key identity**; **Disjoint projections in a shared settings file** |
| How the same declaration can narrow ownership to keys or widen it to the whole document | **Changing the scope of native document ownership** |
| What a Pi MCP binding locks, or what proves that a host package is present and managed | **MCP bindings, file contracts, and launch identity**; **Extension carriers, host correlation, and claims**; **Declared precedence and observed host sequences** |
| Why a binding or protection record can exist without a claim, and why a copied skill with extra files can still be up to date | **Output ownership, document bindings, and permission fences**; **Installed baselines and reconciliation decisions** |
| How recovery can finish a claim after State is committed without repeating a host write | **Effect authority, journals, and recovery evidence** |

## Execution views

The numbered views show particular routes through the same model: assessment and declaration writes; direct Apply, Pi record upgrades and native continuation; explicit refresh and MCP probe; journal, permission and metadata recovery. Read the view description for the branch it illustrates. The element and view links identify the relevant source and tests in this checkout.

For `status --diff`, **Shared read-only assessment** shows where Status compares host and locked content. **Plan-bound replacement of agent settings** follows approval for keys or a dedicated file. **Active Apply journal rollback** shows how recovery restores host content. **Recovery of a common management release** shows how it settles management without changing installed files.

**Direct workflow service imports** shows production Go imports between the named packages. Other arrows show data flow or runtime interaction, which can cross several packages. The [workflow import policy](../internal/archguard/workflow_imports.go) governs permissions; a permission alone does not make an edge live.

Review a change at the owner it affects. New OS support starts with the platform rules and physical adapters. A target that reuses a format starts with the catalog and target adapter. A new realization form belongs with Realization and its matching Reconciliation and Effect variants. New observations belong with Assurance and its adapter; recovery changes belong with the State Barrier and recovery effects.

Deferred decisions and the conditions for revisiting them are recorded on the affected components in the [model](model.c4). Read those notes before extending an operation or removing an existing check.

For product behavior, see [OpenSpec](../openspec/README.md).

To check the model or build the views outside the checkout:

```sh
likec4 validate architecture
likec4 build architecture --output "$(mktemp -d)"
```

The build can contain checkout-specific source links; do not commit its output. Compare changed relationships and sequence steps with the linked code and tests at the same revision. See [verification in the contributor guide](../CONTRIBUTING.md#verify-specifications-and-architecture) for the related OpenSpec and Go architecture checks.
