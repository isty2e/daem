# Managed host carrier lifecycle

## Purpose

Define how a declared extension can be observed, installed, adopted, removed, handed off, or refreshed. [Carrier declarations](../carrier-declarations/spec.md) define what can be requested; [host routes](../carrier-routes/spec.md) define admitted effects and evidence for each host. The [managed carrier executor](../../../internal/workflow/apply) and [refresh workflow](../../../internal/workflow/refresh) implement these transitions.

## Requirements

### Requirement: Establish claims from qualified selected-scope evidence

For an observed carrier, confirmed apply SHALL invoke only the locked supported install route after fresh exact absence. Malformed, ambiguous, stale, wrong-scope or unavailable selected evidence is not absence. A command result is attempt evidence only. Claim creation requires its exact fresh postcondition under the selected claim store: project statefile or shared global registry. For an affected global install, commit the verified registry claim before retiring its matching pending state. A pending install alone never grants removal authority.

When passive host evidence lacks source provenance but a specific transition can establish it, require that route's exact pending identity as well as its fresh postcondition. For an admitted route with no observer, ordinary apply instead retries the locked install/create command on every run; the host may repair or update its artifacts. `attempted_unverified` records the attempt without supplying a skip, ownership or removal claim. Neither path proves an exact installed artifact, enablement, trust, activation, or inventory of current contributions.

#### Scenario: An observed route exits zero but selected evidence is ambiguous

- **WHEN** the post-observation cannot establish the exact required relation
- **THEN** successful exit alone does not create a managed claim

### Requirement: Adopt only an exact external relation and release it explicitly

`adopt extension <id>` and ordinary `apply --manage-existing` SHALL record an external carrier without a host command only for a current, source-exact locked relation qualified for installation and removal, with an available scope-selected claim store and no conflicting claim. Eligible rows are Claude Code project/global, Codex global, OpenCode project/global and exact stored-source Pi project/global. [Local handoffs](../effect-commands/spec.md) require passive evidence.

#### Scenario: Classify an external relation

- **WHEN** an observed relation lacks a claim
- **THEN** `present_unclaimed` suggests an adoption preview for an eligible relation; missing lifecycle evidence yields `present_unclaimed_ineligible` with a blocker
- **AND** name-only, equivalent but inexact, shadowed, ambiguous, stale or source-inexact relations are not adoptable
- **AND** install recovery can complete a matching claim from its own evidence, separately from adoption

#### Scenario: An external Antigravity relation matches by plugin name

- **WHEN** the CLI observation cannot prove the marketplace source
- **THEN** neither adoption route creates a claim or invokes the host to adopt it, even if daem can record removal authority for its own installations

#### Scenario: A previously managed extension has lost its declaration

- **WHEN** an explicit exclusion identifies the relation after the user already removed its recipe
- **THEN** approved apply can release its exact own management without removing the relation or invoking the host
- **AND** a foreign claim or ineligible pending operation cannot be released; a pending Pi pin transition blocks release and cannot be cancelled by editing policy
- **AND** omission alone requests absence, with no carrier `on_absent` override

#### Scenario: Release a Pi package after a manual exclusion

- **WHEN** a manual exclusion selects a Pi package for standalone release without a lock or for the release phase of apply, and Pi servers remain active
- **THEN** qualify the exact own claim or releasable pending fact from the recorded identity and scope under leases. No server requires a replacement package, even if an earlier lock associated them
- **AND** leave the servers, their management and the installed package untouched. Do not invoke Pi or rewrite the lock to perform the release. Keep ordinary checks for the remainder of apply

#### Scenario: Release a Pi server while keeping a package

- **WHEN** the operator hands back a server entry managed alongside an explicit Pi package
- **THEN** keep the package claim and settings intact. Neither this release nor a satisfied retry needs to qualify an MCP reader

#### Scenario: Replace a package ID without reinstalling the package

- **WHEN** the operator replaces a Pi package recipe under a different ID and explicitly excludes the old ID
- **THEN** qualify the old release from its recorded identity. Do not allow duplicate carrier declarations, transfer the claim or reacquire the same scoped package in that release
- **AND** check overlap by carrier identity, not ID or raw selector. A separate adoption requires the exact stored source, even if a different selector is otherwise valid

