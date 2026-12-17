# Source acquisition

## Purpose

Define the supported ways to identify an input artifact, the boundary of the artifact, and what daem may reuse. The [source parser](../../../internal/supply/source), [Git backend](../../../internal/supply/source/backend/gitcli), and [S3 backend](../../../internal/supply/source/backend/s3object) implement these contracts.

## Requirements

### Requirement: Admit only the supported Git locator forms

Daem SHALL validate nonempty UTF-8 locator, path and ref text without surrounding whitespace or Unicode control or format characters, including after decoding a URL path. Locators cannot start with `-` or use `::` helper syntax. URL forms do not admit query or fragment fields. HTTP and `git://` are not admitted supply transports. Git/SSH credentials stay outside the declaration and lock; local `mode` is not a Git field.

| Form | Admission |
| --- | --- |
| `https://host/path` | Host and non-root repository path; no userinfo, including username-only. |
| `ssh://[user@]host[:port]/path` | Host and non-root repository path; an optional nonempty username, no password. |
| `[user@]host:path` | Nonempty host and path; optional nonempty user; no slash before the first colon, whitespace, extra `@`, or option-shaped host. |
| `file:///absolute/path` | No host or userinfo; decoded path must be absolute. |
| Native absolute path | Resolved with the native lexical cleaner; no relative repository locator or `~` expansion. |

#### Scenario: HTTPS includes a username

- **WHEN** a locator resembles `https://user@example.org/repo`
- **THEN** daem rejects it even though it includes no password

### Requirement: Resolve a Git selector to one exact artifact

The artifact `path` SHALL be clean POSIX, slash-separated, relative and non-escaping; `.` selects the root and backslashes are rejected. Daem rejects Git exports containing links or escaping entries. A ref must be an unqualified branch/tag that matches exactly one candidate, a qualified `refs/heads/` or `refs/tags/` name, or a full 40- or 64-hex object ID. Abbreviations, pseudo-refs, revision expressions, refspecs and option-shaped selectors are rejected.

Symbolic names exclude leading or trailing `/`, `//`, `..`, `@{`, whitespace, `~`, `^`, `:`, `?`, `*`, `[`, backslash, trailing `.`, components starting with `.`, and components ending in `.lock`. The lock identifies the declared locator, selected repository path, and requested selector separately from the resolved commit. Branch and tag selectors are distinct from unqualified names; full object IDs are canonicalized to lowercase. The [lockfile codec](../../../internal/realization/lockfile) owns the exact stored spelling. Older delimiter-based Git identities require lock regeneration, not an alias.

#### Scenario: A branch and a tag share a name

- **WHEN** an unqualified Git ref resolves to both a branch and a tag
- **THEN** daem does not choose one; the caller can qualify the branch or tag

#### Scenario: A floating declaration advances

- **WHEN** the same admitted branch selector resolves to a new commit during an explicit update
- **THEN** the source identity stays the same while `resolved_ref` records the new commit

### Requirement: Reuse a qualified cache for a pinned Git commit

For a full remote commit pin, daem SHALL try the qualified cache for the declared locator before contacting the remote. Reuse a verified export or prepare one from a complete cached snapshot. Root listings qualify only their selected tree or file. Try the declared remote when cache data is missing. A proven absent path, authority failure or failed observation is not a cache miss. Resolve symbolic selectors freshly when choosing a version. `lock --dry-run`, `update --dry-run` and `outdated` use temporary caches.

#### Scenario: A cached exact remote pin is available with no network

- **WHEN** the repository cache qualifies the requested full commit and can supply the requested path
- **THEN** daem resolves the request without asking the remote for its format or fetching, and verifies the exact artifact

#### Scenario: A pinned commit lacks an object needed for export

- **WHEN** the qualified cache has the pinned commit but lacks an object needed to prepare its archive
- **THEN** daem asks Git to replenish the objects from the declared remote without selecting a different commit; replenishment requires `git fetch --refetch`

#### Scenario: The selected path is absent from an exact Git commit

- **WHEN** the cached commit's tree proves that the selected path is absent
- **THEN** daem reports a source path error without refreshing the remote

#### Scenario: A moving Git selector still has a compatible lock

- **WHEN** the lock records commit A for the declared repository, path and selector, and the branch or tag has moved to B
- **THEN** when `lock`, `status`, `apply` or their rechecks need that input, they request A and verify the locked input and any derived output against the original declaration
- **AND** if A is unavailable or fails verification, daem reports the failure without substituting B

### Requirement: Observe Git format at the declared source

Daem SHALL contact only the declared locator for network format observation. An enclosing repository's URL rewrite cannot choose another repository for that observation. Source format does not come from `GIT_DEFAULT_HASH`. Daem can still use SHA-1 with Git that lacks explicit format selection; a Git without SHA-256 support cannot resolve a SHA-256 source.

