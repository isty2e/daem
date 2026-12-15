# Apply lifecycle

## Purpose

Define how admitted direct writes, delegated commands, and recorded management changes compose. The [apply workflow](../../../internal/workflow/apply) executes the selected work; the [effect command interface](../effect-commands/spec.md) owns disclosure and the result families. [Provider replan tests](../../../internal/workflow/apply/provider_order_authorization_test.go) exercise the approval boundary across provider effects.

## Requirements

### Requirement: Preserve the effect order of the selected apply

Apply SHALL qualify the selected plan before beginning effects, including the conditions for any later work. Perform admitted settings and source-handoff retirements before their dependent work. Where a Pi Adapter route needs a provider install, qualify it and establish any required selected keys before invocation. Do not treat unobservable or incompatible installed providers as missing packages to reinstall.

After the provider attempt, rebuild and validate the final plan from fresh evidence, including under the continued leases. The prerequisite may update its provider, relation, attempt, adoption and global claim facts. Stop on other changes to the approved effects or authority, unless the [apply conflict policy](../effect-commands/spec.md#requirement-defer-ordinary-output-conflicts-for-an-apply-invocation) admits a narrower unstarted remainder within the original reservation. Retain known attempt evidence, and do not settle the same pending install twice or publish predicted management before observing it.

Within the normal continuation, perform core direct work, global claim retirements, managed carrier removals, final host routes, ordinary relation order, then delegated executable work; terminal global adoption comes last. In a split native apply, carry out the remaining native work after final host routes. If an executable delegate is scheduled, establish its ordinary and MCP prerequisites before invocation and defer native retirement, ownership transitions and the coupled Pi order until after it. Recheck the [remaining authorization](../mutation-authority/spec.md) at those boundaries; a completed phase does not grant a new reservation.

[Admitted direct document work](../native-document-lifecycle/spec.md#requirement-compose-only-the-selected-contributions-to-a-physical-document) can share one recovery operation. That rollback guarantee does not cover already settled direct work or verified host claims from an earlier phase.

#### Scenario: An incompatible Pi Adapter provider is already installed

- **WHEN** the selected binding cannot qualify the installed version
- **THEN** apply refuses instead of installing over it or writing the dependent configuration

### Requirement: Compose only admitted native settings and host routes

Apply SHALL establish desired keys before supported Pi package install, reinstall and removal or Codex global install and removal, and verify them after each command. If managed settings change unexpectedly, stop without automatically repairing their contents. Leave tighter permissions after a host rewrite, and use [permission recovery](../permission-protection/spec.md) for interrupted protection rather than replaying the command. Key removals and other remaining direct changes follow the applicable commands and settings checks. Pi Adapter installation follows the same settings-first rule, before dependent MCP config and other remaining writes.

Claude Code, OpenCode and Antigravity CLI routes can accompany managed keys if their private write namespaces and those files are physically disjoint. For Claude Code that excludes its private root and, for project commands, the project's `.claude`; for OpenCode it excludes the selected plugin candidate paths; for Antigravity it excludes shared config and plugin-store paths. Aliases and nesting count. Different target names are not evidence of separation. An already-current relation does not by itself block direct work or rerun installation.

Whole-file mutations can accompany carrier changes only when their files are disjoint from the command's settings rewrites and private plugin paths. Create, update or remove those files with the other direct file work after the commands. Check them before that phase; an unexpected change stops it without content repair. Narrowing to retained keys settles before the commands. Empty narrowing (release without editing content) and explicitly adopted exact key-to-whole matches settle afterward. Preview and confirmed apply both refuse unsupported compositions.

#### Scenario: A plugin's private write path aliases managed keys

- **WHEN** a selected combination has no supported settings rewrite route for that overlap
- **THEN** both preview and confirmed apply refuse it before any of those effects

### Requirement: Reconcile order from the current selected relations

Daem SHALL distinguish Pi runtime precedence from OpenCode's per-document config order. Preserve package entry options and unrelated positions under the admitted order rules. Already installed Pi packages and managed keys in the same settings layer can share a journaled write, even when the keys already match. Physically separate order changes retain their ordinary path, including Pi order when only another layer has managed keys.

After applicable carrier changes, compute the remaining order from fresh settings. Newly discovered changes to managed/foreign precedence require the renewed consent defined by the [apply interface](../effect-commands/spec.md#requirement-preserve-apply-outcome-and-diagnostic-distinctions). If renewed consent is not obtained, do not write the order or any remaining direct changes that would share that write. Retain completed effects, including a delegate already invoked before deferred native order. Do not repeat completed carrier commands to obtain consent or finish order.

#### Scenario: A completed install exposes a new precedence change

- **WHEN** `apply --yes` encounters a newly discovered managed/foreign precedence change
- **THEN** it retains completed work but does not write the order or its coupled direct changes, or start delegates still scheduled after that write

### Requirement: Limit executable delegation during apply to the admitted route

Ordinary apply SHALL not run the explicit [MCP probe](../effect-commands/spec.md#requirement-disclose-and-execute-only-the-selected-mcp-probe). Only an admitted Claude Code project MCP delegate can execute the exact locked server command during confirmed apply, with sanitized attempt results and bounded post-observation. That attempt does not qualify runtime readiness, authentication, tools, trust, package convergence or a future skip.

Resolve the delegate's [environment references](../mcp-configuration/spec.md#requirement-resolve-environment-values-only-for-the-invocation-that-uses-them) at its launch boundary, after the required configuration work. An absent source prevents launch and is reported as a failed delegate attempt (`missing_env_ref`). Keep already committed configuration and report it separately from the attempt. As with other delegate failures, do not perform deferred native changes or terminal carrier adoption scheduled after the delegate batch.

#### Scenario: An OpenCode project row admits a separate explicit probe

- **WHEN** the operator applies that row instead of probing it
- **THEN** apply does not launch the server on the strength of its probe eligibility

### Requirement: Reconcile declared unmanaged state without a host effect

Apply SHALL release only selected, qualified own management without changing host output. Stale locks, targeting, adoption flags and deferral do not turn release into removal. Do not split an indivisible dependency set.

Release does not authorize any other action or make an occupied output vacant.

#### Scenario: A selected apply excludes a pending handoff

- **WHEN** the manifest declares one still-managed handler unmanaged but apply selects only independent work
- **THEN** apply neither deletes that handler nor reports its management relinquished

#### Scenario: A dependent command cannot preserve the released setting

- **WHEN** a proposed host route could overwrite a retained unit and the route cannot establish preservation
- **THEN** apply does not run that overlapping route on the strength of the release

#### Scenario: The supplying group no longer has a qualified expansion

- **WHEN** selected apply can qualify an exact unmanaged skill using its retained local authority, independently of its stale group lock and any unresolved work
- **THEN** it can release that skill without touching the host or treating the other group members as absent or qualified

### Requirement: Keep dependent placement changes together

For instructions and copied skills, daem SHALL qualify all selected changes to an indivisible output and both ends of each selected move together. Before effects, refuse an incomplete transition. Under ordinary conflict deferral, retain the values and management of all linked outputs. Only independent approved work may proceed. A conflict after a linked effect starts is not an unstarted deferral.

#### Scenario: A merge conflicts at the destination

- **WHEN** `apply --target antigravity-cli --ignore` would merge an instruction from `GEMINI.md` into a drifted `AGENTS.md` still managed for Codex
- **THEN** defer the merge, keep both files and their recorded uses unchanged, and disclose both paths
- **AND** an independent ready change for the selected target can still proceed

#### Scenario: A split conflicts at the old file

- **WHEN** a shared `AGENTS.md` has drifted and the user defers that conflict while moving Antigravity CLI to a missing `GEMINI.md`
- **THEN** do not install `GEMINI.md` or add a second association for the moving target

#### Scenario: A release would detach the moving user before its arrival

- **WHEN** a release phase would drop the only record linking an unstarted move to its old installation
- **THEN** refuse the combination before either effect rather than commit the release and treat the arrival as fresh entry

### Requirement: Execute only the approved remainder after release

Before releasing management in a mixed apply, daem SHALL qualify the release and the proposed work that would remain. After settlement, check that remaining work again under the held leases. Continue only with the approved effects and authority, subject to the [existing conflict policy](../effect-commands/spec.md#requirement-defer-ordinary-output-conflicts-for-an-apply-invocation). A stop preserves and reports settled work. No later phase may replay the release.

#### Scenario: Release one file and adopt another

- **WHEN** the user approves releasing a project instruction and adopting a different, matching unowned global instruction with `--manage-existing`
- **THEN** if both still qualify, daem relinquishes the first and takes management of the second without writing either file
- **AND** if strict preflight instead finds the second file already differs, neither management change starts

#### Scenario: An approved update would become an adoption

- **WHEN** a release has settled but a remaining managed output has lost the ownership that qualified its approved update
- **THEN** apply stops rather than substituting adoption, even if `--manage-existing` was supplied and the bytes now match
- **AND** it does not reclaim the released output or present the stopped work as complete

#### Scenario: An ordinary removal accompanies a handoff

- **WHEN** one instruction is expressly excluded and an independent formerly managed instruction is omitted
- **THEN** release keeps the first, while only a separately approved and still qualified retirement can delete the second
- **AND** if a new conflict defers the removal, the second keeps its management and the first stays released

#### Scenario: Keep the instruction and update the review skill

- **WHEN** the user approves release of `AGENTS.md` and replacement of the `review` skill in one apply
- **THEN** only after release settles and the approved replacement still qualifies can apply update the skill
- **AND** if the target now resolves to another tree, apply stops before the replacement and leaves the instruction released

#### Scenario: An unrelated update becomes possible after approval

- **WHEN** a previously deferred skill becomes writable after the instruction release
- **THEN** the same invocation cannot reinstate its update or add newly discovered work

### Requirement: Keep selected management fenced during an active release

Daem SHALL block re-adoption of selected management by its recorded owner while the common release is active.

#### Scenario: The same owner tries to manage a release target again

- **WHEN** apply would reacquire management selected by an active release from the same owner
- **THEN** apply leaves custody unchanged until recovery settles the release
