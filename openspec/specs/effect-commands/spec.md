# Effect command interface

## Purpose

Define the public selection, disclosure and result boundaries for applying, recovering, migrating, probing and refreshing. The [CLI mode rules](../cli-protocol/spec.md) govern authorization and streams. [Apply lifecycle](../apply-lifecycle/spec.md), [interrupted operations](../interrupted-operations/spec.md) and [metadata migration](../metadata-migration/spec.md) define which disclosed work can proceed. Observing a result is not authority to retry or widen it.

## Requirements

### Requirement: Preview the complete selected apply work

Apply SHALL disclose selected mutations, blockers, route effects, destructive consequences and uncertain postconditions before an interactive decision. Dry-run runs no projected effects, although qualification can observe Pi's version and settings. `--manage-existing` is exact supported adoption, never a takeover of conflicting content. An unqualified selected binding blocks the whole selected plan. `--target` can narrow work; the command does not silently finish a subset. Source handoffs disclose retirement, fresh replan and conditional acquisition rather than an atomic swap.

Verified retired-journal and completed selected declaration cleanup are distinct from active recovery. Preview names cleanup in order; confirmed apply clears that work before normal actions and rechecks the plan. Interactive apply asks even if cleanup is the only work. If cleanup fails or the plan changes, apply stops and a retry needs a fresh preview; already cleared records stay cleared. Qualified metadata conversion can precede a non-no-op write, not read-only planning or a simple no-op, and does not itself prove apply success. An invocation that first clears recovery records skips that separate conversion.

For whole-tree skill replacement or removal, warn that extra entries will also be removed without claiming that extras were found. A diff is per physical file with one target or the complete consumer set. Collection admits up to 4 MiB of combined current and desired bytes per file, 16 MiB per operation, and 4,096 managed-path decisions. Collection and rendering SHALL bound work and honor cancellation. Report budget omissions explicitly, either for the affected file or as an aggregate count; do not present an incomplete prefix as a complete diff. `--diff` grants no write permission.

The [current renderer](../../../internal/cli/present/diff.go) budgets text comparison in longest-common-subsequence cells: 250,000 per file and 16,000,000 per report. These counters measure rendering work; they are not input-size limits.

#### Scenario: Verified cleanup is the only selected work

- **WHEN** a preview shows a retired record that can be cleared and no normal host action
- **THEN** a confirmed cleanup still needs the admitted effect authorization and its outcome is reported separately from ordinary apply

### Requirement: Defer ordinary output conflicts for an apply invocation

Interactive apply SHALL disclose the proposed ready work and the outputs it would leave unchanged. `--ignore` selects deferral of ordinary output conflicts for the invocation. Bare `--yes` SHALL NOT narrow a blocked plan. Deferred outputs retain their values and management, and JSON reports them in `deferred_outputs` with `selection: "ready"`.

#### Scenario: A new conflict is observed before the first host effect

- **WHEN** an unstarted output now conflicts and the remaining approved effects and authority still qualify
- **THEN** apply asks whether to defer the new conflict unless the invocation already opted into ignoring new conflicts
- **AND** a continued apply never brings back an earlier deferral, even if its value is now current

#### Scenario: A late hook conflict changes an approved asset retirement

- **WHEN** an approved apply would retire an asset but a newly deferred hook still uses its installed file
- **THEN** apply defers the approved retirement without substituting a different asset change
- **AND** independent effects continue if they still match the approved work and authority

#### Scenario: Every conflicting output is deferred

- **WHEN** the user deferred the conflicts and no change remains
- **THEN** apply succeeds with zero changes and reports the deferrals; `status --check` still inspects all requested outputs

#### Scenario: A Pi MCP provider settles before a conflict in independent direct work

- **WHEN** the ordinary provider prerequisite has settled and daem observes a new output conflict before executing the remaining direct work
- **THEN** an invocation that opted into deferral continues without prompting, or interactive apply asks before continuing with the qualified remainder
- **AND** the continuation cannot expand its authority or replay the prerequisite
- **AND** stopping reports the settled attempt and leaves the remaining work unstarted

#### Scenario: A settled host command exposes a conflict in the protected native suffix

