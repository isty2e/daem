# Pi MCP configuration and readers

## Purpose

Publish shared Pi MCP settings independently of the reader that consumes them. Retain the meaning of existing Native and Adapter declarations and management records. The [host guide](../../../docs/host-integrations.md#pi-mcp) describes the shared form, reader diagnostics and transition.

## Requirements

### Requirement: Publish shared Pi MCP settings without selecting a reader

`backend = "shared"` SHALL write one strict JSON `mcpServers` entry in project `.pi/mcp.json` or in `mcp.json` under the selected Pi agent root. A new entry contains the declared stdio command, ordered arguments and symbolic environment references. Do not add reader defaults. When updating a managed entry, preserve its explicit `exposure`, `lifecycle`, `enabled` and `disabled` options and an explicit stdio `type`. Per-tool policy is outside this file contract. Compare declared fields for convergence and retain the supported option values in recovery evidence. Removing an entry preserves unrelated settings, servers and packages.

The shared form SHALL use the ordinary physical path, ownership and exact-adoption checks. A different unmanaged same-name entry in the selected file is a conflict. Project and agent-root placement must identify distinct physical entries. Use names compatible with the builtin namespace without rewriting them; refuse declared names that collide there. Different occurrences across settings layers are reader-selection evidence, not authority to overwrite another file.

MCP `add` uses the shared form when the manifest has no Pi bindings. An existing declared Pi context keeps its form for new peers until explicitly transitioned. Shared authoring does not invoke `pi --version` or implicitly declare a package. An explicit Adapter source uses the ordinary Pi-extension lifecycle, including a valid prerelease or another major version. Do not bind a shared entry to a provider contribution or use runtime evidence to admit a shared config write or the unrelated package request. When legacy Adapter authoring supplies a missing provider, its default selector remains `^2.13.0`.

`doctor` MAY report passive settings and installed metadata evidence, including a range mismatch, an excluded builtin, a configured Adapter or a server name present at both scopes. It SHALL distinguish unavailable evidence from an observed mismatch. Neither ordinary file convergence nor these observations prove reader selection at runtime, activation, trust, connectivity or tool availability.

#### Scenario: A shared entry accompanies an explicitly selected Adapter prerelease

- **WHEN** a valid Pi extension declaration selects an Adapter prerelease outside the legacy provider profile and the manifest declares a shared server
- **THEN** lock retains the exact package request, apply uses the ordinary extension route, and the shared projection has no provider prerequisite or backend-specific codec claim

### Requirement: Transition matching legacy Pi entries without changing the host file

An explicit change to `backend = "shared"` SHALL retain the existing managed subject and ownership. For an existing legacy row, read the same document through the recorded legacy codec and the shared codec. Require the recorded legacy baseline and the shared declaration to match their respective observations. Confirmed apply replaces the management row without rewriting the host file. Reject drift, missing entries and changes to the server's command, args or references in that transition. Keep other changes to the same file in a subsequent apply. Use the ordinary guarded aggregate record and recovery path; interruption leaves the file in place and retains the before/after management evidence.

An omitted Pi backend continues to mean legacy Adapter. Explicit `native` and `adapter` keep their original lock, observation, retirement and recovery formats. Other targets reject the `backend` field. A declared/loaded-lock Pi context is homogeneous. Transitions between the two legacy forms still require retirement and re-add.

#### Scenario: Upgrade Pi without changing a declaration

- **WHEN** an existing omitted-backend declaration is read under a new Pi version
- **THEN** it remains Adapter and is not silently rewritten as Native

#### Scenario: Transition while leaving a configured server in place

- **WHEN** the current Pi file matches the recorded legacy row and the unchanged stdio values are explicitly declared as shared
- **THEN** apply records shared management without modifying the entry, its reader options or any other byte of that file

### Requirement: Qualify a Native binding from observed host prerequisites

Native publication SHALL require observable stable Pi `>=1.0.2,<2.0.0`, admitted builtin selection, and no identified Adapter replacement intent in the selected settings. Status reports qualification per binding, preserving other rows and the causal reason. `status --check` and dry-run reflect a blocker; confirmed apply refuses a blocked selected plan rather than applying only the healthy targets. No settings repair, provider removal or fallback to Adapter is implied.

Recognized Adapter intent includes direct npm, an alias to the registry package, the official Git source and local metadata naming the package. Package filters, `extensions: []`, autoload settings and installation presence do not prove intent absent. Do not inspect package-manager installation inventories to claim disabled-Adapter coexistence. Use Pi's modeled settings-source dispatch, not generic Git identity from extension declarations. For unmodeled syntax or unreadable/malformed present required metadata, do not claim qualification by default.

The selected builtin semantics distinguish forced inclusion/exclusion from plain entries and respect user precedence and the last matching project override. The [selectors](../../../internal/realization/profile/pi_mcp_builtin_selection.go) define exact aliases and supported slash-free patterns. A decisive supported override can resolve uncertainty. Local metadata checks for package and direct-extension entries are bounded to the selected directory or a file's configured and resolved target parents, including chained links, not recursive searches or extension execution. Settings pattern classification precedes local path whitespace handling. These checks do not certify arbitrary custom runtime replacement or full Pi matcher parity.

#### Scenario: A configured Adapter is filtered out in project settings

- **WHEN** selected settings contain an Adapter package, even with no installed copy or with an exclusion filter
- **THEN** the Native binding remains unqualified rather than treating that filter as proof of coexistence

### Requirement: Reconcile Native files without inferring project trust

Native SHALL use the strict JSON project `.pi/mcp.json` or selected Pi agent-root `mcp.json`, with the supported command, ordered args, exact `${SOURCE}` environment aliases, `enabled = true`, and `exposure = "codemode"`. The [codec](../../../internal/realization/aggregate/codec/mcp/pi_native_config.go) accepts omitted enablement and exposure where they have those defaults, optional `type = "stdio"`, and the `codemode-deferred` exposure alias. It does not accept Adapter fields, JSONC, HTTP/OAuth, `cwd`, timeouts, per-tool exposure, or command interpolation. Names use letters, digits, underscores and hyphens; colliding normalized tool namespaces are refused, not renamed. Native activation can connect at startup; codemode is not lazy-server execution.

Project and user config entries must be physically distinct even through aliases. The trusted project full entry replaces a same-name user entry; a transport-free project entry can override flags only while a user definition survives. Equivalent or replaced lower definitions do not alone block. Same-name managed peers still require desired or recorded contribution evidence and ordinary adoption/ownership checks. Removal reports surviving fallback excluding peers retired by that operation, and does not delete unowned override bytes. Scope selection does not change when the host root environment changes or trust is granted.

#### Scenario: A project override relies on a removed user server

- **WHEN** the project record changes only enablement or exposure and its user definition is removed
- **THEN** the project record does not independently define a surviving server and its unowned bytes are not changed

### Requirement: Correlate and qualify the Adapter provider separately

An Adapter binding SHALL correlate with a unique eligible explicit `pi-mcp-adapter` package relation. Project uses its selected project package or an unambiguous explicit-global provider; global requires global. The [provider profile](../../../internal/realization/profile/pi_mcp_provider_profile.go) admits canonical exact or caret-bounded stable npm selectors `>=2.13.0,<3.0.0`. It checks observed installed version separately from requested source. Unobservable or incompatible installed evidence is not a missing package that may be reinstalled. The inspected `2.15.0` is not a version ceiling.

Apply establishes and observes the eligible provider before writing the selected Pi config contribution. The Adapter codec admits canonical command/args, exact environment aliases, lazy lifecycle and enabled state (including modeled defaults), JSONC and unambiguous aliases; malformed, conflicting or unmodeled managed input refuses.

The provider's modeled config layers in increasing precedence are `~/.config/mcp/mcp.json`, `~/.agents/mcp.json`, `~/.agents/mcp/mcp.json`, the Pi agent root's `mcp.json`, project `.mcp.json`, and project `.pi/mcp.json`. Daem observes active layers and eligible imports for equivalence, shadowing and fallback, but writes only the selected Pi-owned file: the agent-root file globally or `.pi/mcp.json` for a project. It observes host-config discovery when enabled and does not enable it silently. Removing an MCP declaration leaves its provider declaration intact.

Global providers may read unowned project MCP files before project trust, including eager entries. Legacy Adapter writes use lazy entries, warn on shared global use and do not sanitize other files. Neither provider qualification nor written entries prove trust, activation, connectivity or tools. Pi MCP is not an admitted import route.

To switch between the two legacy forms, first retire the old managed bindings using their stored codecs. Retire unused Adapter providers separately; do not remove a provider with other managed consumers. Remaining external Adapter intent may still block legacy Native admission and does not grant daem the right to remove it.

#### Scenario: The selected Adapter version cannot be observed

- **WHEN** the package is present but its installed version cannot qualify for the binding
- **THEN** apply reports a prerequisite refusal instead of reinstalling and treating the config as verified