### Requirement: Select carrier work from the workspace that owns it

Daem SHALL scope `status` and `apply` carrier work using the selected workspace's declarations and management records. Claims from other workspaces do not select targets or require host observations for this workspace. Keep those claims when deciding whether a shared effect would affect another known consumer.

#### Scenario: Another workspace has a Codex plugin claim

- **WHEN** the selected workspace has only Claude work and a different workspace has a Codex claim
- **THEN** that claim does not cause the selected workspace's status or apply to look up a Codex home

### Requirement: Derive current Codex plugin intent from the declaration

The current declaration determines intent. A stale or missing lock SHALL NOT authorize an installation using the previous declaration. An old lock entry or an unsettled install is not removal authority. Disclose an affected relation whose selected lock cannot support its requested work.

#### Scenario: An old lock still lists a removed declaration

- **WHEN** the manifest no longer declares a Codex plugin but the lock still lists it
- **THEN** do not treat the stale entry as a current request to install the plugin

### Requirement: Retain unchanged Codex claims without moving them

When the declared acquisition is unchanged, daem SHALL NOT install in a newly selected home or retire the old claim because the recorded home differs or is unknown. Report the selected and recorded locations, including an unknown recorded location. Distinguish retention from a claim of convergence in the selected home. Retaining an unchanged claim does not prevent unrelated selected work.

#### Scenario: The selected home changes but the declaration does not

- **WHEN** a settled Codex plugin's declaration and locked acquisition are unchanged and the current home differs from its recorded home
- **THEN** do not install a duplicate or rebind the claim, and report the retained claim separately from work at the selected home

### Requirement: Use Codex management records only at their qualified home

Record the qualified selected home for a new install or explicit adoption. Daem SHALL qualify an existing record at its recorded home before any effect based on that record. If qualification fails, report the affected work without changing the host or record. Qualified same-home operation includes drift repair and preserves the retained home reference.

#### Scenario: The selected home is empty while an unlocated removal is pending

- **WHEN** a pending Codex removal has no recorded home and the selected home has no matching plugin
- **THEN** absence at the selected home does not authorize settling that removal or discarding its records

#### Scenario: An install committed its registry claim before interruption

- **WHEN** selected pending work qualifies at the recorded home and its exact acquisition already committed
- **THEN** retire the matching pending install and preserve other pending facts

#### Scenario: Another workspace owns the same plugin

- **WHEN** a qualified removal may affect another workspace's claim at this home or one with no recorded home
- **THEN** keep the existing shared-consumer protection; a claim in a proven disjoint home does not block removal

### Requirement: Attach eligible legacy Codex records only with explicit location consent

Daem SHALL attach only selected settled Codex records with exact positive evidence at the operator-confirmed original home, independent of declarations. Disclose each record's observation, the home, and future authority before one confirmation. Requalify the same selection before publishing only management metadata atomically. Leave pending work and absent or unknown observations unchanged. Apply or adoption consent does not authorize attachment.

#### Scenario: Repeat attachment at the recorded home

- **WHEN** a selected record already names the supplied physical home
- **THEN** report it as already attached without changing it or blocking attachment of other eligible records, and do not ask for consent if no record will change.

#### Scenario: A declaration was removed before recording the original home

- **WHEN** the operator confirms the original home and an exact positive observation qualifies a selected legacy record there
- **THEN** attachment records that location without rewriting declarations, locks or host files

#### Scenario: The supplied home is empty

- **WHEN** an attachment has no qualified positive evidence at the confirmed home
- **THEN** leave the existing claim and any pending facts intact

### Requirement: Remove only exact managed relations without remaining known consumers

Retirement SHALL require exact managed authority and fresh selected evidence. An already-absent relation with no pending removal can retire just its claim, without separate coupled-cleanup proof or deletion. If a removal is pending, require the full recorded postcondition. To start removal work, use only an admitted [host removal route](../carrier-routes/spec.md) with no remaining daem-known shared consumer; an unsupported route stops before invocation. The route's fresh absence condition, not exit status, settles it. Partial or uncertain outcomes retain the pending record and claim until fresh evidence settles or qualifies retry. Daem does not discover ambient host consumers outside its management.