#### Scenario: A surrounding Git repository defines a URL rewrite

- **WHEN** a rewrite would redirect format observation to a different repository
- **THEN** format observation does not contact that substitute

### Requirement: Resolve local and S3 inputs without mixing source kinds

Local sources SHALL resolve by filesystem path. Project-relative paths resolve from the selected manifest's directory; global local sources require absolute paths. The mode describes the source, not permission to install a symlink. [Skills](../skills/spec.md), [instructions](../instructions/spec.md) and [hook assets](../hooks/spec.md) define which source forms they accept.

Current source resolution refuses a symlink as the selected artifact or inside it, including for `mode = "link"`. Ordinary lookup can resolve ancestor symlinks. This limitation is separate from the options for importing an existing host installation.

An S3 URI `s3://bucket/key` selects one object, not a prefix or bucket. Reject query strings, fragments, embedded credentials, empty keys and keys ending in `/`. The source can request `version_id` and override `region`; otherwise region and credentials come from the AWS SDK configuration. Formats are `file` (default), `tar`, and `tar.gz` (`tgz` is an alias). Do not mix values from different source kinds; unused empty fields that the decoder treats as absent do not select another kind.

`resolved_ref` records the returned VersionId, or the requested ID if none is returned. Always record the materialized content hash. When choosing a version without a `version_id`, fetch the current object. When synchronizing or consuming a matching lock, request its recorded immutable version, even if the declaration omitted `version_id`. A verified hit for that exact request permits reuse without AWS configuration, credentials or network access. Without an immutable version, refetch and compare the observed identity. An ETag alone is not a version, and S3 can overwrite the `null` version.

#### Scenario: A versioned object has a verified exact cache hit

- **WHEN** the record matches the requested source/version and the cached artifact bytes verify
- **THEN** daem can resolve that version from the cache without consulting AWS

#### Scenario: A global local skill names a relative source

- **WHEN** a global skill uses a project-relative local source path
- **THEN** daem rejects it instead of resolving it differently according to the caller's directory

#### Scenario: A versionless declaration selected an immutable S3 version

- **WHEN** the lock records version A and the current object is now version B
- **THEN** if `lock`, `status` or `apply` needs the object, daem uses A or reports that A could not be obtained or verified; it never substitutes B

#### Scenario: An S3 null version changes in place

- **WHEN** a selected whole-file input with version ID `null` is overwritten with different content under the same version ID
- **THEN** daem reads the object again and detects that the content no longer matches the lock

### Requirement: Read working inputs only for required checks

`status` and ordinary `apply` SHALL request source contents only for required checks and effects. Read working inputs afresh, including S3 objects without an immutable version. Distinguish changes to [required keys](../native-document-lifecycle/spec.md#requirement-verify-the-keys-needed-by-the-selected-operation) from changes to the whole object. An unavailable or invalid required source cannot establish absence.

#### Scenario: No operation depends on an unversioned object

- **WHEN** a valid lock records zero active keys and no selected effect or check depends on the working object
- **THEN** `status` and `apply` do not fetch it to look for new keys
- **AND** if deletion of a live managed key instead depends on its absence from that object, daem must check the current contents even with zero active keys

### Requirement: Enforce source budgets on data, not just reported sizes

The [direct-file limit](../../../internal/supply/source/directfile/directfile.go) SHALL apply during source resolution, lock, status and apply, including local files, plain S3 objects, instruction files and hook assets. Known sizes provide early rejection evidence, not a substitute for bounded hash, read or download. Archive budgets are separate, not a larger allowance for plain objects. The current published limits are:

| Quantity | Limit |
| --- | ---: |
| Direct file or individual archive file | 128 MiB |
| Raw tar or gzip input, including trailing data | 256 MiB |
| Decompressed tar stream | 768 MiB |
| Total regular-file bytes extracted | 512 MiB |
| Logical entries and extracted files/directories, separately | 100,000 each |
| Canonical archive path | 4,096 bytes and 64 components |

Implicit parents count toward the extracted-entry budget; cache wrapper and completion metadata use separate capacity. Archive safety checks reject symlinks, hard links, special files, traversal, backslashes and parent segments independently of size. A refused artifact is not truncated into a valid one and does not publish cache completion, a new lock result, or host effects.

#### Scenario: A plain object exceeds the direct-file limit

- **WHEN** a streamed plain object exceeds the regular-file limit although its advertised size did not
- **THEN** daem refuses it without using the larger archive allowance or publishing partial completion

#### Scenario: Trailing tar data runs over the input budget

- **WHEN** all tar entries fit but bytes after the end marker exceed the raw input budget
- **THEN** extraction fails instead of accepting the fitting prefix
