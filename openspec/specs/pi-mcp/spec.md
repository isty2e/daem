# Pi MCP configuration and readers

## Purpose

Manage Pi server entries independently of reader packages. The [host guide](../../../docs/host-integrations.md#pi-mcp) explains the supported settings, reader diagnostics and how to upgrade existing management records.

## Requirements

### Requirement: Manage one Pi server entry per binding

Daem SHALL publish a Pi stdio binding as one strict JSON `mcpServers` entry in project `.pi/mcp.json` or `mcp.json` under the selected Pi agent root. Compare command, ordered arguments and symbolic environment references. Keep ordinary document, ownership, exact adoption and physical location checks. A server does not select a reader, assert runtime readiness or admit Pi import.

#### Scenario: Publish a new entry without a Pi executable

- **WHEN** an admitted project binding maps `TOKEN` to `DEMO_TOKEN` and no package or Pi executable is present
- **THEN** the approved write publishes the declared command, arguments and `${DEMO_TOKEN}` reference, with no enablement, exposure, lifecycle or transport defaults
- **AND** a subsequent clean check establishes configuration convergence only

#### Scenario: Update an entry with reader options

- **WHEN** a managed command changes and the live entry contains an explicit `type: "stdio"`, boolean `enabled` or `disabled`, or string `exposure` or `lifecycle`
- **THEN** preserve those options and capture their actual values for recovery; a difference in those options alone does not request a write
- **AND** refuse unsupported managed fields, malformed options, non-stdio transport, JSONC and alternate server-map keys rather than rewriting them as the supported form

#### Scenario: Keep unrelated authority intact

- **WHEN** another file contains the same name or a different unmanaged entry occupies the selected address
- **THEN** leave the other file alone and treat the different entry at the selected address as a conflict. Refuse project and agent-root locations that alias the same physical entry
- **AND** ordinary authorized removal removes the selected managed entry including its options, not siblings or packages. Release leaves the entry untouched

#### Scenario: Two names map to one builtin tool namespace

- **WHEN** active Pi bindings include a name outside `[A-Za-z0-9_-]+` or distinct spellings such as `a-b` and `a_b` with the same case-sensitive name after replacing hyphens with underscores
- **THEN** refuse the new binding set. Check across both scopes after exclusions. Allow the same spelling at separate scopes. Never use the normalized name as server identity

#### Scenario: An unmanaged name would collide with an insertion

- **WHEN** the actual candidate would add `a-b` alongside a surviving `a_b` in the selected file, including re-entry after retirement or a late sibling edit
- **THEN** block the colliding insertion. Only publish a rechecked remainder under the [deferral rules](../effect-commands/spec.md). Apply the rule to newly present keys against all surviving valid Pi names, independent of management and iteration order
- **AND** a pair already present in the file or an unrelated key such as `my.demo` does not itself block other work, including legacy comparison and removal. Do not inspect a second file to decide this write
- **AND** do not turn a missing, still-managed Pi entry into an insertion. Apply the existing missing-output conflict rule

#### Scenario: An approved removal would clear the namespace

- **WHEN** an otherwise admitted candidate removes `a_b` and introduces `a-b` in the same file
- **THEN** judge the final map. If the removal is later deferred or fails to qualify, the insertion cannot proceed alongside `a_b`. Renaming does not transfer ownership

### Requirement: Keep Pi packages independent of server entries

Daem SHALL treat an explicit Pi package as an ordinary extension. A server creates no package request, prerequisite, ordering edge, claim or release authority. Package operations confer no authority over server entries. Reader evidence cannot block or authorize file management.

#### Scenario: An operator keeps an older extension

- **WHEN** a Pi server and an explicitly selected `pi-mcp-adapter` coexist, including an otherwise valid prerelease or a different major version
- **THEN** lock retains the package request as declared and does not qualify it against a server version range
- **AND** omitting or excluding the server does not retire the package. Releasing the package does not retire, reconfigure or block the server

### Requirement: Preserve retained Pi entries when upgrading their records

Daem SHALL verify each retained Native or Adapter entry under both the recorded and current formats. Only approved apply can change the management record. Preserve its subject, address, owner and complete entry value. An upgrade alone cannot write the file. A separately authorized retirement in that document can remove the omitted sibling in the same recoverable operation.

#### Scenario: Preserve an installation through the upgrade

- **WHEN** the previous managed baseline matches the observed entry and its stdio fields match the new lock at the same address
- **THEN** disclose a management-only change. Without any sibling to remove, preserve file identity, bytes and mode
- **AND** on interruption retain the recorded before and expected after evidence. Once settled, the unchanged binding needs no further transition

#### Scenario: The old entry or new request differs

- **WHEN** the entry is missing, unreadable under either format, differs from the old baseline, or the request changes the command, argument order or environment references
- **THEN** refuse conversion without creating, repairing, deleting or adopting the entry. Explain what must be restored or changed separately

#### Scenario: The operator does not want to keep managing an old entry

- **WHEN** an exclusion selects an eligible local release instead of a retained binding
- **THEN** hand back the recorded entry without conversion or a reader prerequisite. An exact exclusion can refer to an old name such as `my.demo` without declaring it as a new server

#### Scenario: Remove a managed entry rather than releasing it

- **WHEN** a server no longer has a recipe or an exclusion and ordinary removal is due
- **THEN** use the recorded format, ownership and baseline to qualify that removal. Preserve unrelated entries and refuse unsafe or stale changes
- **AND** report the selected entry being removed, not the absence of a running server. Another definition can become active; do not select a fallback or remove a package on that basis

#### Scenario: Retain one server and retire another from the same earlier installation

- **WHEN** `good` matches both views and `my.demo` is omitted, still managed and eligible for deletion from the same Adapter document
- **THEN** one approved apply removes only `my.demo` and updates the record for `good`. Disclose both effects. Never require publication, adoption or release of `my.demo` first
- **AND** preserve the full value of `good`, including reader options, and unrelated siblings. A proven absence can retire management without a file write. Interruption uses the same operation's before and after evidence; retry after settlement repeats neither change

#### Scenario: A current-format sibling already exists

- **WHEN** an earlier server is eligible for retirement beside an unchanged current entry with reader options the old format cannot interpret
- **THEN** verify the current entry under its own contract and preserve its entire value. Only the old entry belongs to the retirement selection. A file requiring two distinct legacy formats is blocked rather than interpreted with a guessed format

#### Scenario: A document requires work that cannot be combined with the upgrade

- **WHEN** legacy work would coincide with an insertion, acquisition or content update in the same file
- **THEN** block the combination even under `--ignore`, preserve independent assessments and explain how to stage new work after the upgrade and retirements. Do not implicitly release a server
- **AND** when the combination itself is supported, apply the [conflict rules](../effect-commands/spec.md) to the whole upgrade group
