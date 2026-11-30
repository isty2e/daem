# Platform support

For agent and resource coverage, see [Feature Support](features.md). This
page helps diagnose operating-system and filesystem restrictions.

## Official Support And Verification

Official release binaries target Apple silicon with macOS 26 or newer and
`linux/amd64`. Use [Install](install.md) to select one. Repository CI
cross-builds `darwin/amd64`, `linux/arm64`, `linux/386`, and `windows/amd64`
in its compile-only lanes. Those lanes do not establish runtime support,
even when separate jobs test individual platform capabilities.

## Command Availability

A build outside official support can still attempt a workflow when the
required implementation and runtime are available. For example, a
`linux/arm64` build can run `lock` or `apply` through the ordinary source,
filesystem, and workspace checks. That is not an official support guarantee.

Apply, recovery, migration, declaration authoring, locking and comparison
check for the complete workspace implementation before they begin, including
when previewed. Windows and other builds without that implementation refuse
these workflows. macOS builds also need the runtime version below. Help and
version remain available; `list`, `status`, and explicit `probe` use their
own operation checks. See the [workspace preflight rules](../openspec/specs/platform-and-distribution/spec.md#requirement-separate-platform-admission-from-buildability).

### Linux Recovery

Finish pending recovery before rebooting, remounting an affected filesystem,
or changing kernels. If a journal survives from another boot, follow
[Recovery Journal From An Earlier Boot](troubleshooting.md#recovery-journal-from-an-earlier-boot).
See [Linux journal provenance](../openspec/specs/host-mutation/spec.md#requirement-bind-linux-journal-work-to-boot-and-mount-provenance)
for required evidence and the legacy kernel fallback.

### Artifact Paths

Use the actual stored spelling of names selected inside a source directory or
archive. The leading absolute path is resolved by the native filesystem.
[Artifact path admission](../openspec/specs/platform-and-distribution/spec.md#requirement-qualify-artifact-paths-for-exact-source-operations)
explains the identity evidence daem needs to read and verify an artifact.

### macOS Runtime Floor

Older macOS releases can refuse directory renames used for atomic publication
or removal when the directory has no write bit. Workspace workflows on both
Apple silicon and Intel require an observed macOS version of 26.0 or newer.
If `doctor` cannot read the version, check `/usr/bin/sw_vers --productVersion`.
If the version is below the floor, use a newer macOS runtime.

### macOS Metadata During Writes

If replacing a file fails on an ACL or file flag, check the
[metadata-preservation rules](../openspec/specs/host-mutation/spec.md#requirement-preserve-supported-metadata-when-changing-file-contents-or-access)
before retrying. File replacement and
[permission-only recovery](troubleshooting.md#permission-only-recovery)
do not preserve the same attributes: recovery changes access on the existing
file.

### Linux Metadata During Writes

If replacement cannot establish the original SELinux context, check whether
the invoking user can set that context. Review the
[Linux metadata rules](../openspec/specs/host-mutation/spec.md#requirement-preserve-supported-metadata-when-changing-file-contents-or-access)
before changing policy or retrying. A dry-run success does not test these
filesystem writes.

## Diagnosing Platform Problems

Use `daem version` to identify the build and `daem doctor` to check the
environment. When the workspace runtime is available but the build is outside
official support, `doctor` warns and runs the usual checks. When a workspace
prerequisite is missing, it reports the reason and still shows independent path
errors and checks. Dependent checks are marked unsupported or skipped.
See the [diagnostic rules](../openspec/specs/platform-and-distribution/spec.md#requirement-preserve-the-unsupported-platform-diagnostic-boundary).

## Path Descriptions

On NFSv3, keep to a single client and writer against a manifest or destination.
If a rename reports an indeterminate result, keep the candidate artifacts
and follow [NFS troubleshooting](troubleshooting.md#nfs-backed-home-or-workspace).
The [supported NFSv3 scope](../openspec/specs/host-mutation/spec.md#requirement-preserve-the-supported-nfsv3-single-client-boundary)
does not include exclusion of other clients or guarantees about a server
outage. For Darwin case and normalization rules, see
[native namespace revalidation](../openspec/specs/host-mutation/spec.md#requirement-revalidate-native-namespace-and-mutation-identity).