- **WHEN** the host command has settled and an independent, unstarted output conflicts in the remaining native phase
- **THEN** apply uses the existing deferral policy or asks the operator, and continues only with the retained work admitted by that phase's reservation
- **AND** it keeps the completed work and reports a deferred output separately from selected actions
- **AND** a changed already-settled output or failed host attempt is not an unstarted deferral

### Requirement: Qualify named apply work

`--only` selects declared instruction, skill, or agent configuration outputs. An exact atomic `--key` selects only a current locked key of one selected configuration. Apply SHALL preserve unselected contributions and their management. Named selection does not include carrier or delegate effects or changes of document ownership mode.

#### Scenario: The source removes a key from a named configuration

- **WHEN** a named request selects the entire key-owned configuration at its existing target and scope
- **THEN** its previously managed keys are selected, including keys the source removed

#### Scenario: A named configuration has a different target or scope

- **WHEN** the declaration moved to a different target or scope and its previous placement still has managed outputs
- **THEN** named apply refuses rather than installing the new placement while retaining the old one

#### Scenario: An unselected skill needs repair

- **WHEN** a named request selects independent work and a diagnostic applies only to an unselected skill
- **THEN** the diagnostic does not classify the selected plan or result or invalidate its approval

### Requirement: Qualify the selected work without requiring independent sources

For a named request, apply SHALL check the selected resources and the authority to change their outputs. It SHALL skip independent resources' source contents but still check whether the write would overwrite a local source. Losing an independent source does not change the named plan or invalidate approval. For any request, if a required source is unavailable at preflight, apply refuses the request before effects. Neither `--yes` nor `--ignore` permits dropping work in that case.

#### Scenario: An independent source disappears after a named preview

- **WHEN** a user previews `apply --only instruction/project` for Codex and an independent Codex configuration source then becomes unavailable
- **THEN** if the selection, effects and authority are unchanged, the user can still run `apply --only instruction/project --yes --expect-plan <fingerprint>` with that approval
- **AND** apply refuses a request for both resources before either change if the configuration needs that source

#### Scenario: The instruction is itself an input to another resource

- **WHEN** a named update would overwrite the local source of an unselected configuration
- **THEN** apply refuses the write even though it does not need that configuration’s contents to detect the overlap

### Requirement: Recheck the reason for a removal

When deleting a managed key or skill depends on its absence from a working source, apply SHALL check that absence against all applicable current declarations. Check in preview and preflight, then recheck the approved work under the write leases. If the item returns or a new value overlaps it, require relocking. If the check fails, block the requested plan. Do not skip the removal silently or add the item to the plan.

#### Scenario: The item returns after approval

- **WHEN** a key or skill returns before the initial execution recheck of an approved removal
- **THEN** apply refuses before effects, even with `--expect-plan` where supported
- **AND** if a return is first found when rechecking the remainder after a committed release, keep the release and stop the remainder

#### Scenario: The working root cannot be checked

- **WHEN** a selected deletion depends on a local group that could still supply the skill but its root is unreadable at preflight
- **THEN** apply refuses the selected plan before effects, even with `--ignore`
- **AND** removing the group declaration and relocking eliminates the need to check that former root

#### Scenario: No host deletion is needed

- **WHEN** the operation only releases management or retires a record after confirming the output is already absent
- **THEN** it requires no source read to check for a return and never installs the item

### Requirement: Keep preview-bound approval at a fixed selection

A named plan and its write result identify their scope with `selection: "named"`. A qualified named JSON preview that needs no recovery cleanup supplies a `fingerprint`. A write with `--yes --only … --expect-plan` SHALL match the approved selection, effects and relevant authority before performing the approved host writes. Approval grants no new overwrite, adoption or recovery authority.

#### Scenario: A named plan is blocked

- **WHEN** reconciliation finds a blocker in a named request
- **THEN** the preview reports the blocker and does not issue an approval fingerprint

#### Scenario: A sibling changes independently after approval

- **WHEN** an unrelated edit to a separately writable sibling does not change the selected effects or authority
- **THEN** it does not by itself invalidate approval, and the selected write preserves that edit

### Requirement: Present apply work and results by their actual effects

Default human apply SHALL distinguish host commands, file or configuration changes, record-only updates, and conditional order checks. Rows identify their affected targets and scopes. Grouping must retain each distinct effect, confirmation risk, or outcome. An executed command and its observed result are distinct; neither a projected operation nor historical evidence proves completion.

