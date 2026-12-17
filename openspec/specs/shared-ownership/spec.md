# Shared ownership

## Purpose

Define authority to manage an output when manifests share a physical destination or data namespace. [Output ownership](../../../internal/output/ownership) and [carrier claims](../../../internal/effect/storage/carrierclaim) implement separate registries. [Managed output](../managed-output/spec.md) owns the content comparison; [carrier lifecycle](../carrier-lifecycle/spec.md) describes relation settlement.

## Requirements

### Requirement: Prevent overlapping managed output claims

Daem SHALL permit one owner per whole output or overlapping configuration projection. Disjoint contributions in one file can have different owners when editable losslessly. Compare physical destination and projection: aliases, unselected targets and equal payloads confer no co-ownership. Multiple consumers of one declaration are not multiple owners. Report `ownership_conflict` with the observed owner when available.

#### Scenario: Two manifests select disjoint MCP bindings in one settings file

- **WHEN** each has an admitted independent contribution at the same physical document
- **THEN** neither needs authority over the other’s binding or over the entire document

#### Scenario: One manifest tries to adopt an output reserved by another

- **WHEN** acquisition or release is interrupted
- **THEN** claims remain reserved or active until settlement; even a missing journal cannot establish vacancy for another owner

#### Scenario: A manifest changes before its owner runs apply

- **WHEN** a user edits policy or removes the recipe
- **THEN** the edit leaves claims intact; apply settles a qualified release or ordinary retirement, including retirement of an already absent native configuration
- **AND** `release` cannot substitute for missing-State recovery or use its authority

### Requirement: Keep stored references, claims, and observations distinct

A recorded document binding SHALL identify an owning state authority, its logical destination and the physical namespace it observed. The binding does not reserve a path, grant mutation authority or prove the current namespace still matches. Output claims and bindings are independent of carrier claims. Multiple known manifests may consume a carrier; each relation keeps exact target, scope, source, route and owner evidence. Neither registry enumerates ambient consumers or supplies general package-store ownership.

#### Scenario: A binding survives a filesystem change

- **WHEN** the selected destination no longer identifies the bound namespace
- **THEN** the stored binding does not let daem act on the new file as if that namespace were unchanged

### Requirement: Reject reconstruction of a lost installed baseline

When the selected statefile is absent but output claims for it remain, a command needing the applied baseline SHALL refuse instead of initializing fresh ownership. This includes reserved claims, even when missing or unsettled recovery prevents their release. Desired sources, lock contents, current host bytes, and the claimant's registry entry cannot reconstruct what was last applied. A binding or permission protection alone does not establish lost state; any independent document fence still applies. A retired state location is not an empty active baseline.

`recover --release-output-ownership` can explicitly release the exact selected absent statefile's settled output claims and document bindings, including claims from other manifests sharing that state selection. Revalidate absence, owner/location identity, authority fences, and the eligible claim set before writing. A restored statefile, unexplained ownership, reservation, pending recovery or unresolved relocation requirement refuses release. Release leaves installed outputs, other owners and the separate carrier registry intact. It does not settle a journal, file-set fence, or pending [permission protection](../permission-protection/spec.md). Those outputs no longer have the released claims or their old baselines; managing them again requires eligible exact adoption. A usable matching backup instead allows the operator to restore the original baseline without releasing ownership.

#### Scenario: A backup is restored while release waits for confirmation

- **WHEN** the selected statefile is no longer absent at execution
- **THEN** release refuses rather than discarding the claims for a now-present baseline
