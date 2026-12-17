# Native document lifecycle

## Purpose

Define how selected settings and dedicated whole configuration files settle, move, or change ownership. [Agent configuration](../agent-configuration/spec.md) defines admitted placements, atomic values and byte editing. [Capture and replacement](../native-value-commands/spec.md) define their distinct CLI approval boundaries.

## Requirements

### Requirement: Compose only the selected contributions to a physical document

When a direct combination is admitted, daem SHALL apply only its selected contributions and preserve foreign and unselected values. Codex MCP and managed keys in the same `config.toml` use one composed write and recovery. Direct native keys, instructions, skills and independent MCP work can share one recovery operation; compensation before state commit may restore this direct work together. A conflicting selected key requires explicit replacement, not implicit permission from ordinary apply or adoption.

When removing managed keys, retain the containing file and structural parents, including generated empty objects or tables. Selecting an explicitly empty object as an atomic value is different: removing that selection deletes the value. Preserve unrelated values, empty objects and comments under the [structured editing rules](../agent-configuration/spec.md#requirement-limit-structured-editing-to-the-selected-values). Successful state records do not retain parent-construction or formatting history. [Apply lifecycle](../apply-lifecycle/spec.md#requirement-reconcile-order-from-the-current-selected-relations) covers composing already installed Pi package order with keys in the same settings layer.

#### Scenario: Removing the last managed child leaves an empty table

- **WHEN** the only selected change is removal of a managed child of `features`
- **THEN** daem can leave the empty table and preserve unrelated settings rather than restoring an inferred prior document

#### Scenario: A host replaces a managed key's ancestor with a scalar

- **WHEN** a managed nested key is blocked by a host value at its ancestor and apply defers that conflict
- **THEN** apply leaves the ancestor and the blocked key's management unchanged while applying independent keys in the same document

### Requirement: Verify the keys needed by the selected operation

For `ownership = "keys"`, `status` and ordinary `apply` SHALL parse required working sources in the declared grammar. Require a new lock if a required atomic path or normalized value changes or disappears. With a [verified lock](../lockfile/spec.md#requirement-distinguish-a-complete-locked-key-set-from-a-partial-one), an independent addition alone neither blocks work nor invalidates approval against that lock. Whole documents and immutable inputs retain exact checks.

#### Scenario: A sibling arrives after a named preview

- **WHEN** `/timeout` appears beside an unchanged selected `/model` after preview and changes no other fact the plan needs
- **THEN** the approved update of `/model` can proceed without taking over `/timeout`, even though the working file hash changed
- **AND** a missing or changed `/model` instead blocks the update until relocking

#### Scenario: An atomic parent replaces a key marked for removal

- **WHEN** `apply --only agent-config/preferences` would remove `/ui/model` and the working source now supplies an atomic `/ui`
- **THEN** the overlapping parent blocks deletion just as a restored `/ui/model` would
- **AND** the return check gives no authority to write the parent or select an unlocked key with `--key`

### Requirement: Retire or move dedicated documents without writing a drifted old path

Daem SHALL delete a removed dedicated document only when its live content matches the recorded baseline. A removed native key or dedicated file that is already absent follows the [managed output retirement rule](../managed-output/spec.md#requirement-retire-management-after-confirming-absence). Dropping a selection does not authorize deletion of a changed value.

#### Scenario: Release a dedicated file or a selected key

- **WHEN** the user requests an explicit [management release](../managed-output/spec.md#requirement-relinquish-own-management-without-removing-the-output)
- **THEN** daem keeps the current file or selected key value, including any local edits

#### Scenario: Move a dedicated file

- **WHEN** the same ID has a newly locked path, target or scope
- **THEN** a move requires a distinct, admitted and absent destination; an alias of the same physical file is not a move
- **AND** a conflicting old baseline or any occupied new destination blocks the move
- **AND** a move across targets with `--target` requires both targets in one apply

#### Scenario: The old dedicated file is already absent

- **WHEN** the same declaration moves to an admitted unused destination with verified authority
- **THEN** apply can create the new file from the locked source and retire the old claim without writing or deleting anything at the old path

### Requirement: Transition key and whole-document ownership explicitly

A whole-to-keys transition SHALL retain the same declaration ID, target, scope and destination. Retain only the keys supplied by the selected source; released content remains in the file. Empty selection releases the whole-file claim without deleting the file. If the live file matches its recorded whole-file baseline, the transition can bring the selected keys to their locked values in the same apply. If the whole file has changed, even only in formatting, every retained key must already match the locked source. In that case the transition changes management without rewriting the file. An approved capture can first align a writable local source with the live values. Make any further desired-value edits after narrowing a changed file.

Before state commit, rollback of narrowing can restore exact prior file bytes when the current file still matches the post-write bytes. If released content changed after the write but selected facts still qualify, restore only selected values and preserve external edits to released values and unrelated comments. A third selected value refuses recovery. Keep current permissions. After state commit, finalize without replaying host writes.

The reverse transition keeps the same declaration ID, target, scope and destination. It requires `apply --manage-existing` and an existing whole file exactly matching the locked dedicated source, including comments and formatting. It replaces exactly that declaration's key records with whole ownership without rewriting bytes or changing mode. A missing file, content mismatch, conflict, or another document participant's authority blocks widening.

#### Scenario: A matching whole-file baseline allows changes to retained keys

- **WHEN** the live file still matches the whole-file baseline and the locked source changes a retained key
- **THEN** apply can update that key during narrowing without changing released values

#### Scenario: A narrowed file has a new edit outside the retained keys

- **WHEN** pre-commit recovery can still verify the selected values but released content no longer matches the exact post-write file
- **THEN** recovery restores only the selected values and leaves the newly edited released content intact

#### Scenario: Widening would absorb another declaration's keys

- **WHEN** the proposed whole source matches the document but another participant holds key ownership there
- **THEN** exact byte equality does not authorize whole ownership

### Requirement: Release and reselect an individual managed key

A key-owned declaration SHALL allow release of an independently managed atomic key. Keep its current value or absence, structural parents and sibling management. A key selection cannot split a whole-file claim or change the ownership mode. If a released key is selected for management again, qualify that key independently of any retained document binding or sibling claim.

#### Scenario: A released key changes while its sibling remains managed

- **WHEN** the user releases one of two keys, edits it, then reactivates its original recipe while the other key is still managed
- **THEN** ordinary apply cannot overwrite or adopt the differing value, even with `--manage-existing`
- **AND** the other key retains its own baseline and claim

#### Scenario: The last managed key is released and later returns

- **WHEN** the last key is released, then its recipe becomes active again and the unowned key still matches exactly
- **THEN** release leaves the file intact and drops only the claims and bindings no longer needed
- **AND** eligible, explicitly approved adoption records the key again without writing its value