#### Scenario: An installation and a record-only update are both selected

- **WHEN** apply previews a host install, conditional order check, managed file removal and an ownership-record update
- **THEN** the summary shows the distinct effects, discloses residual host side effects, and makes clear that the ownership update leaves the skill files unchanged

#### Scenario: Apply settles an extension management record without a new host removal

- **WHEN** apply retires a daem management record for an already-absent extension or verifies a pending removal and retires its record
- **THEN** the output identifies the completed record retirement, target, and scope, without implying a new host removal command
- **AND** confirmed retirements remain visible if a later removal or other apply work fails, including during a source handoff; an unconfirmed publication is not reported as completed

#### Scenario: One order check follows several installs

- **WHEN** several selected changes share a physical extension sequence
- **THEN** the sequence is reported independently, without implying a separate order change for each install

#### Scenario: The host was queried after its command ran

- **WHEN** a host install command runs and later evidence observes the extension present
- **THEN** apply reports both the command and the observation rather than claiming runtime readiness or presenting the observation as an older attempt

### Requirement: Preserve apply outcome and diagnostic distinctions

The [plan and apply result families](../../../internal/cli/present) SHALL retain distinct projection, delegate, relation, adoption, absence, order and attempt facts. An already absent native key still reports `delete`/`removed_from_manifest`; retiring an absent dedicated file reports `record` with that reason and no file mode. Moving an absent file within one agent is `update` with `previous_state`; across agents the old record is a separate `record`/`state_stale`. Narrowing a native document is a separate `native_narrowing_actions` row with desired key count (zero can release) and `values_omitted`, not another projection action. A row for shipped-directory replacement has `removes_additional_entries: true`; an unchanged copied skill's hash is for its verified shipped content. Claude global hook `resolved_path` is separate from its portable destination.