Coupled deletion for one managed removal does not permit broad prune, unrelated cache/dependency/state deletion, credential/trust changes or disablement of contributions. Scoped evidence and the host route define what gets retained.

#### Scenario: A previous uninstall failed but fresh required evidence now proves absence

- **WHEN** the pending removal still matches the selected claim and its route allows settlement from that absence
- **THEN** settle it without blindly invoking uninstall again

### Requirement: Retire the affected handoff set before acquiring its replacements

An admitted source handoff SHALL keep the owner, carrier, target and scope and apply from the final manifest. Verify removal and conditional acquisition eligibility before effects, including pending and shared-consumer blockers. An admitted Pi pin change uses its in-place install transition instead. Otherwise retire the whole affected old set, including a swap or transfer to another extension ID, and settle matching pending removals. Read fresh state and qualify the remaining work before any of the new acquisitions. Unrelated deletions stay in their ordinary phase.

Completed retirement survives a failed acquisition; a retry can use the same final manifest. A handoff is not an atomic swap, claim reassignment, or rollback. Retention follows each host route. Reinstalling does not preserve old package entry options or copy a desired local source out of an old checkout. Pi and OpenCode order still use fresh evidence and the applicable extra consent.

If retaining exact external host state is intended instead, use explicit release then eligible adoption. Antigravity replacement with a source that has no observer can finish without a new claim; a prior unobserved installation did not supply old removal authority.

#### Scenario: Two managed declarations swap sources

- **WHEN** both old relations and conditional acquisitions qualify for a handoff
- **THEN** apply settles both retirements and requalifies the remainder before either acquisition, without promising that a failed install restores the old relation

### Requirement: Keep a managed Pi Git pin transition exact and resumable

An admitted pin change SHALL keep the extension ID, locator spelling, target and scope, with full lowercase hexadecimal old and new commits. Require an exact selected-scope settings relation and refuse ambiguous rows or another declared or known managed consumer sharing the checkout, even via a different pin or transport alias.

Before invoking the scoped install, record the exact old claim, provenance and requested new pin. Update the claim only on successful execution plus fresh observation of the exact new relation, with `pin_transition_observed` provenance. Native Pi may already reset/clean the checkout or run dependency scripts before publishing settings. On failure or uncertainty preserve the old claim and pending request until verified settlement. A history persistence failure after a proven commit does not restore the old claim.

Retry requires the same desired target and unambiguous exact old or new settings. Even if settings already show the new pin, retry invokes Pi; observation alone cannot settle the transition. Missing, third-pin or ambiguous relations need operator repair first. Pending pin state blocks removal, release, adoption and refresh of the affected relation; Pi refresh also checks known pending pins in the other scope because its route is not scope-local. Generic recovery does not replay or cancel the host pin change.

#### Scenario: The child left the new pin in settings before interruption

- **WHEN** daem still has the old claim and exact pending transition
- **THEN** it keeps that claim until a newly authorized retry succeeds and verifies the exact target

### Requirement: Treat refresh as a distinct one-attempt route

Refresh SHALL run only the one explicitly selected locked route under the [refresh interface](../effect-commands/spec.md#requirement-refresh-one-selected-locked-extension-without-broadening-authority). For an observed route, require fresh exact presence and reobserve afterward. Otherwise a successful attempt is unverified, not package convergence. Do not retry, substitute install, or automatically roll back after start.

Refresh accepts already-applied native keys and dedicated files under the applicable settings-rewrite and physical-separation rules. It cannot apply pending settings or ownership changes. Unexpected content changes stop the operation without automatic repair. The same [permission protection](../permission-protection/spec.md) applies: remove access added by the child, retain tighter modes, and settle interrupted protection separately from the route.

#### Scenario: A refresh rewrites Codex settings with tighter permissions

- **WHEN** post-observation proves required settings content still matches
- **THEN** daem leaves the tighter mode in place instead of restoring the earlier access
