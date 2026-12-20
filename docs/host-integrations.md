# Host integrations

Use this guide when selecting a host integration or investigating a native
operation. [Feature Support](features.md) gives a cross-host overview. The
[host admission](../openspec/specs/host-admission/spec.md) and
[carrier route](../openspec/specs/carrier-routes/spec.md) specifications define
what daem supports, checks, and can leave behind.

## Product Status Labels

| Label | Meaning |
| --- | --- |
| `supported` | The exact resource or operation row works, subject to lock/state checks. |
| `authoring-only` | Edits manifest/lock; host effects still need apply. |
| `explicit` | Requires a separate opt-in; not normal reconciliation. |
| `diagnostic` | Reports facts or blockers without mutating the surface. |
| `deferred` | Not current syntax or behavior. |
| `unsupported` | Not reconciled by this product. |
| `blocked` | A required gate prevents support or mutation. |

## Target Surface And Operation Matrix

Use the [feature matrix](features.md) to compare hosts. For a specific
declaration, `daem list paths` shows the selected location or native route;
use the relevant spec to determine what that operation can verify.

### Explicit Carrier Refresh

Preview `daem refresh extension <id> --dry-run` before authorizing a refresh.
Check the scope of the **native** command: Codex can refresh a marketplace,
and Pi can update matching user and trusted-project rows. The
[refresh contract](../openspec/specs/effect-commands/spec.md#requirement-refresh-one-selected-locked-extension-without-broadening-authority)
defines timeout and result meanings; the timeout only bounds the child process.
An ordinary apply may retry install on a host without an observer, but it does
not select the explicit refresh route.

### Checked Host Versions

| Host | Destructive lifecycle checked | Later config-path-only smoke check (2026-07-29) |
| --- | --- | --- |
| Claude Code | `2.1.216` | `2.1.220` |
| Codex | `0.144.5` | `0.145.0` |
| OpenCode | `1.18.4` | `1.18.7` |
| Pi | `0.80.10` | `0.82.1` |
| Antigravity CLI | `1.1.4` | `1.1.8` |

A newer host is not automatically unsupported, but path compatibility is not
lifecycle verification. Verify install, refresh and removal for that host/version;
incompatible behavior is a failed attempt, not permission to substitute a route.

## How To Read The Matrix

Support applies only to the named target, scope, source and operation.
`admitted` means accepted by a governing route/platform contract, not necessarily
supported product behavior. Config management, host execution, runtime probing,
relation removal and prune are separate operations.

- MCP command/args are a launch vector, not executable provisioning.
- Project declarations do not authorize deleting global state.
- Historical attempts do not prove current convergence or justify skipping work.
- Removal retains packages, caches, credentials, trust, sessions, logs and other
  host state except for the exact coupled effects named in a removal row.

### Instructions

Locked sources render to supported project/global files. Antigravity CLI uses
project `AGENTS.md` by default, optionally project `GEMINI.md`, and global
`~/.gemini/GEMINI.md`. This does not cover runtime reload, effective host memory,
arbitrary instruction directories or plugin rules. See [placements](manifest.md#instructions).

### Skills And Skill Groups

Skills install locked Agent Skills directories at a cataloged default or
compatible `install_to` root. Groups lock children separately with the same root
selection. Other discovery, system, builtin, admin and plugin roots are not
owned. Marketplace discovery, Markdown slash commands and host execution success
are outside directory-skill support.

### Command Hooks

Codex/Claude Code manage native command-hook aggregates and same-scope
`{hook_file:<name>}` assets. OpenCode/Pi hook surfaces need extension code;
Antigravity direct hooks are unsupported. Daem does not infer or install
undeclared scripts, directories, tools, trust approval or bundled hooks.

### Native Configuration Keys

With `ownership = "keys"`, an [`agent_config` declaration](manifest.md#agent-configuration)
manages only the values selected by its source. When those keys share Codex
`config.toml` with MCP entries, daem applies and recovers both sets of changes
together. Daem checks file contents; it does not verify that the host accepts
or has loaded the settings.

### Dedicated Configuration Files

Use `ownership = "document"` for a dedicated configuration file. Shared host
files such as Codex `config.toml` and Pi `settings.json` allow only key
ownership through `agent_config`. See the manifest reference for
[reserved paths, permissions and limits on combining changes](manifest.md#ownership-and-limits) and the
[conditions for switching ownership modes](manifest.md#whole-files-and-ownership-changes).

### MCP Server Config

Supported stdio rows manage one entry and preserve unrelated configuration.
The [MCP schema](manifest.md#mcp-servers) defines exact destinations, fields and
rejections. Import covers supported non-Pi core-native rows; Pi import is unsupported.
`apply --manage-existing` may register exact matching projections.

Codex TOML edits preserve unmanaged values and existing comments, including
comments within a removed server entry. Formatting and comment placement may
change. Removing the last server retains a comments-only file rather than
discarding its comments.

JSON-family MCP and hook settings edits follow the shared
[layout and preservation rules](manifest.md#json-family-editing).

| Host/scope | Environment references |
| --- | --- |
| Codex project | None; command/args only. |
| Codex global | Same-name references rendered as `env_vars`. |
| Claude Code project/global | Child/source aliases rendered as exact `${SOURCE}` values. |
| OpenCode project | None; command/args only. |
| OpenCode global | Aliases rendered as `{env:SOURCE}` in strict `opencode.json`. |
| Antigravity CLI global | Same-name ambient requirements; no native `env` is written. |
| Pi project/global | Aliases rendered as `${SOURCE}` in `mcp.json`. |

Lock, state, and config retain references where the host format supports them,
never resolved values. When a host launches from its config, it uses its own
environment. Antigravity inherits that environment without a native `env`
field. Import cannot infer its ambient names, and native Antigravity
interpolation is rejected because the host passes it literally. See
[Missing MCP Environment Sources](troubleshooting.md#missing-mcp-environment-sources)
for daem-launched commands and `doctor` checks.

These projections do not own the executable, package/cache, credentials, trust,
session, runtime health, effective merged state, remote transports or bundled
MCP.

#### Pi MCP

Daem manages one `mcpServers` entry in [project `.pi/mcp.json`](../examples/pi-project-mcp-stdio.toml)
or [global `mcp.json`](../examples/pi-global-mcp-stdio.toml) under the Pi agent
root. You can lock and apply the entry without Pi or a reader package. If you
already use daem for Pi servers, see [Upgrading Pi MCP](install.md#upgrading-pi-mcp)
before adding servers or changing commands.

**Review the command before starting Pi.** Daem sets no startup, exposure or
enablement defaults. Enabled servers can connect in the background at startup.
For example, Pi 1.0.2 defaults to `codemode` exposure, which does not mean
lazy startup. `pi-mcp-adapter` 2.13.0 and 2.15.0 default to `lazy` but may
still connect during initial setup. A global Adapter can read project
`.mcp.json` and `.pi/mcp.json` and run eager entries before project trust,
even under `pi --no-approve`. Review those files too. Daem does not sanitize them.

Pi decides which reader and definition a session uses. A configured extension
can replace the builtin in a session even when the shell command `pi mcp`
uses the builtin. Check `/mcp` in the session you care about. A project and
the user can define the same name. Removing one entry can expose another;
daem does not predict which one wins or verify trust, startup, connectivity,
authentication or available tools. Use `daem doctor --target pi` for
[passive checks](cli.md#doctor).

##### What changes in the file

Daem compares the command, ordered arguments and environment references.
For `env = { TOKEN = { from_env = "DEMO_TOKEN" } }`, the JSON contains
`"env": {"TOKEN": "${DEMO_TOKEN}"}`. Set the value where Pi runs.

- A new entry has only `command`, `args` and `env`. When updating an entry,
  daem preserves an explicit `"type": "stdio"`, boolean `enabled` or `disabled`,
  and string `exposure` or `lifecycle`. Changing only these options does not
  request a write. Removing a managed server removes the whole entry, including
  its options. [Release](cli.md#release) leaves it in place.
- Use strict JSON and the `mcpServers` key. Daem refuses JSONC, alternate
  server-map keys, malformed options, non-stdio entries and other fields on a
  selected entry. Leave the entry unmanaged if you need options such as `cwd`,
  `timeout`, `protocol`, `toolExposure` or `description`. Dropping `cwd`, for
  example, can change which file a relative argument names.
- A different, unmanaged entry at the same address is a conflict. An eligible
  exact match requires [explicit consent](cli.md#adopt). Project and global
  locations must be physically distinct, even through aliases. Changing the
  Pi agent root does not transfer ownership. Daem preserves unrelated entries.

[Pi name rules](manifest.md#mcp-servers) apply across active declarations.
Before inserting a new key, daem also checks the **selected file** as it would
look after the proposed edits. For example, a surviving `a_b`, managed or not,
blocks insertion of `a-b`. Removing `a_b` in the same write can free that name.
If the removal must wait, the insertion must wait too. An existing pair in the
file does not itself prevent updates or cleanup. Keys outside the Pi name
syntax do not participate in this check. Daem does not scan other files to
decide whether to insert a key.

##### Pi packages

If you declare `pi-mcp-adapter`, daem manages it as an ordinary
[Pi extension](manifest.md#extension-carriers). The server imposes no version
range on the package, including otherwise valid prereleases or newer majors.
A package problem can still block an apply that includes the package. A server
never requests installation or repair. Adding, adopting, removing or releasing
one resource does not give daem authority over the other.

To change a package ID without reinstalling it, [release the old ID](cli.md#release)
first. Then declare the new ID, relock and [adopt](cli.md#adopt) the installed
package using its exact source. A single apply cannot release a package and
take it back under another ID in the same scope, even with a different version
selector.

### Delegated Executable Execution

Only Claude Code project MCP can execute its exact locked server command during
confirmed apply, with sanitized attempt diagnostics and bounded post-observation.
That does not establish package/cache convergence, runtime/auth readiness, trust,
tools or future skip authority. Other rows remain deferred.

### Carrier Declaration And Relation Diagnostics

`[[extension]]` describes a plugin/package relation, not its store.
`add`/`remove extension` edit manifest and lock only. Omission means desired
relation absence. [`unmanage extension`](cli.md#unmanage) keeps the recipe but
excludes the relation. [`release extension`](cli.md#release) then gives up local
management without changing the installation. There is no extension `on_absent` field.

### Passive Carrier Observation

Each host summary names the selected current evidence. Malformed, ambiguous,
wrong-scope or unavailable selected state is not absence. Relation presence
alone proves neither ownership, exact artifact/version, enablement, trust,
readiness nor contribution inventory.

### Provider-Scoped Contribution Diagnostics

Codex `doctor` can inspect bounded configured plugin cache manifests, producing
one row per safely enumerated contribution with `provided_by`, kind/key,
`source_artifact_inspection`, `current = non-current`, `freshness = fresh`,
artifact identity and a stable source/blocker reason. Blockers remain provider
rows. This is source-declared information, not current contribution inventory
or standalone resource ownership, and grants no install/readiness/removal/skip
authority.

Pi and OpenCode package contributions and Claude/Antigravity bundled
contributions remain deferred.

### Host-Delegated Carrier Lifecycle Routes

For observed rows, confirmed apply runs only the locked supported install route
after fresh absence. A managed claim requires its fresh postcondition; command success
alone is insufficient. Selector-shaped Antigravity additionally needs the exact
pending install identity because its passive inventory lacks source provenance.
Other Antigravity source forms retain no-observer retries and history-only
`attempted_unverified` results.

### Managed Carrier Absence

Removal requires exact managed authority, fresh selected evidence and no
remaining daem-known shared consumer. Only the listed removal rows may run;
others block before invocation. Partial or uncertain outcomes retain the claim
and pending state for fresh retry. Ambient non-daem consumers are not discoverable.

### Managed Source Handoffs

Changing a managed extension's source within the same owner, carrier, target and
scope can converge through one `apply` of the final manifest. This applies to the
supported carrier routes across Claude Code, Codex, OpenCode, Pi and Antigravity
CLI; it is not limited to Pi Git pins. An admitted Pi Git pin change keeps its
[in-place install route](#managed-pi-git-pins). Other source changes remove the old
carrier before acquiring the new one.

The preview identifies the old carriers and the conditional acquisitions and
order. Existing ownership, shared-consumer, pending-operation and route checks
must admit the plan before removal begins. Apply settles every selected old
claim and pending removal, reads fresh host and management state, and checks the
remaining plan before starting acquisitions. A source swap between declarations
retires the whole selected set first. Unrelated deletions keep their ordinary
execution position.

This is remove-then-install, not an atomic swap or rollback: the extension can be
absent between the two steps or after a failed installation. Completed removals
remain completed, and the same final manifest can be retried without an
intermediate declaration. Cache and other host-data retention follow each route's
existing contract; reinstalling does not preserve package entry options. An old Git
checkout can also contain a desired local source; removing that checkout does
not preserve or copy the local source. Fresh local-source checks may then fail.
Pi and OpenCode still use the ordinary fresh-order and renewed-consent rules.

Deleting one extension ID and adding another that acquires its retiring carrier
also uses remove-then-install, rather than silently transferring the claim. To
retain the host installation instead, explicitly
[exclude and release the old relation](cli.md#unmanage), remove its recipe,
declare the new ID and
use `apply --manage-existing` where adoption is supported. Handoffs do not grant
cross-owner, target, scope or carrier migration authority, clear pending Pi pin
transitions, or relax shared-consumer checks.

Antigravity's source assurance is unchanged. Replacing a managed selector with a
non-selector source can finish at `attempted_unverified`, without a new claim or
verified installed relation. A previous non-selector installation has no managed
removal claim, so changing it is an ordinary acquisition, not proof that the old
installation was removed.

### Carrier Residue Prune

Prune is blocked for every target. Coupled artifact deletion in one exact
managed-removal route does not authorize external-store prune, unrelated
package/dependency/cache cleanup, credential/trust cleanup, contribution
disablement or retained-state deletion.

### Runtime Probes

`probe mcp-server` explicitly attempts stdio launch and MCP initialization for
locked Claude Code/OpenCode project rows. Dry-run discloses the launch; `--yes`
uses timeout, cleanup and redaction rules without changing manifest, lock, state
or host config. Ordinary lock/status/doctor/apply do not probe. Endpoint health
is inapplicable to stdio; authentication and tool inventory remain unsupported.

### External Carrier Adoption

`apply --manage-existing` may record a state-only claim for a declared, locked,
source-exact relation: Claude Code project/global, Codex global, OpenCode
project/global or exact stored-source Pi project/global. It invokes no host
route. Fresh correlation, no conflicting claim, an available scope-selected
claim store and complete install/removal contracts are required.

Eligible rows report `present_unclaimed` and suggest a manage-existing preview;
lifecycle-incomplete rows report `present_unclaimed_ineligible` with a blocker.
Name-only, normalized-equivalent, shadowed, ambiguous, stale or source-inexact
rows cannot be adopted. Antigravity lacks recoverable marketplace provenance
and remains ineligible, even though install-created claims support removal.

## Codex Plugin Carrier Route Summary

Only explicit-global `codex-plugin` marketplace selectors are supported.
Project scope is `unsupported` (`host-unavailable`); defaults do not authorize
global mutation. Observation reads the exact
`[plugins."<plugin>@<marketplace>"]` entry in `config.toml` under the
[selected Codex home](manifest.md#codex-home). Cache, marketplace visibility,
and `plugin list` do not prove installation. A missing exact entry is absence
at that home; malformed selected data cannot prove absence or presence. The
commands below run with that same home. An external exact entry needs
explicit adoption.

| Operation | Native route | Verification and remaining effects |
| --- | --- | --- |
| Install | `codex plugin add <plugin>@<marketplace> --json` | Fresh exact config presence establishes the claim; a later converged apply is a no-op. No exact cache/artifact or contribution claim. |
| Refresh | `codex plugin marketplace upgrade <marketplace> --json` | Marketplace-wide, not plugin-local: may replace its Git snapshot and refresh sibling caches. Changed and unchanged revisions both return `attempted_unverified`. Non-upgrade-capable marketplaces fail; no plugin-add follow-up or alternate marketplace. Partial snapshot/cache changes remain. |
| Managed removal | `codex plugin remove <plugin>@<marketplace> --json` | A pending removal settles only after a fresh check finds both the exact config entry and `plugins/cache/<marketplace>/<plugin>` under the selected home absent. Cache removal precedes config removal, so an interruption can leave partial effects. |

If the exact config entry is already absent at the recorded home and no
removal is pending, apply can retire the claim without running
`codex plugin remove` or deleting an orphan cache. Once removal is pending,
both checks must pass at the recorded home. An unchanged declaration with a
claim from another or an unrecorded home does not install a second copy.
See [attaching a legacy record](cli.md#attach-extension) if its original home
is known and the exact plugin entry is still there.
See the [Codex removal contract](../openspec/specs/carrier-routes/spec.md#requirement-use-only-the-selected-global-codex-marketplace-relation).

Removal retains marketplace registration/snapshot, other marketplaces' same-name
plugins, siblings/caches, credentials, trust/sessions, unrelated config and
external stores. Ordinary update, contribution disablement, prune, exact artifact
convergence and runtime readiness remain unsupported/deferred. Doctor looks for
`plugins/cache/<marketplace>/<plugin>/<version>/.codex-plugin/plugin.json`
under the selected home. That inspection is separate from relation authority.

Install, managed removal and explicit refresh support selected project/global
settings keys. Apply establishes desired keys before the command and checks them
afterward; Refresh instead requires them already applied and current. Plugin
add/remove may replace the user config with tighter permissions. Unexpected changes
in managed settings stop the operation without automatic content repair; interrupted
permission protection is settled through `daem recover`, not command replay.

## Claude Code Plugin Carrier Route Summary

`claude-code-plugin` marketplace rows support project and explicit global scope.
Daem global maps to host `--scope user`; public `scope = "user"` is rejected.
Claude `local` scope is deferred (`not-modeled`). Observation reads selected
version-2 `plugins/installed_plugins.json` rows without invoking Claude. Project
rows require a canonical-path match to the selected manifest root; global rows
correlate only host user scope. Unselected schema drift and history do not
block or authorize the selected relation. Project claims use the statefile;
global claims use the shared registry.

| Operation | Native route | Verification and remaining effects |
| --- | --- | --- |
| Install | `claude plugin install <plugin>@<marketplace> --scope project` or `--scope user` | Fresh exact presence establishes a claim. Normal completion without a claim retires pending installation, including failed, absent or unverified outcomes; interruption/authority loss may retain it. Pending alone never grants destructive authority. Fresh absence retries. |
| Refresh | `claude plugin update <plugin>@<marketplace> --scope project` or `--scope user` | Requires exact presence before execution, managed or external, and observes the same relation afterward. Success proves relation presence, not exact version/artifact. Marketplace access, version/cache, old cache, dependencies and restart/reload remain host-owned. |
| Managed removal | `claude plugin uninstall <plugin>@<marketplace> --scope project --keep-data` or `--scope user --keep-data` | Requires fresh exact absence, not exit status. Re-observation can settle absence after a failed/timed-out/wrong-scope attempt without blind reinvocation; ambiguity retains pending state. |

Removal retains marketplace declarations, versioned/orphaned caches, host
metadata, plugin data, dependencies, credentials, trust/sessions, siblings and
unrelated resources. It does not prove runtime unload or approve trust. Bundled
contributions, ordinary update reconciliation, prune and runtime readiness remain
deferred or blocked.

Claude Code plugin commands can run in the same apply as managed `agent_config`
keys when the files containing those keys are outside Claude Code's private
config root and, for project commands, outside the project's `.claude` directory.
Daem rejects overlapping paths, including aliases, before applying changes.
See [agent configuration](manifest.md#agent-configuration) for sequencing and recovery.

## OpenCode/Pi Plugin-Package Route Summary

`opencode-plugin` and `pi-package` use `source.host_source` for project or
explicit-global scope. `pi-extension` is a rejected future candidate, not syntax.

| Host/operation | Native route | Verification and remaining effects |
| --- | --- | --- |
| OpenCode install | `opencode plugin <host-source>`; add `--global` only globally | Fresh exact selected-scope absence before invocation and presence before claim creation. |
| Pi install | `pi install <host-source>`; add `-l` only for project | Same absence/presence requirement for new management; no implicit `pi -e`, trust or prompt-policy flags. |
| Pi managed Git pin change | Same scoped install route, with the new commit | Explicit old-to-new transition through ordinary apply; see [managed Pi Git pins](#managed-pi-git-pins). |
| OpenCode refresh | `opencode plugin <host-source> --force`; add `--global` only globally | `attempted_unverified`: relation observation does not prove package/version/refresh convergence. Package resolution, caches, same-family replacement/deduplication, multi-target config, dependencies and activation remain host-owned. |
| Pi refresh | `pi update --extension <host-source>` for either scope | No update scope flag: may update matching user and trusted-project rows. `attempted_unverified`; pins may stay fixed, local paths have no updater, Git may reset/clean and install dependencies. Trust refusal/no match is a host failure. No approval, self-update, model-update or bulk flags. |
| OpenCode removal | Direct config edit; no `opencode uninstall` | Remove only the exact source row from every existing selected server/TUI JSON/JSONC candidate. Missing candidates are not created; all four selected candidate paths remain guarded. Partial per-file success stays pending until fresh absence from every loaded candidate. |
| Pi removal | Selected-scope package remove route | Verify relation absence plus source-kind-specific coupled effects; do not infer broad package/cache/store cleanup. |

OpenCode observes all four selected project/default-global server/TUI JSON and
JSONC candidate paths, including absent default JSON candidates. Project plugin
candidates are `.opencode/{opencode,tui}.json[c]` under the manifest directory.
The manifest-root `opencode.json` used by MCP and `agent_config` is a different
file; its `plugin` rows are outside extension relation observation, removal and
ordering. An absent selected relation is not evidence about those rows. Pi observes
only the selected settings layer with npm/Git/local-source identity. Authored
local aliases normalize before lock, but external settings still need exact
adapter-derived stored spelling for adoption; equivalent package names, Git
identities or local spellings are insufficient.

OpenCode removal preserves comments, whitespace, tuple options, siblings,
unknown fields, empty arrays and files. Other scope, installed artifacts,
caches, local sources, credentials, trust/sessions/runtime and unrelated rows
remain outside that removal. Pi retains other-scope state and unrelated stores;
its selected source-kind effects do not grant prune. Explicit refresh remains
separate from selecting a new Pi Git pin in apply. No per-contribution disable is
supported.

OpenCode can reorder plugins in a file that also holds managed `agent_config`
keys or a retained MCP entry. Daem combines edits to the same file and updates
each other plugin file separately. Installation, explicit refresh and direct
removal require all four plugin candidates to be physically separate from the
managed settings files. Missing alternatives remain absent, and an unverified
removal stays pending. See
[agent configuration](manifest.md#agent-configuration) for sequencing and recovery.

### Managed Pi Git Pins

For an already managed Pi Git package, change only the commit in
`source.host_source`, then run `daem lock`, review `daem apply --dry-run`, and
authorize `daem apply --yes`. The preview shows both sources and whether it is
resuming an earlier attempt. JSON uses `kind: "change_pin"` and `pin_change`
with `from_source`, `to_source`, `resume`, and `previous_provenance`.

Both pins must be full lowercase hexadecimal commits. Keep the extension ID,
locator spelling, target and scope unchanged. Daem requires an exact old
settings relation and refuses another declared or known managed consumer, or
an ambiguous settings row, sharing the selected checkout. Different pins and
transport aliases can share a checkout; they are not independent packages.

Daem records the exact old-to-new intent before invoking Pi. It replaces the
claim only after the command succeeds **and** a fresh observation finds the
exact new selected-scope settings relation. Native Pi may reset/clean the
checkout and run dependency scripts before publishing settings. Failure can
therefore leave changed files under the old settings source; exit zero alone
also does not prove that settings were published.

An uncertain attempt keeps the old claim and its pending target. Restore that
same desired target, obtain fresh unambiguous old or new settings evidence, and
review/authorize apply again. A retry always invokes Pi; later settings alone
do not settle the claim. Missing, third-pin, or ambiguous settings require
operator repair before retry. Pending claims cannot be removed, un-managed,
adopted over, or refreshed; Pi refresh also checks known pending claims in the
other scope because its update selector is not scope-local.

The checked native envelope is Pi 0.85.1 in isolated fixtures. This operation
is not a general npm/moving-ref upgrade or repository/ID/scope migration.
Automatic native rollback, package-script compensation, implicit trust approval
and runtime/dependency attestation are unsupported. See
[Pi pin transitions](../openspec/specs/carrier-lifecycle/spec.md#requirement-keep-a-managed-pi-git-pin-transition-exact-and-resumable)
for metadata and recovery boundaries.

## Antigravity CLI Plugin Carrier Route Summary

Only explicit-global `antigravity-cli-plugin` host-source rows are supported.
For safe `PLUGIN@MARKETPLACE` selectors, observation correlates plugin name in
`~/.gemini/config/import_manifest.json` with matching
`~/.gemini/config/plugins/<plugin>/plugin.json`. Complete identity-matching
presence is required; missing state is absence, while malformed, duplicated,
partial, unstable or symlinked state blocks. Different structural sources that
collapse to one host-visible name are rejected; identical shared carriers remain
valid. These files do not prove marketplace provenance, version or freshness.

| Operation | Native route | Verification and remaining effects |
| --- | --- | --- |
| Install | `agy plugin install <host-source>` | Selectors require fresh pair absence, then exact pending source identity plus fresh complete-pair presence for a claim. Other forms retry with unsupported observation and `attempted_unverified`. No `import` or `link` setup. |
| Refresh | Repeat locked `agy plugin install <host-source>` | Explicit reinstall, not a dedicated update. Local-source evidence covers bundle replacement without duplicate import rows and malformed `plugin.json` rejection before replacement; other sources/failure stages remain host-owned. Success is `attempted_unverified`. |
| Managed removal | `agy plugin uninstall <plugin>` | Selectors only; pass plugin name, never marketplace selector. Verify absence of both import row and plugin directory. Partial/uncertain outcomes stay pending; already-absent pairs retire without invocation. |

Removal retains siblings/import rows, credentials, trust/sessions, unrelated
stores, marketplace/source setup and IDE state. Opaque/local-source removal,
project plugins, import/link, enable/disable, dedicated or ordinary update,
prune, bundled contribution ownership and runtime readiness are not supported.

Antigravity CLI plugin commands can run in the same apply as managed
`agent_config` keys when the files containing those keys are physically separate
from the shared config and plugin-store paths. Daem rejects overlapping paths,
including aliases, before applying changes. See
[agent configuration](manifest.md#agent-configuration) for sequencing and recovery.

## Deferred Product Surfaces

The supported rows above do not extend to other targets, scopes, sources or
operations. In particular:

- Remote/bundled MCP, active OAuth, HTTP health checks and tools/list checks are
  not part of the supported stdio config/probe slices.
- Pi direct extensions and non-admitted bundled contributions remain deferred;
  using a global package does not confer ownership of project config.
- For Antigravity, `agent_config` manages global CLI settings. Daem does not
  manage the IDE or provide a separate settings resource. Markdown slash-command
  skills, direct hooks, project or remote MCP, and standalone rule or workflow
  resources remain unsupported.
- `[[local_parameter]]`, `[[package_runner]]`, `[[executable_artifact]]` and MCP
  command references to those resources are design-only and rejected before
  normalization. Adding one requires its own parser, lock, status, apply,
  authoring, docs and tests. The supported [absolute command-path object](manifest.md#mcp-servers)
  is launch data for a non-owned executable, not one of these resource references.
- Hook-asset directories, implicit command-path inference, bundled-hook and
  standalone executable installation remain outside current support.