Order rows name a physical sequence and its logical class, revision, managed members, foreign count and meaning (Pi runtime precedence; OpenCode config order). Limits refuse rather than truncate: 4,096 rows per sequence, 1,024 managed members on either side, and 16,384 possible managed/foreign precedence pairs. Conditional work waits for carrier change and fresh observation. Newly discovered managed/foreign precedence changes require new interactive consent; `--yes` stops instead of expanding consent. If the second confirmation fails or is declined, keep completed effects and stop the [remaining order work](../apply-lifecycle/spec.md#requirement-reconcile-order-from-the-current-selected-relations).

Each precedence-risk row names the managed relation, foreign identity and before/after direction. A count alone cannot authorize the change. A credential-bearing, local or over-256-byte foreign identity is redacted in presentation without changing authorization identity.

Each `relation_order_results` row reports `exact` when no reorder was needed, `converged` when a reorder completed, `failed` when attempted order work failed, or `not_attempted` when it did not run. Where selected OpenCode sequences settle independently, a later failure preserves completed writes for the other sequences. A retry reobserves the current files; a prior success row does not prove current convergence.

Previewed claim adoption uses `would_record`; use `recorded` after a verified commit or `completed_by_install_recovery` with installed-observed provenance when existing install evidence completes it. Preserve the confirmed transitions if later work fails; `not_recorded` is for pre-effect refusal, and an indeterminate successor is `unknown_after_error`, not a receipt. Absence distinguishes `host_route`, `direct_config`, `observation_only` and `state_only`.

The optional `carrier_handoffs` has basis `plan_time_conditional_remainder`. Before and conditional rows differ; retirement array indexes are not identities. `settled`, `requalified` and `apply_complete` exist only on write results and represent independent confirmed facts; a completed unverified Antigravity attempt need not provide a new claim. `recovery_cleanup` preview rows give `kind`, with independent not-attempted/retired/still-fenced/unconfirmed outcomes on writes. Normal action counts and rollback are separate. `rolled_back` requires compensation for all attempted effects. Successful confirmed apply omits prior plan `mcp_statuses`; facts retained on failure are not inferred post-failure evidence.

Phase, outcome and typed causal facts drive JSON errors. Distinguish cancellation, stale evidence, active journal, cleanup-only authority and continuing file-set fences, including unknown observations. Do not project raw errors, secrets, local attempt internals or unverified outcomes as facts. A retained host-route attempt is not present authority, and cwd authority loss does not overwrite timeout, signal or exit evidence. Local and opaque carrier sources, subjects and order identities use `redacted:sha256:<digest>` and accompanying `*_redacted` flags. A source-derived `carrier_subject.name` uses the same rule, even if its relative path loses a `./` prefix. [CLI recovery and apply output](../../../docs/cli.md#apply) shows the result shapes.

#### Scenario: A claim commits before a later route fails

- **WHEN** confirmed apply returns an error after one verified claim transition
- **THEN** the result keeps the confirmed receipt without describing unconfirmed claims or later effects as completed

### Requirement: Select only the admitted recovery authority

`recover` SHALL select the workspace-wide state/recovery paths, not desired resources or a target filter. Active journal rollback/finalization, verified retained cleanup, permission-only recovery and explicit missing-state ownership release are distinct. Apply-journal recovery leaves independent declaration transactions alone; a [native management release journal](../interrupted-operations/spec.md#requirement-recover-native-management-release-without-replaying-host-changes) can settle its own file-set. `--legacy-user-state` selects only the old default-user operation, and `--baseline-tree` supplies [verified old skill evidence](../interrupted-operations/spec.md#requirement-recover-an-active-journal-from-recorded-authority-rather-than-desired-state). Missing-state release selects exact settled claims and bindings, can include multiple manifests sharing the statefile, and does not mutate host content.

For a [common management release](../interrupted-operations/spec.md#requirement-restore-state-for-the-recorded-release-phase), `recover` follows the recorded phase and journal format. A missing State file does not authorize `--release-output-ownership` while the journal is active.

`--declarations` selects only [the ordinary declaration pair](../interrupted-operations/spec.md#requirement-settle-a-declaration-pair-without-replaying-the-edit). It cannot be combined with `--legacy-user-state`, `--baseline-tree`, or `--release-output-ownership`. If the pair is absent or unqualified, do not fall back to another recovery kind.

Interactive confirmation authorizes the plan disclosed in that invocation. `recover --yes` selects currently eligible work under the supplied selectors, without `--expect-plan`. The work can differ from an earlier `--dry-run`, even if the recovery kind is unchanged. Approval limited to the old preview does not authorize that write. [Active and cleanup-only recovery](../interrupted-operations/spec.md) retain distinct evidence and revalidation requirements.

Follow the [permission recovery selection rule](../permission-protection/spec.md#requirement-recover-access-without-recovering-file-contents-or-replaying-the-command) when journal evidence and pending protection coexist.

#### Scenario: Journal cleanup takes precedence after a permission preview

- **WHEN** current eligible recovery changes between `--dry-run` and `--yes`
- **THEN** the write selects the current operation and reports its actual kind, rather than treating the old preview as an authority token

### Requirement: Report recovery phases without claiming unavailable retry authority

The [recovery family](../../../internal/cli/present/recover.go) SHALL distinguish planned active and cleanup-only work from retained, completed, retired and unknown authority. A freshly reclassified retained phase can disclose only that current authority. Known retired or unknown authority cannot reuse the preceding action. Terminal journal results omit `authority_kind`, operation directory, classification and old retry actions; continuing file-set fence evidence remains separate. Cleanup-only planning/retained work reports just the cleanup action and zero active obligations, without private retirement paths. GC failure after retirement is still an error but not a retry plan.

Permission recovery reports record settlement and per-destination facts; `observed_access_expansion` describes the current recovery observation, not earlier exposure. An unknown settlement does not prove the old record remains. Partial containment and failed publication return nonzero. A completed record phase can coexist with a later validation or lease error. Ownership release counts recorded claims and bindings, not changed host files. `unconfirmed` requires renewed observation rather than assuming no write, and `released` plus an error does not invite replay. Paths and typed reasons distinguish logical targets from private residue.

Declaration recovery reports `authority_kind = "declaration_transaction"` and the action (`rollback` or `finalize`) in the `planned` or `completed` phase only. `removes_lockfile: true` appears only when rollback removes a lockfile created by the interrupted write. A selected write may be `refused` before settlement or `unconfirmed` after a possible effect. Planning refusal uses `cli_error`. A completed action describes settlement, not retry authority.

#### Scenario: Journal authority was retired but garbage collection failed

- **WHEN** a final cleanup failure follows proven retirement
- **THEN** the result reports `authority_retired` and failure without presenting the already-retired recovery action as retryable

### Requirement: Distinguish state transfer from metadata format conversion

`migrate state` SHALL transfer only the default user's legacy management authority to its current XDG location. It needs exact recorded recovery for an interrupted transfer and is not arbitrary relocation, a host replay, or a cure for missing management. A completed repeat can report `already_migrated`. Preview is read-only and does not acquire mutation leases. Its result distinguishes selected state/registry locations and transfer counts from recovery directions, whose counts are omitted.

`migrate metadata` qualifies the selected State and reachable registry cohort without moving management or editing desired or host state. The [migration rules](../metadata-migration/spec.md) define reference and baseline inputs, recovery of the original selection, and inactive cleanup. The result states whether collection was incomplete; it does not grant further cleanup authority. Both commands report planning refusal through the common error family and keep a disclosed action on execution error without implying completion or retry authority. Their [result presenters](../../../internal/cli/present) own exact fields and independent versions.

#### Scenario: An operator supplies a reference for a legacy identity

- **WHEN** the current path proves the required identity but had no recorded lookup location
- **THEN** the result distinguishes an observed asserted location from a proven historical path

### Requirement: Disclose and execute only the selected MCP probe

`probe mcp-server` SHALL choose one admitted locked Claude Code or OpenCode project stdio subject, narrowing by target/scope when needed. Preview discloses exact command/args, environment bindings without values, selected-root cwd policy, timeout, possible external effects and cleanup. Confirmed interactive execution uses that request even if declaration or lock bytes change while awaiting the answer; it still needs the selected project root and current execution barrier. It can launch the exact locked stdio command to attempt protocol initialize, not edit manifest, lock, managed state or host config. Ordinary status, lock, doctor and apply do not start this probe.

Resolve the selected request's [environment references](../mcp-configuration/spec.md#requirement-resolve-environment-values-only-for-the-invocation-that-uses-them) at launch. If a source is absent, report the blocked launcher without starting it.

The probe reports launcher, initialize, authentication, endpoint health and tool inventory separately. Unsupported or inapplicable dimensions do not become an aggregate ready/healthy result. None of the evidence is a persistent install/config/trust, package/cache or skip guarantee. [Probe JSON](../../../internal/cli/present/probe.go) preserves the selected operation, effect disclosure and ordered bindings without exposing values.

#### Scenario: Lock contents change while probe waits for confirmation

- **WHEN** a reviewed interactive probe is authorized
- **THEN** the approved command cannot be replaced with a newly locked command by that edit

### Requirement: Refresh one selected locked extension without broadening authority

`refresh extension` SHALL select one exact declaration and matching refresh route. Target and scope are filters, not alternate destinations. No bulk/wildcard, ordinary apply refresh, or generic update alias is implied. The timeout defaults to `10m` and admits whole-second `1s` through `1h`; it bounds one delegated child attempt, not planning, confirmation, observation or cleanup. Immutable disclosure contains the selected timeout, root, exact argv, environment names and host effects. Runtime outcomes use the [host route contract](../carrier-routes/spec.md), not a generic product update claim.

After disclosure, changes to applicable authority, lock or host facts refuse. [Carrier refresh](../carrier-lifecycle/spec.md#requirement-treat-refresh-as-a-distinct-one-attempt-route) defines required observations, protection of already-applied settings and what can remain after one attempt.

The result distinguishes planned, refused, cancelled, observed relation, attempted-unverified, failed and partial. Timeout/cancellation/signals after start or failed required post-observation/persistence may be partial. Attempted is separate from completion and from the current relation. Preserve independent process outcome, workdir authority and both recovery-barrier axes. The detail comes from typed facts, without raw process/error output or secret values. Before a result is selected, follow the common failure rule; afterward the result remains in its own stream/family, including under the explicit stderr authorization exception.

#### Scenario: The host process times out after launch

- **WHEN** refresh observed start but the child could not finish within the disclosed timeout
- **THEN** its result does not claim no host effects or automatically retry a different route
