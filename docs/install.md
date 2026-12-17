# Install, Upgrade, And Roll Back

Daem publishes binaries on [GitHub Releases](https://github.com/isty2e/daem/releases)
for macOS 26 or newer on Apple silicon and Linux on x86-64. Windows and other
targets are not supported releases. See [Platform Support](platforms.md) for
the full support policy.

## Install

If daem is already installed, follow [Upgrade](#upgrade). For a new
installation, download the installer and run it:

```sh
curl -fsSL https://raw.githubusercontent.com/isty2e/daem/main/install.sh -o daem-install.sh &&
  sh daem-install.sh
```

The default is the latest stable release, installed at `~/.local/bin/daem`.
The script requires `curl` and standard Unix tools, including `tar`, `awk`,
`install`, and `shasum` on macOS or `sha256sum` on Linux. Go is not required.
It does not use `sudo` or edit shell profiles.

Use `--version` with the released tag you want to install, or choose a different
installation directory:

```sh
sh daem-install.sh --bin-dir "$HOME/bin"
sh daem-install.sh --help
```

The download above gets the installer from `main`, even when you select an
older binary. Keep the script to use it later for offline rollback.

If the installation directory is not on `PATH`, the installer prints a
reminder. For the default directory, add this to the appropriate shell startup
file, or run it in the current shell:

```sh
export PATH="$HOME/.local/bin:$PATH"
daem version --json
daem --help
```

### What The Installer Checks

Platform/runtime checks precede network access and destination changes. A
translated x86-64 macOS shell selects Apple silicon only with
`sysctl.proc_translated=1`; Intel Macs remain unsupported. The binary also
checks its runtime floor.

For a new installation or an upgrade, the installer checks:

- The downloaded archive matches its exact SHA-256 checksum entry.
- The archive has exactly one entry: a regular executable named `daem`.
- The staged executable's [`version --json`](cli.md#version) matches the selected
  release tag and its resolved commit, that commit's committer timestamp and
  `go.mod` toolchain, and the native OS/architecture. It must report
  `vcs = "git"` and `source_state = "clean"`.

Download, validation or preparation failure preserves both current and previous
executables. The installer attempts to clean its temporary staging on exit and
handled interruption.

These checks detect transfer/assembly errors, not publisher provenance or
immutability: archive, checksum and metadata share GitHub's authority. Verify
the expected repository and HTTPS endpoints.

## Upgrade

Before upgrading from v0.7.2, run `daem status` with v0.7.2 for each manifest
that uses the same daem data directory. By default, this includes your user
manifest and any project manifests you use. Select each one with `--manifest`.
If an `apply` was interrupted, run `daem recover --dry-run` for that manifest,
review the plan, and finish recovery there with `daem recover` before switching
versions. A write in another project can upgrade the shared ownership registry
to a format v0.7.2 cannot read, even if the projects manage different files.
For journals from earlier releases, follow the
[version-specific recovery precautions](troubleshooting.md#pre-10-durable-authority-schemas).

If you manage Pi MCP servers, save the previous manifest and lockfile and
coordinate the upgrade across all writers sharing the manifest or data directory.
The same manifest v1 text can mean different things to different versions.

Run the installer again to select the latest stable release, or pass an exact
`--version`. You can also repeat the download command above to get the current
installer first.

```sh
sh daem-install.sh
```

The replaced executable is retained as `daem.previous` in the same directory.
Reinstalling identical executable bytes leaves that backup alone. If you used
`--bin-dir`, pass the same directory when upgrading or rolling back.

Executable and backup replacement is not one atomic transaction. If final
replacement fails after backup publication, the current executable remains but
`daem.previous` may now contain that same executable. Do not run concurrent
installers against one directory.

Check the new binary with `daem version --json`. If you manage Pi MCP
servers, follow [Upgrading Pi MCP](#upgrading-pi-mcp) below. Otherwise,
before running a mutating command with the new binary:

```sh
daem status
daem apply --dry-run --diff
```

Upgrading the executable does not rewrite manifests, lockfiles, statefiles,
host configuration, recovery state, or managed output. Normal daem commands
may migrate or reject persisted formats according to their own contracts.

### Upgrading Pi MCP

A Pi MCP declaration now requests just an entry in `mcp.json`. In v0.7.2,
omitting `backend` selected Adapter and required a package. **Even if your
TOML needs no edit, check the lock and each workspace's management records.**
Follow the [recovery precautions above](#upgrade) first. This version cannot
recover pre-v15 journals, including v13. For supported interrupted operations,
`recover` uses the recorded evidence, not the manifest's current MCP syntax.

The commands below assume the project manifest in the current directory.
For a different workspace, pass the same `--manifest` to every command.

#### Prepare the manifest

1. Keep `version = 1`. Delete `backend` from every `[[mcp_server]]`, even on
   excluded recipes. Remove the field entirely, whether its value is `"native"`,
   `"adapter"`, `"shared"` or empty. Don't add anything if it was absent.
2. Keep the names, scopes, commands, argument order and environment references
   of servers you want to keep managing. Check [Pi names](manifest.md#mcp-servers)
   and [the file format](host-integrations.md#what-changes-in-the-file).
   Older Adapter files may use JSONC or `mcp-servers`, which daem won't convert.
3. Keep existing `[[extension]]` declarations, including any `pi-mcp-adapter`
   added by an older helper. Deleting a declaration can request an uninstall.
   Decide separately whether to keep managing the package, remove it or
   [leave it installed](#keeping-installed-content).

#### Choose what to do with older names

Suppose you want to keep managing `good` but the same project file also
contains `my.demo`. That second name can't enter a new Pi lock.

- **Delete the managed entry:** omit its Pi recipe and any matching exclusion.
  Apply can remove `my.demo` under its old rules while upgrading the record
  for `good`. A new name is a separate installation. Do not add it yet.
- **Keep the entry but stop managing it:** exclude the exact name. To keep
  the recipe, preview the exclusion and then write it:

  ```sh
  daem unmanage mcp-server my.demo --target pi --scope project --dry-run
  daem unmanage mcp-server my.demo --target pi --scope project
  ```

  Alternatively, with or without the recipe, add this to the manifest:

  ```toml
  [[unmanaged]]
  resources = ["mcp-server/my.demo"]
  scope = "project"
  targets = ["pi"]
  ```

  Review the release in ordinary apply after relocking, or preview and
  approve a local handoff now, without a current lock:

  ```sh
  daem release mcp-server my.demo --target pi --scope project --dry-run
  daem release mcp-server my.demo --target pi --scope project
  ```

  Release requires the recorded ownership and no blocking pending operation.
  It doesn't require the live entry to match and doesn't change it.

#### Review the lock and apply in each workspace

Review each preview before proceeding. Run `daem lock` if the lock is stale
or missing:

```sh
daem lock --dry-run
daem lock
daem apply --dry-run
```

Read the action for each server. The `--diff` file count does not include
individual `mcp.json` entries, even when the plan removes one.

An older Native or Adapter binding needs a new lock before publication, even
if daem can read the old one. The `pi-shared-mcp-stdio-v1` identifier already
means the current format. You don't need to relock or change management just
because it says `shared`. [Schema 6 replacement](#lockfile-schema-9) doesn't
show a comparison, so check the new lock and the apply preview.

For each retained Native or Adapter record, daem checks that the same entry
still matches both the recorded baseline and the newly locked stdio fields.
A matching upgrade changes only management, keeping the owner, file identity,
bytes and permissions. If a sibling also needs removal, only that deletion
changes the file. A sibling already absent can leave management without a
write to the file. An old lock alone doesn't prove this workspace manages an
entry. Review any proposed creation or [adoption](cli.md#adopt) separately.

If the preview is correct, confirm `daem apply` and check `daem status --check`.
Only then add or edit declarations for that file, relock and review any new
adoptions. If the preview is blocked, see [Pi MCP troubleshooting](troubleshooting.md#pi-mcp-entry-is-blocked-or-missing-in-pi).

### Keeping installed content

Upgrade all readers of a shared manifest before adding
[`[[unmanaged]]`](manifest.md#management-exclusions). Older readers reject
the field. Do not delete exclusions to force a downgrade: that can bring
resources back under management or request their removal. Settle interrupted
operations with a compatible version first.

In v0.7.2, `unmanage extension` also released local management. Now
[`unmanage`](cli.md#unmanage) keeps the recipe and records the exclusion.
Follow it with [`release`](cli.md#release) for a local handoff. Update scripts
that parse [authoring and reconciliation JSON](cli.md#json-schema-contract).
For hooks, an existing unowned handler needs explicit adoption even if daem
already manages other handlers in that file.

### Lockfile Schema 9

New lockfiles use schema 9. It records the revision used to list each skill
group and checks which configuration keys belong in the lock. `status` and
`apply` still read valid schemas 6–8 without rewriting them. Upgrade everyone
who reads a shared lockfile before committing a new one. Keep the old lock
if you may need to roll back the executable.

Older locks do not record a separate revision for an `include` group. If
`lock` cannot determine which Git commit to keep, use the matching manifest
to review `daem update --dry-run`. Run `daem update` if you want those
versions, or set `ref` to a full commit ID and run `daem lock`. When upgrading
a lock with key-managed configurations, `update` may need their original
sources to verify the keys it would retain.

If your lockfile is schema 3–5, or daem reports that the schema 6 contents
cannot be used as a locked plan, preview and regenerate it explicitly:

```sh
daem lock --dry-run
daem lock
daem status
daem apply --dry-run --diff
```

`lock --dry-run` compares valid schema 7 and 8 locks. For schema 6, `lock`
preserves usable version choices but reports a replacement without a
comparison. If the old contents are unusable, daem resolves the manifest
afresh. Review the new lock and the apply preview before applying.

Other unsupported schemas remain refusals; these commands do not grant a generic
lockfile migration or downgrade path.

For automation, `outdated` now checks for upstream updates against an existing
lock. Use `lock --dry-run` to check working changes. Update your decoder for
[lock comparison JSON v7](cli.md#lock-comparison-json), including
`skill_listing_changes` and `null` for unavailable comparisons.

## Roll Back The Executable

Restore `daem.previous` without network access:

```sh
sh daem-install.sh --rollback
```

Before replacing the installed executable, the installer runs `version --json`
on a staged copy of `daem.previous`, including for source builds. It does not
print the check's JSON. If the check fails, the installer reports the failure
and leaves the current executable in place. On success, it reports the restored
path and notes that managed data was not rolled back. `--rollback` cannot be
combined with `--version`.

Rollback restores only the executable. Manifests, lockfiles, statefiles, recovery
journals, shared ownership records, and host changes remain in place. If you
find a pending v0.7.2 journal after switching binaries and have made no writes
with the new version in any workspace sharing the data directory, switch back
to v0.7.2 with its original manifest and lock to finish recovery, then upgrade
again. If `daem.previous` is v0.7.2, use `--rollback`. Otherwise, install
v0.7.2 in a separate directory with `--version v0.7.2` and `--bin-dir`, and
run that copy for recovery.

After the new version writes in **any** workspace sharing that data directory,
finish recovery with a compatible version. Swapping binaries or restoring
only the manifest cannot roll back management records.

If the previous executable rejects data written by the newer version, use the
newer verified release for that data. If the old version refuses the shared
registry **and** the new version refuses the journal, stop and preserve the
journal, its backups, the statefile and the shared registry for diagnosis.
Do not delete or hand-edit them to force a downgrade.

## Release Mutability

`v0.1.0` remains mutable. Published tags/assets may change or disappear; an
exact version and co-published checksum do not prove historical immutability.
Latest is discovery, not artifact identity.

## Diagnostics

If metadata or downloads fail, check connectivity and GitHub API rate limits,
then retry. If latest discovery fails, `--version` selects an exact release
without that discovery step; it still needs the selected release's metadata
and assets.

Start an installation report with `daem version --json` and platform details
from `daem doctor --all-targets`. For workspace problems, use
[Troubleshooting](troubleshooting.md). Review local paths and machine-specific
information before sharing diagnostics.

## Build From Source

Source builds are intended for contributors and unreleased development
testing. They are not substitutes for native release-lane evidence:

```sh
git clone https://github.com/isty2e/daem.git
cd daem
go install ./cmd/daem
```

Use the Go version and toolchain in [`go.mod`](../go.mod). A source build normally
reports a development or pseudo-version rather than an official release tag.
