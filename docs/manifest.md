# Manifest Schema

`daem.toml` declares the resources daem should manage. This guide shows the
declaration forms and examples. The [manifest spec](../openspec/specs/manifest/spec.md)
defines schema admission and defaults; the [capability index](../openspec/README.md)
links the requirements for each resource.

For setup steps, use [Getting Started](getting-started.md) or
[Use An Existing Environment](migration.md). For complete inputs, see the
[minimal example](../examples/daem.toml) and
[representative local project](../examples/representative-project.toml).

## Contents

- [Top-Level Fields](#top-level-fields)
  - [Codex Home](#codex-home)
- [Defaults](#defaults)
- [Management Exclusions](#management-exclusions)
- [Editor Support](#editor-support)
- [Sources](#sources)
- [Skills](#skills)
- [Skill Groups](#skill-groups)
- [Manifest Authoring Scenarios](#manifest-authoring-scenarios)
- [MCP Servers](#mcp-servers)
- [Hooks](#hooks)
- [Hook Assets](#hook-assets)
- [Instructions](#instructions)
- [Agent Configuration](#agent-configuration)
- [Lock Behavior](#lock-behavior)
- [Complete Example](#complete-example)
- [Extension Carriers](#extension-carriers)
- [Current Non-Goals](#current-non-goals)

Minimal valid manifest:

```toml
version = 1
targets = ["codex"]
```

## Top-Level Fields

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `version` | integer | yes | Must be `1`. |
| `targets` | array of strings | yes | Default target set for resources that omit `targets`. Must contain at least one target. |
| `codex_home` | string | no | Selects the global [Codex home](#codex-home) for this manifest. |
| `defaults` | table | no | Default resource scope and install mode. |
| `instructions` | table of tables | no | Instruction resources keyed by instruction name. |
| `unmanaged` | array of tables | no | [Management exclusions](#management-exclusions) by resource, scope, target and optional key. |
| `skill` | array of tables | no | Skill resources. |
| `skill_group` | array of tables | no | Explicit or selector-backed skill groups under one source root. |
| `hook` | array of tables | no | Hook resources. |
| `hook_asset` | table of tables | no | Source-backed executable file assets referenced explicitly from supported Codex and Claude Code hook commands. |
| `mcp_server` | array of tables | no | Supported MCP exact-projection relations; see [MCP Servers](#mcp-servers). |
| `agent_config` | array of tables | no | Selected settings or dedicated configuration files; see [Agent Configuration](#agent-configuration). |
| `extension` | array of tables | no | Supported host plugin/package carrier declarations; see [Extension Carriers](#extension-carriers). |

For a target's available resources, start with [Feature Support](features.md).
Use [MCP Servers](#mcp-servers) to configure a server that is already available
to the host; a `command` and its `args` do not install the executable.

### Codex Home

```toml
version = 1
targets = ["codex"]
codex_home = "../local-codex"
```

Daem uses `codex_home` when present, then a nonempty `CODEX_HOME`, then
`~/.codex`. In `codex_home`, `~` and `~/` refer to your home directory.
Other relative paths start at the directory containing the manifest, not the
shell's working directory. The value must be nonempty; daem does not expand
variables. A relative `CODEX_HOME` also starts at the manifest directory but
does not expand a literal `~`.

This home supplies global instructions, MCP settings, hooks, `agent_config`
files, and plugin operations, including Codex subprocesses run by daem. Project
paths, skill placement, and other agents' paths stay the same. This setting
does not change the home used when you launch Codex yourself. If you manage
plugins, create a configured home before applying; Codex requires it to exist.

Different spellings of the same directory can continue using existing
management records. Choosing another directory does not move managed files
or plugins.

## Defaults

```toml
[defaults]
scope = "project"
install_mode = "copy"
```

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `scope` | string | `project` | Default scope for skills, hooks, instructions, and host configuration. |
| `install_mode` | string | `copy` | Default placement mode for skill resources. |

Supported `scope` values:

- `project`
- `global`

To declare a global [MCP server](#mcp-servers) or [extension carrier](#extension-carriers),
set `scope = "global"` on the declaration itself. If `defaults.scope = "global"`,
omitting `scope` in either declaration is an error.

Supported `install_mode` values:

- `copy`
- `symlink`
- `hardlink`

## Management Exclusions

To leave something installed but stop managing it, keep the recipe and
add an exclusion. For example, these rows exclude two project skills on
Codex and one setting of the `codex-preferences` configuration:

```toml
[[unmanaged]]
resources = ["skill/debug", "skill/lint"]
scope = "project"
targets = ["codex"]

[[unmanaged]]
resources = ["agent-config/codex-preferences"]
scope = "project"
targets = ["codex"]
keys = ["/tui/notifications"]
```

- List at least one [resource reference](cli.md#resource-names-and-identifiers).
  Only the first slash separates kind from name. Select skill group members
  by skill name, not by group. Use `hook_asset/name` for a script.
- Write the scope explicitly. List targets explicitly too, except for
  targetless hook assets, which go in a separate row without `targets`.
  Changes to defaults never expand an exclusion.
- Omit `keys` to cover the entire resource, including future keys. Otherwise
  list one or more exact, non-root JSON Pointers for **one** key-owned
  configuration and **one** target. Use `/a~1b` for the literal key `a/b`,
  `/a/b` for a nested key, and `~0` for a literal tilde.

A grouped row has the same effect as separate rows. Duplicates count once.
A whole-resource exclusion can overlap a key exclusion. Clearing the whole
exclusion leaves the individual one in force. Exclusions survive removing
and re-adding the recipe. If the recipe is missing, deleting the exclusion
can request removal of the installed copy.

After editing by hand, run `daem lock` and review `daem apply --dry-run`.
An exclusion keeps the installed content when daem releases management.
A file shared with a still-managed target can still change for that target.
To change just the policy or just this workspace's management records, see
[`unmanage` and `manage`](cli.md#unmanage) and [`adopt` and `release`](cli.md#adopt).

## Editor Support

The optional [JSON Schema](../schemas/daem.schema.json) provides canonical field
names, target/scope choices and structural validation for schema-aware TOML
editors. It uses a restricted JSON Schema Draft 4 vocabulary. Completion and
diagnostic presentation depend on the editor; daem does not require or configure
an editor or language server.

Use the schema from the same release tag or source commit as your daem binary.
Manifest `version = 1` does not identify a daem release. Releases without the
schema file do not gain it retroactively. You can copy the matching file into
your project as `daem.schema.json`, then add this ordinary TOML comment at the top
of `daem.toml`:

```toml
#:schema ./daem.schema.json
```

For a remote copy, the URL template is
`https://raw.githubusercontent.com/isty2e/daem/<tag-or-commit>/schemas/daem.schema.json`.
Replace `<tag-or-commit>` with a release or exact commit containing the file;
do not use a moving branch when you need version matching. If your editor uses
Taplo configuration, this project-root `.taplo.toml` rule is an alternative to
changing the manifest:

```toml
[[rule]]
include = ["daem.toml"]

[rule.schema]
path = "./daem.schema.json"
```

Refresh the copied file or pinned URL when upgrading daem. A local self-contained
copy avoids fetching the schema itself; editor networking and association
precedence remain editor behavior. Daem does not verify that your editor's
association matches the installed binary.

The schema is a conservative approximation, not the final admission check.
It can miss errors involving declaration references, source combinations,
target-specific placement and explicit mutation authority. JSON numeric and
TOML temporal representations can also differ: for example, a schema validator
may accept `version = 1.0`, while daem requires an integer. An empty root target
list is another omitted check. A schema pass does not establish source
availability, lock freshness or runtime readiness. Continue to use the normal
`lock`, `apply --dry-run` and `status` workflow.

## Sources

Skills and skill groups use a structured `source` object. Instruction
resources may use either a local file path string or a structured source object.
A source is Git-backed, local filesystem-backed, or S3 object-backed. Hook
declarations do not have a supported `source` object in the current product
contract; hook `command` values are opaque host commands, not managed executable
payloads.

Git source:

```toml
source = { git = "https://github.com/owner/repo.git", path = "skills/oracle", ref = "main" }
```

Use `refs/heads/main` when the name `main` identifies both a branch and a tag.
The first `daem lock` resolves a branch or tag to a commit. Later `lock`,
`status` and `apply` runs use that commit for the same resource, repository,
path and selector. Check for changes with `daem outdated` and move to the
current commit with [`daem update`](cli.md#update). Use a full commit ID
to fix the version in the manifest itself.

When daem already knows the commit ID, it can skip remote access if it can
verify the requested content in the repository's persistent cache.
`daem lock --dry-run`, `daem update --dry-run` and `daem outdated` use temporary caches instead.

A cache miss still requires access to the remote. If daem already has the
commit but needs to retrieve missing objects, that fetch requires Git with
`fetch --refetch`.

Prefer a subdirectory when only part of a Git repository should be installed.
On a single skill, `path = "."` makes the whole repository root the artifact,
including files outside `SKILL.md`. Keep Git credentials in the Git/SSH
environment. See
[Git source acquisition](../openspec/specs/source-acquisition/spec.md#requirement-admit-only-the-supported-git-locator-forms)
for exact locator, path, ref and locked identity rules.

Local source:

```toml
source = { path = "/Users/me/.config/daem/daem.d/skills/local-review", mode = "vendor" }
```

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `path` | string | yes | Local filesystem path. Global local sources must be absolute. Project-scoped local sources may be relative to the manifest directory for portable project-vendored resources. |
| `mode` | string | yes | Local reproducibility mode. |

Supported local source modes:

- `vendor`: copy-like source identity for reproducible content hashing.
- `link`: local link source. Project-scoped local link skills must set `portable = false`.

Local sources cannot set `git`, `s3`, `ref`, `version_id`, `region`, or
`format`.
Global local sources represent host filesystem identity, so relative paths are
rejected for global instruction, skill, and skill group resources. Use Git or S3
for portable remote sources, or project-scoped local sources for repo-vendored
project artifacts.

S3 source:

```toml
source = { s3 = "s3://daem/skills/oracle.tar.gz", format = "tar.gz", version_id = "3Lg...", region = "us-east-1" }
```

Use a single object, not a directory prefix. Configure credentials outside the
manifest. A declared immutable `version_id` fixes the object version. If you
omit it and S3 returns an immutable version ID, `lock`, `status` and `apply`
reuse the recorded version. `update` can advance it. If there is no immutable
ID, use `lock` to refresh the object. Downloading a recorded version requires
`s3:GetObjectVersion`. See
[S3 source acquisition](../openspec/specs/source-acquisition/spec.md#requirement-resolve-local-and-s3-inputs-without-mixing-source-kinds)
for accepted options, version identity, and cache behavior.

### Source Resource Limits

Check the [source budget table](../openspec/specs/source-acquisition/spec.md#requirement-enforce-source-budgets-on-data-not-just-reported-sizes)
before increasing an artifact's size. Direct files and archive extraction have
different limits. If a check fails, select a narrower artifact rather than
assuming that switching archive formats removes the expanded-content bound.

## Skills

Skills are declared with `[[skill]]`. When copying a skill, daem creates new
regular files with mode `0600`, or `0700` if the locked source file is
executable. New directories use the source directory's permissions. Updates
preserve permissions for entries shipped at the same relative path and with
the same kind in both releases. A newly shipped file gets its installation
mode even if a local file already used that name. Changing only a source
file's executable bit changes its lock hash but does not chmod the installed file.

```toml
[[skill]]
name = "oracle"
source = { git = "https://github.com/steipete/oracle.git", path = "skills/oracle", ref = "main" }
scope = "global"
compat_repair = true

[[skill]]
id = "codex_global_review"
name = "review"
source = { path = "/Users/me/.config/daem/daem.d/skills/local-review", mode = "vendor" }
targets = ["codex"]
scope = "global"
install_mode = "copy"
portable = false
```

| Field | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | none | Agent-visible skill directory and frontmatter name. |
| `id` | string | no | `name` | Stable daem resource id used by lockfile, status, state, and manifest editing commands. Use this only when multiple resources install under the same skill name. |
| `source` | source object | yes | none | Git source, local source, or S3 archive source. |
| `targets` | array of strings | no | top-level `targets` | Target hosts for this skill. |
| `scope` | string | no | `defaults.scope` | Install scope. |
| `install_mode` | string | no | `defaults.install_mode` | Placement mode. |
| `portable` | boolean | no | `true` | Whether the declaration is expected to be portable across machines. |
| `compat_repair` | boolean | no | `false` | Opt in to daem-defined mechanical skill compatibility repair during lock. |
| `target` | table of tables | no | target defaults | Target-specific skill-root selection. Each selected target may set `install_to`. |

Target-specific skill placement uses a nested table:

```toml
[[skill]]
name = "review"
source = { path = "skills/review", mode = "vendor" }
targets = ["codex", "opencode", "pi"]

[skill.target.opencode]
install_to = ".agents/skills"

[skill.target.pi]
install_to = ".agents/skills"
```

`install_to` selects the skill root; daem appends the skill `name` as one
direct child. In this example Codex uses its default `.agents/skills/review`,
while OpenCode and Pi explicitly select the same supported compatible root.
The table key must name a target declared by that skill.

Codex also supports its modeled global compatible root:

```toml
[[skill]]
name = "humanizer"
source = { git = "https://github.com/blader/humanizer.git", path = ".", ref = "main" }
targets = ["codex"]
scope = "global"

[skill.target.codex]
install_to = "~/.codex/skills"
```

Validation rules:

- `name` is required and must be usable as one safe directory component. Empty names, `.`, `..`, names starting with `~`, and names containing `/` or `\` are rejected.
- `id`, when present, must be usable as one safe resource id component and must be unique across normalized skill resources. When omitted, `name` is used as the resource id.
- Two skills can both install as `review` if their IDs differ and they share
  no target/scope pair. For example, one can target Codex and the other
  Claude Code at separate paths. Choosing different `install_to` roots does
  not allow two global Codex skills named `review`.
- `source` is required.
- S3 skill sources must use `format = "tar"` or `format = "tar.gz"`. S3 file
  objects are for instructions, not skill directories.
- `targets`, if present, must contain supported target values and no duplicates.
- Project-scoped local link skills must set `portable = false`.
- `compat_repair = true` permits only the replayable mechanical repairs
  admitted by the [skill repair spec](../openspec/specs/skill-compatibility/spec.md#requirement-generate-repair-only-for-an-opted-in-lock).
  See the [repair guide](compatibility.md#repair-scope) for opt-in steps.
- `target.<target>.install_to`, when present, must exactly match a supported
  skill root for that target and scope. Project values are canonical
  project-relative slash paths. Global values begin with `~/` and remain
  inside the home directory. Absolute paths, parent traversal, backslashes,
  unrecognized roots, and overrides for undeclared targets are rejected.
- During lock generation, resolved skill sources must be directories containing
  a regular `SKILL.md`.
- During lock generation, target-specific skill metadata policy is enforced
  before any manifest-lock authoring transaction or host mutation completes.
  Codex, OpenCode, and Pi require `SKILL.md` frontmatter with `name` and
  `description`. OpenCode also requires `name` to match the installed directory
  name and to use its strict lowercase hyphenated naming form. Claude Code
  requires YAML frontmatter; `description` is treated as a `doctor` warning
  rather than a lock-blocking error because Claude Code documents the field as
  optional but important for automatic selection.

`daem add skill` appends or merges a `[[skill]]`, updating manifest and selected
lockfile without installing payloads or applying host changes. `add skill-group`
creates a compact group for shared source/targets/scope. `remove skill` removes
a declaration, group member, or selected targets and refreshes the prospective
lockfile; host deletion requires explicit `apply`. See [CLI
Reference](cli.md#add) and [Manifest Authoring
Scenarios](#manifest-authoring-scenarios).

Current skill-root catalog:

| Target | Project default | Project alternatives | Global default | Global alternatives |
| --- | --- | --- | --- | --- |
| `codex` | `.agents/skills` | none | `~/.agents/skills` | `~/.codex/skills` |
| `claude-code` | `.claude/skills` | none | `~/.claude/skills` | none |
| `opencode` | `.opencode/skills` | `.agents/skills`, `.claude/skills` | `~/.config/opencode/skills` | `~/.agents/skills`, `~/.claude/skills` |
| `pi` | `.pi/skills` | `.agents/skills` | `~/.pi/agent/skills` | `~/.agents/skills` |
| `antigravity-cli` | `.agents/skills` | none | `~/.gemini/config/skills` | none |

The catalog contains write roots, not every location a target may discover or
use at runtime. Omission selects the target default. An explicit `install_to`
may select only an alternative in the same row and scope; it cannot register
an arbitrary directory. Use `daem list paths` to inspect write, discovery, and
runtime locations separately.

Codex's documented Agent Skills authoring roots are `.agents/skills` and
`~/.agents/skills`; `~/.codex/skills` is a modeled compatible global
alternative, not the default. OpenCode and Pi also load the compatible roots
listed above while retaining their native defaults.

Import scans modeled placement/discovery roots, not direct `.agent/skills`
source pools; supplied/system/plugin/admin/runtime roots are skipped. Modeled
symlinked skills become vendored local sources, not managed live outputs.
Distinct names with no explicit `id`, the same normalized targets and the same
scope may form one `[[skill_group]]` under `daem.d/skill-groups/<hash>`, one
direct child per name, each locked separately. Divergent same-name imports
remain individual `[[skill]]` entries with explicit ids.

`daem` copies the full skill directory to the direct child named by manifest
`skill.name`. Once installed, a skill is up to date if the files and directories
it shipped are still present and their contents match. A cache or other extra
file does not trigger an update. When daem replaces, moves, or removes the
installation, it removes the old directory **including those extra files**.
Keep anything you need across updates outside the installed skill directory.
The same rules apply to each child of a skill group.

If daem has no management record for the directory, `daem apply --manage-existing`
checks the **whole directory** before registering it. For example, a local
`notes.txt` beside an unchanged `SKILL.md` blocks registration if the skill
doesn't ship `notes.txt`. Preview with `daem apply --dry-run --manage-existing`
before deciding whether to move the extra file elsewhere.

The lockfile uses `skill.id` when present and otherwise
`skill.name` as the resource id. Frontmatter keys that are specific to one
target, such as Claude Code tool-permission fields, are not lock-blocking for
other targets, but `doctor` reports that they may be ignored by targets whose
skill metadata model does not recognize them.

Import merges same-name Codex/Claude Code skills only for identical content,
into one multi-target `[[skill]]` without `id`. Every contributing route remains
freshness evidence through publication. Different content stays separate, for
example `id = "codex_global_review", name = "review"` and `id =
"claude_code_global_review", name = "review"`.

## Skill Groups

Use `[[skill_group]]` when several skills share a source root and installation
settings. Choose how daem finds the children:

- `names` lists them explicitly. Daem reads each name as a separate skill
  when it loads the manifest.
- `include` selects direct child directories by pattern. `daem lock` lists
  the root, removes any `exclude` matches and records the selected children.

Suppose `skills/` contains only `alpha` and `beta`. Two `[[skill]]` entries,
`names = ["alpha", "beta"]` and `include = ["glob:*"]` give the same
installation plan and ownership if the IDs, locked content, targets, scope,
paths and policies are the same. Grouping uses each child's name as its ID,
so converting a skill with a different `id` changes which skill daem manages.

Run `daem lock` after regrouping. An `include` group records one commit for
the directory listing and all of its members. Explicit `names` are independent
skills. Converting them to a new `include` group can therefore select a new
commit. Set `ref` to a full commit ID if the conversion must use that version.

```toml
[[skill_group]]
names = ["foo", "bar", "lorem", "ipsum"]
source = { git = "https://github.com/owner/skills.git", path = "skills", ref = "main" }
targets = ["codex", "claude-code"]
scope = "project"
install_mode = "copy"
portable = true
compat_repair = true
```

The shared `source.path` is a root directory. Each `names` entry is appended as
a direct child path:

| Group name | Expanded source path |
| --- | --- |
| `foo` | `skills/foo` |
| `bar` | `skills/bar` |

Local source groups expand the same way:

```toml
[[skill_group]]
names = ["local-review", "local-debug"]
source = { path = "skills", mode = "vendor" }
targets = ["codex"]
```

| Field | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `names` | array of strings | for explicit groups | none | Names of direct children. |
| `include` | array of strings | for selector-backed groups | none | Patterns to match at lock time. |
| `exclude` | array of strings | no | none | Patterns to subtract from the `include` matches. |
| `source` | source object | yes | none | Git or local source root. |
| `targets` | array of strings | no | top-level `targets` | Target hosts for each expanded skill. |
| `scope` | string | no | `defaults.scope` | Install scope for each expanded skill. |
| `install_mode` | string | no | `defaults.install_mode` | Placement mode for each expanded skill. |
| `portable` | boolean | no | `true` | Whether each expanded declaration is expected to be portable across machines. |
| `compat_repair` | boolean | no | `false` | Opt each expanded child skill into daem-defined mechanical compatibility repair during lock. |
| `target` | table of tables | no | target defaults | Target-specific `install_to` inherited by every expanded child. |

Validation rules:

- Supply exactly one nonempty list: `names` or `include`. Use `exclude` only
  with `include`. Daem treats empty lists as omitted. The editor schema
  checks that at least one of `names` or `include` is present, but daem
  checks which lists have entries.
- Every group name must be a safe single path segment. Empty names, `.`, `..`,
  names starting with `~`, and names containing `/` or `\` are rejected.
- Each expanded group member uses its name as its resource id. These ids must
  be unique across groups and regular `[[skill]]` entries. Installed names may
  repeat only with distinct resource ids and non-overlapping target/scope
  destinations, as for [ordinary skills](#skills).
- Project-scoped local link groups must set `portable = false`.
- `compat_repair = true` is inherited by every expanded skill. Selector-backed
  groups record repair data on the expanded child lock entries, not on the
  selector itself.
- `target.<target>.install_to` follows the same target, scope, and catalog
  validation as an ordinary skill. Every expanded child inherits the selected
  root, and its own skill name is appended as the direct child.
- Daem identifies a selector group by its declaration, not its position in
  the manifest. See [Lock Behavior](#lock-behavior) for how the lock records
  active and inactive members.
- S3 skill groups are unsupported. S3 remains a single object source, not a
  prefix-directory filesystem; list S3-backed skills individually as archive
  objects.
- Duplicate resource ids or duplicate target/scope/install-name destinations
  fail during lock validation before a lockfile is written.

Selector-backed groups use explicit selector expressions:

```toml
[[skill_group]]
include = ["glob:review-*", "regex:^lint-[a-z0-9_-]+$"]
exclude = ["glob:review-experimental-*"]
source = { git = "https://github.com/owner/skills.git", path = "skills", ref = "main" }
targets = ["codex"]
```

Use `[[skill_group]]` for both forms. Daem rejects `[[skill_set]]` and
`name:` selectors. Use `names` for a fixed list of children.

`doctor` lists each local group root once per run for its compatibility and
discovery checks. It does not fetch remote groups for those checks.

Selector syntax:

- `glob:<pattern>` uses Go `path.Match` against direct child names. It supports
  `*`, `?`, and character classes such as `[abc]`. Escape literal glob
  metacharacters with bracket forms such as `[[]` for `[` and `[*]` for `*`.
- `regex:<pattern>` uses Go regular expressions against direct child names.
  Use `^` and `$` when exact-name matching is required.
- Selector patterns must match child names, not paths. `/` and `\` are
  rejected in glob patterns, and source roots are not recursively walked.
- Each `include` selector must match at least one direct child during `lock`.
  After `exclude` is applied, the final selected set must be non-empty.
- `exclude` selectors may match zero names.

If expansion exceeds a [group budget](../openspec/specs/skills/spec.md#requirement-bound-group-expansion-without-accepting-a-partial-selection),
choose a narrower source directory or explicit names. An `exclude` rule does
not refund the work already spent finding a match. See
[skill-group troubleshooting](troubleshooting.md#lock-or-doctor-exceeded-the-skill-group-expansion-limit).

`daem status` and `daem apply` use the locked membership. Suppose a new
directory `gamma` matches `glob:*`. For a local directory, preview the new
member with `daem lock --dry-run`, then run `daem lock`. For a Git branch,
use `daem outdated`, then `daem update` to take the new revision. If you
edit the selectors, run `daem lock` to apply them to the recorded revision.

If you drop a skill from `names` or filter it out with `include` or `exclude`,
the group stops supplying it. After you relock, `daem apply` may **delete
the previously managed directory**, including any extra files. Review
`daem apply --dry-run` first.

Suppose you remove `beta` from a local source directory and run `daem lock`.
If `beta` returns before `daem apply`, even under another local `include`
group that would supply it, daem keeps the installation and asks you to
run `daem lock` again. If daem cannot read a group it needs to check,
restore access before retrying. `daem status` reports both cases.

`daem add skill-group` writes only explicit `names` groups from repeated
command-line `--member` values. Selector-backed groups are hand-authored TOML.

## Manifest Authoring Scenarios

Use `daem list resources` as the inventory step before editing an existing manifest:

```bash
daem list resources --manifest daem.toml
```

The output shows each resource key, installed skill name, targets, scope, and
whether a skill came from a `skill_group`. Use the resource key for `remove`.
For skills, the key is `id` when present and otherwise `name`.

For a same-name skill that has different content per target, keep the
agent-visible install name stable and give each declaration a distinct `id` in
TOML. Set explicit resource ids in the manifest; the authoring CLI has no id flag:

```toml
[[skill]]
id = "codex_global_review"
name = "review"
source = { git = "https://github.com/acme/codex-review.git", path = "skills/review", ref = "main" }
targets = ["codex"]
scope = "global"

[[skill]]
id = "claude_code_global_review"
name = "review"
source = { git = "https://github.com/acme/claude-review.git", path = "skills/review", ref = "main" }
targets = ["claude-code"]
scope = "global"
```

Remove one of these by `id`, not by the shared install name:

```bash
daem remove skill codex_global_review --manifest daem.toml --dry-run --diff
```

When several skill directories share one source root, author a group instead
of repeating nearly identical `[[skill]]` entries:

```bash
daem add skill-group acme/agent-skills \
  --path skills \
  --ref main \
  --member review \
  --member debug \
  --member oracle \
  --target codex \
  --target claude-code \
  --scope project \
  --dry-run --diff
```

The preview proposes one group; omit `--dry-run --diff` to write it:

```toml
[[skill_group]]
names = ["review", "debug", "oracle"]
source = { git = "https://github.com/acme/agent-skills.git", path = "skills", ref = "main" }
targets = ["codex", "claude-code"]
scope = "project"
```

Each group member still locks and applies as its own skill. Remove a whole
member through the same `remove skill` surface:

```bash
daem remove skill debug --manifest daem.toml --dry-run --diff
```

Removing only one target from one member of a multi-member `skill_group` is
intentionally rejected because the group has one shared target set. Split that
member into a standalone `[[skill]]` first, then remove the selected target.

Target selection uses one token per repeated flag. Comma-separated values are
rejected:

```bash
daem add skill acme/agent-skills/review --ref main --target codex --target claude-code --dry-run
```

For `add` and `remove`, `--scope` is a single resource scope or filter. Use two
declarations with distinct `id` values, or edit TOML directly, when the same
installed skill name must exist in both `project` and `global` scopes. `import`
is different: it may inspect multiple scopes in one command because it is
scanning live roots rather than declaring one resource.

A typical authoring loop is:

```bash
daem add skill-group acme/agent-skills --path skills --ref main --member review --member debug --target codex --dry-run --diff
daem add skill-group acme/agent-skills --path skills --ref main --member review --member debug --target codex
daem list resources --manifest daem.toml
daem apply --manifest daem.toml --dry-run
daem apply --manifest daem.toml --yes
```

Edit TOML directly when the desired declaration is outside the authoring
commands: S3 sources, broad comment-preserving edits, splitting a
group for per-member target changes, setting less common fields such as
`portable`, or changing resource identity deliberately. Direct edits are still
validated by `daem lock --dry-run`; they do not bypass the manifest, lockfile,
or apply contracts.

## MCP Servers

MCP servers are declared with `[[mcp_server]]`.

```toml
[[mcp_server]]
name = "context7"
targets = ["claude-code"]
scope = "project"
transport = "stdio"
command = "npx"
args = ["-y", "@upstash/context7-mcp@1.2.3"]
env = { API_TOKEN = { from_env = "CONTEXT7_API_TOKEN" } }
```

| Field | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | none | Stable server name; target-specific naming limits apply. |
| `targets` | array of strings | no | top-level `targets` | Exactly one effective target per row; an inherited target array must also select one supported host. |
| `scope` | string | no | `defaults.scope` | Project or global placement. Shared user-level config requires explicit `scope = "global"` on the row. |
| `transport` | string | yes | none | Only `stdio` is supported. |
| `command` | string or path object | yes | none | Portable executable token or explicit absolute `path`, described below; neither provisions the executable. |
| `args` | array of strings | no | empty | Ordered argv entries; duplicates are preserved. |
| `env` | table | no | empty | Child-to-source references using `{ from_env = "SOURCE" }`; target/scope restrictions apply. Values remain runtime-only. |
| `backend` | string | no; Pi only | `adapter` when omitted | Recorded Pi contract: `native` or `adapter`. Rejected on other targets; managed backend changes are not in-place migration. |

The placement, environment and backend rules below constrain this field list.
Pi Adapter providers are separate extension declarations, not an MCP field.

The string form is a portable executable token resolved through the agent
process environment:

```toml
command = "npx"
```

Use the explicit object form when host configuration must preserve one exact,
machine-local executable path:

```toml
command = { path = "/opt/example/bin/codegraph" }
args = ["serve", "--mcp"]
```

The `path` value must be an absolute, lexically canonical path under the
current host's path rules. Relative paths, traversal, surrounding whitespace,
control or bidirectional formatting characters, unknown command-object keys,
and redundant flags such as `portable = false` are rejected. The path is the
literal `argv[0]`; daem does not parse it as a shell command or resolve
symlinks while locking. Lock and host projection preserve the exact path, and
import emits this object form when a supported host entry already contains an
absolute command. The executable remains a non-owned prerequisite: declaring
the path does not make daem install, update, remove, or claim runtime readiness
for it.

`daem add mcp-server` intentionally accepts only the common portable string
form. Author an exact absolute path directly in the manifest, or obtain it
through `daem import`.

Each supported `[[mcp_server]]` stdio placement selects one configuration file:

- Codex project scope, rendered into project `.codex/config.toml` under
  `/mcp_servers/<name>` with `command` and `args` only.
- Codex explicit global scope, rendered into `config.toml` in the
  [Codex home](#codex-home) under `/mcp_servers/<name>` with `command`, `args`,
  and same-name `env_vars`.
- Claude Code project scope, rendered into project `.mcp.json` with `command`,
  `args`, and optional `env` aliases.
- Claude Code explicit global scope, rendered into top-level `~/.claude.json`
  under `/mcpServers/<name>` with the same stdio fields and `env` aliases.
- OpenCode project scope, rendered into strict project `opencode.json` as
  `type = "local"` with `command` and `args` only.
- OpenCode explicit global scope, rendered into strict default user
  `~/.config/opencode/opencode.json` as `type = "local"` with `command` and
  `args`, plus optional exact child-to-source environment references lowered to
  `{env:SOURCE}` strings.
- Pi project scope, using the recorded shared, legacy Native, or legacy Adapter contract and
  rendered into project `.pi/mcp.json` under `/mcpServers/<name>`.
- Pi explicit global scope, using the same recorded contract and rendered
  into `mcp.json` under the current Pi agent root, `~/.pi/agent` by default or
  `PI_CODING_AGENT_DIR` when set.
- Antigravity CLI explicit global scope, rendered into
  `~/.gemini/config/mcp_config.json` with `command` and `args` only; optional
  same-name ambient source names remain lock-only prerequisites.

Any core-native MCP row that writes shared user-level global host config must
put `scope = "global"` directly on that `[[mcp_server]]` block. A top-level
`[defaults].scope = "global"` value may default other resource families, but it
does not authorize global MCP config mutation.

For all supported rows, `command` and `args` are launch-vector data. They may be
rendered into host config and modeled as a non-owned executable requirement, but
they are not package installation, provisioning, runtime readiness, or cleanup
syntax.

For a new Pi server, set `backend = "shared"`. This writes the declared stdio
values without choosing the reader or requiring an Adapter extension. Daem
omits reader defaults on new entries and preserves supported explicit options
already in the file. See [Pi MCP](host-integrations.md#pi-mcp) for defaults,
runtime diagnostics and the transition from an existing setup.

The two legacy forms are `backend = "native"` and `backend = "adapter"`.
Omission continues to mean legacy Adapter; upgrading Pi never changes an
existing declaration. The field is Pi-only, and a declared Pi context uses one
form at a time.

Native qualification requires an observable stable Pi version `>=1.0.2,<2.0.0`
for status and before apply publication. Failures are per-binding
`host_prerequisite = unqualified` evidence, not a loss of all-target status;
`status --check` and apply dry-run report the blocker with a nonzero exit.
Its managed entry uses command, ordered args, exact `${SOURCE}` environment
references, `enabled = true` and `exposure = "codemode"`; enabled/exposure may
be omitted when observing their defaults. It accepts `type = "stdio"` and the
`codemode-deferred` exposure alias, but not JSONC, Adapter fields, HTTP/OAuth,
`cwd`, timeouts, per-tool exposure or command interpolation. Server names may
contain only letters, digits, underscores and hyphens; colliding hyphen and
underscore namespaces are refused without renaming.

Native has no provider extension prerequisite. Daem refuses known builtin
disablement or a configured `pi-mcp-adapter` replacement before publication.
Any configured Adapter package intent in user or project settings refuses Native,
regardless of package filters, `autoload` or installation presence. Daem does not
run package-location queries to certify disabled-Adapter coexistence. Known npm
aliases, official Git and locally labelled Adapter sources also refuse Native;
this does not admit them as managed providers.
It neither edits those settings nor falls back to Adapter. Pi owns project
trust and startup connections; codemode controls tool exposure, not lazy
server startup. See the [Native project](../examples/pi-native-project-mcp-stdio.toml)
and [global](../examples/pi-native-global-mcp-stdio.toml) examples.
To keep the current entry while moving to shared settings, follow
[Switching Existing Pi Entries To The Shared Form](host-integrations.md#switching-existing-pi-entries-to-the-shared-form).

Each Adapter binding must correlate with one explicit `[[extension]]` using `carrier = "pi-package"`,
target `pi`, the same scope or a reusable explicit-global scope, and an exact
or caret-bounded `npm:pi-mcp-adapter@<version>` source. The current profile
accepts canonical stable versions `>=2.13.0` and `<3.0.0`; `2.13.0` is the
verified contract floor, while `2.15.0` is the deeply inspected artifact and
not an exact-version ceiling. Unbounded selectors, tags, prereleases,
below-floor versions, and the next major are rejected before mutation.

For Adapter Pi MCP, the provider relation and MCP projection remain separate. Apply
establishes and observes the selected `pi-mcp-adapter` package/version, then
writes only the selected `mcpServers/<name>` contribution to `.pi/mcp.json`
(project) or `<Pi agent root>/mcp.json` (global). Other Pi-owned/imported layers
may be observed for collision/fallback diagnostics but are not written. See
[Host Integration Contract](host-integrations.md#mcp-server-config).

Adapter Pi entries accept canonical `command`, ordered `args`, exact child-to-source
`${SOURCE}` aliases, `lifecycle = "lazy"`, and `disabled = false`; the two
semantic defaults may be omitted. The unambiguous `mcp-servers` alias and JSONC
are accepted. Malformed, duplicate, conflicting-alias, credential-bearing, or
unsupported managed fields are rejected, and environment values remain
runtime-local. Convergence does not prove Pi trust, provider activation,
connectivity, authentication, runtime health, or discovered tools. See [Host
Integration Contract](host-integrations.md#mcp-server-config).

Pi project-scoped provider packages are ignored when the project is untrusted,
but an installed global provider may still read project `.mcp.json` and
`.pi/mcp.json`; eager entries can execute before trust, including under `pi
--no-approve`. Daem authors only lazy entries and warns about the sharing
consequence; it does not own or sanitize unowned project MCP files. See [Host
Integration Contract](host-integrations.md#mcp-server-config).

Provider admission does not flatten package-bundled MCP, skills, hooks,
instructions, apps, commands, or rules into standalone declarations; those
contributions remain provider-scoped unless an exact profile admits ownership.

`daem import` may create `[[mcp_server]]` only for its supported non-Pi
core-native rows. Pi Native and Adapter import are unsupported.
It preserves accepted child-to-host environment references, skips unsupported or
credential-bearing shapes, creates no source files, and never edits host MCP
config, starts servers, probes readiness, installs packages, or flattens
plugin-bundled MCP. Provider-mediated Pi MCP requires its explicit package
relation and is not inferred. See [Host Integration
Contract](host-integrations.md#mcp-server-config).

OpenCode MCP requires effective `targets = ["opencode"]` with project or
explicit global scope. The add helper writes an explicit project row unless
`--scope global` is supplied. Strict `opencode.json` `/mcp/<name>` entries use
`type = "local"`, command and ordered args. Project rows reject `env`; global
aliases such as `env = { CHILD_TOKEN = { from_env = "SOURCE_TOKEN" } }` render
as `"environment": {"CHILD_TOKEN": "{env:SOURCE_TOKEN}"}`. Import accepts only
that exact whole-value form. Literals, `$NAME`, `${NAME}`, file interpolation,
compound/malformed forms, custom/JSONC/remote authority, `cwd`, `enabled`,
`timeout`, auth/session/tool-policy and unknown fields are rejected.

An existing cataloged `opencode.jsonc` alternate skips the strict MCP document
without declarations. If absent, its appearance invalidates import without
reading its contents. Primary file content/object identity also remains
authoritative through publication, including merge no-ops. See [Host
Integrations](host-integrations.md#mcp-server-config).

Codex MCP requires effective `targets = ["codex"]` and project or explicit
row-local `scope = "global"`. Add writes a project row unless `--scope global`
is supplied. Project `.codex/config.toml` uses command/args only. Global
same-name references such as `env = { CODEX_TOKEN = { from_env = "CODEX_TOKEN" }
}` become sorted, deduplicated `env_vars`. Native string names, `{ name =
"CODEX_TOKEN" }` and `{ name = "CODEX_TOKEN", source = "local" }` import
equivalently. Project env, aliases, literal env, remote sources, unknown
env-object keys, custom roots, `cwd`, HTTP/auth/session/tool-policy and plugin
MCP are unsupported.

Claude Code MCP requires effective `targets = ["claude-code"]` and project or
explicit global scope. Daem supports only exact `${SOURCE}` values in `env` in
both scopes. For example, `CHILD = { from_env = "SOURCE" }` in the manifest's
`env` table renders as `"CHILD": "${SOURCE}"`. The global add helper needs
`--scope global`. See [`add`](cli.md#add) for the `--env-from CHILD=SOURCE` option.

Literal env values, `${NAME:-default}`, compound values, `user_config`
interpolation and malformed names are rejected in both scopes. Daem also
rejects unsupported managed settings such as remote transports, headers, `cwd`,
timeouts, and authentication, session, trust or tool-policy fields. Daem limits
its edits to the selected entries, preserving unrelated top-level data such as
`projects` in `~/.claude.json`.

Antigravity MCP requires `targets = ["antigravity-cli"]` and explicit `scope =
"global"`. Only same-name references such as `env = { TOKEN = { from_env =
"TOKEN" } }` are accepted. The lock records names, and the server inherits the
environment of the Antigravity CLI that starts it. Aliases and every
native `env` form are rejected, including literals, `${TOKEN}`, `$TOKEN` and
`{env:TOKEN}`. Import infers no ambient references. Rejected managed fields
include `serverUrl`, `url`, `headers`, `oauth`, `authProviderType`, `disabled`,
`disabledTools`, `enabledTools`, `tools`, `cwd` and unknown fields.

Add/remove MCP helpers author the nine supported rows. Omitted target/scope
works only when inheritance and supported-row compatibility select one row.
Claude global needs `--target claude-code --scope global`; Codex needs `--target
codex` and explicit global scope; OpenCode/Pi need their target and project or
explicit global scope; Antigravity needs `--target antigravity-cli --scope
global`. Defaults do not authorize global MCP. Helpers author command/args and
supported env references with `--env-from`; see the [add contract](cli.md#add)
for source-name and complete-repeat rules. Manifest editing and accepted import
remain alternatives; Antigravity import does not infer ambient references,
and project Codex/OpenCode reject env references.

Pi add uses shared settings in a new context and retains the form of existing
Pi bindings. See [MCP add](cli.md#other-add-resources) for legacy provider
authoring. MCP removal retains any provider declaration. Helpers
update manifest/adjacent lock together, never host config, server execution,
package installation, credentials or trust/approval. Remove deletes the whole
declaration; later apply removes only its managed projection, retaining
executables, caches/stores, credentials, trust, sessions, logs and runtime
state.

Doctor passively checks ambient commands through `PATH`, absolute commands at
their exact path and modeled env names, without executing or proving
convergence. Claude project locks delegated executable identity with
child/source pairs; Claude global locks `${SOURCE}` mapping; Codex global locks
canonical `env_vars` names. Values remain runtime-only, never locked.

Lock and apply validate names and supported mappings. They do not need the
values to write or remove a binding. A host launching from its config resolves
the references in its own environment. A `daem` probe or an admitted Claude Code
project delegate resolves them just before launch. Values are never added to the
lockfile, statefile, recovery data, plan fingerprint, rendered config, or CLI
output. See [Missing MCP Environment Sources](troubleshooting.md#missing-mcp-environment-sources)
for how to check and supply the variables.

Codex, OpenCode, and Antigravity CLI direct config projections have no
delegated executable claim in this slice. Codex has no runtime probe in this
slice. OpenCode runtime checks are
available only through the separate explicit `probe mcp-server --target
opencode --scope project` surface for locked project local-command rows.
Package-backed MCP commands may be floating or pinned. Pin policy is derived
from the package ecosystem rather than from nonempty selector text:

- npm is pinned only by a complete valid SemVer version. Partial versions,
  ranges, tags, and wildcards remain floating, following the selector forms in
  the [npm package specification](https://docs.npmjs.com/cli/v11/using-npm/package-spec/).
- Python is pinned only by a validated exact PEP 440 version, including valid
  epoch, pre-release, post-release, development, and local forms. Ranges,
  compatible-release clauses, exclusions, arbitrary equality, and wildcard
  equality remain floating, following the
  [PyPA version-specifier contract](https://packaging.python.org/en/latest/specifications/version-specifiers/).
- A container image is pinned only by a complete canonical lowercase
  `sha256:<64 hexadecimal digits>` digest. Every tag, including a version-like
  tag, remains floating because the
  [OCI distribution contract](https://github.com/opencontainers/distribution-spec/blob/main/spec.md)
  distinguishes tag lookup from digest identity.

Unknown or malformed selectors do not gain pinned assurance. They remain
eligible for delegated host execution when their structured argv is otherwise
valid, and daem does not rewrite that argv while classifying it. `add
mcp-server` warns for floating package identity, while lock and JSON plan output
record the directly declared package inputs that daem can derive and their
aggregate `pin_policy` without installing or probing packages. Repeated npx
`--package` options and uvx `--with` inputs all contribute to that set; one
floating input makes the whole delegated plan floating. Opaque or unknown
runner syntax may leave the diagnostic package set partial and always prevents
pinned assurance. Inputs whose package contents come from an external
requirements file likewise prevent pinned assurance because argv alone does
not enumerate them. uvx extras and direct-URL requirements that daem cannot
losslessly project into its canonical package-reference model follow the same
opaque, floating path while their exact argv remains unchanged. An exact
package version constrains only that direct package input; it is not a
transitive dependency lock or a reproducible-build claim.
Recognized options that take a separate value are invalid when that value is
missing, empty, or the `--` command delimiter. This is malformed argv structure,
not an opaque package selector, so daem rejects it before deriving pin policy.
Runtime MCP checks are a separate explicit surface: `daem probe mcp-server`
with `--dry-run` discloses the selected locked subject and side effects without
execution, while `--yes` may launch the exact locked stdio command and attempt
MCP initialize. That probe does not update the manifest, lockfile, statefile,
or host config. For the current stdio slice, endpoint health is
`not_applicable`, runtime authentication is `unsupported`, and tool inventory is
`unsupported`.

## Hooks

Hooks are declared with `[[hook]]`.

```toml
[[hook]]
name = "bd-prime-session"
event = "SessionStart"
matcher = "startup|resume"
type = "command"
command = "bd prime"
timeout = 30
status_message = "Preparing session"
targets = ["codex", "claude-code"]

[[hook.target_override]]
target = "claude-code"
matcher = "startup"
```

`[[hook.target_override]]` belongs to the most recent `[[hook]]` table,
following TOML array-of-table nesting rules.

Hooks manage native agent hook configuration only. The `command` string must
already be executable in the target host runtime environment. `daem` does
not fetch, install, hash, rewrite, or clean up hook scripts, helper directories,
binaries, plugin bundles, or trust records.
`daem add hook` and `daem remove hook` are authoring helpers for these command
declarations. They update the manifest and selected lockfile together; host
hook files change later through `apply`.
`status`, `apply --dry-run`, mutating `apply`, and manifest-aware `doctor`
surface warning-only diagnostics for selected supported hook commands when the
command has no explicit timeout, uses shell-like syntax, starts with a broad
interpreter, relies on host `PATH` lookup, or requires host trust review such as
Codex `/hooks`.

| Field | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | none | Unique hook name. |
| `event` | string | yes | none | Lifecycle event name. Event values are not enumerated yet. |
| `matcher` | string | no | empty | Host-specific event matcher expression. |
| `type` | string | no | `command` | Hook handler type. |
| `command` | string | yes | none | Command to run. |
| `timeout` | integer | no | `0` | Timeout in seconds. `0` means no manifest-level timeout value. |
| `status_message` | string | no | empty | Optional status text. |
| `targets` | array of strings | no | top-level `targets` | Target hosts for this hook. |
| `scope` | string | no | `defaults.scope` | Install scope. |
| `target_override` | array of tables | no | none | Target-specific hook fields. |

Supported hook `type` values:

- `command`

Validation rules:

- `name`, `event`, and `command` are required.
- `name` must be unique across `[[hook]]` entries.
- `targets`, if present, must contain valid target identifiers and no
  duplicates.
- `[[hook.target_override]]` entries must reference a target declared for that hook.
- Duplicate target overrides for the same hook are rejected.
- Hook `command` values are rendered as configuration strings. The command
  itself is not a source-resolved artifact and does not create a lockfile
  entry.
- Source-backed hook executable file payloads are declared separately under
  `[hook_asset.<name>]`. `[[hook]]` has no `source` field. A hook command may
  reference a selected same-scope asset with `{hook_file:<name>}` for supported
  Codex and Claude Code hook targets.
- Command strings without `{hook_file:<name>}` placeholders remain opaque host
  command text. `daem` does not infer, copy, hash, install, rewrite, or remove
  executable files from command paths such as `python3 hooks/foo.py`, `./foo`,
  `/opt/foo`, or `npx foo`.
  See [Hook Assets](#hook-assets) for the explicit managed payload boundary.
- `add hook` validates Codex and Claude Code hook shapes that daem can render
  today. OpenCode and Pi hook targets are accepted with lock-only warnings
  because native hook reconciliation is not implemented for those targets.
  Antigravity CLI hook targets are rejected by `add hook`; edit the manifest
  manually only when an explicit lock-only diagnostic is the intended state.

Hook target override fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `target` | string | yes | Target this override applies to. |
| `if` | string | no | Optional target-specific condition. |
| `matcher` | string | no | Optional target-specific matcher. |

Target overrides are manifest-only. The common hook authoring surface keeps
event, command, matcher, timeout, target, and scope without exposing a nested
target-override mini-language.

Documented hook host paths:

| Target | Project scope | Global scope | Adapter status |
| --- | --- | --- | --- |
| `claude-code` | `.claude/settings.json` | `settings.json` in the selected Claude profile (see below) | implemented |
| `codex` | `.codex/hooks.json` | `hooks.json` in the [Codex home](#codex-home) | implemented |

When daem first manages global Claude Code hooks for a manifest, it uses
`CLAUDE_CONFIG_DIR` from daem's environment, or `~/.claude` if unset.
`daem apply --dry-run` shows the actual settings file; after installation,
`daem list outputs` shows it as `resolved_path`. If the profile directory is a
symlink, daem records the directory it points to at installation time.

Later edits and additions go to the same file, even from a shell that selects
another profile. Hooks installed by older versions stay in `~/.claude/settings.json`.
Removing the last managed hook lets the next installation choose a new profile.

Global `[[agent_config]]` keys and hooks can share `settings.json` only when
they resolve to the same file. If an existing hook set belongs to a different
profile, daem refuses the combined change before writing and names both settings
files. Set `CLAUDE_CONFIG_DIR` to the hook directory shown in the message and
rerun the same command to manage the hooks and keys together.

Codex and Claude Code hooks are rendered into the top-level `hooks` aggregate
in the target host file. Multiple manifest hook entries for the same scope and
target share one physical aggregate document, but each entry keeps its canonical
`hook/<manifest-name>` subject identity in lock, state, status, and progress.
There is no synthetic target/scope aggregate resource id. One physical document
read or write may therefore produce several subject-level status rows.

Daem records each managed handler under `/hooks` and checks the current file
before making changes. If you add a handler yourself and then declare it in
the manifest, use `apply --manage-existing` to let daem take it over. This
applies even if daem already manages another handler in that file. The entire
`hooks` value must match what daem would write, and daem must be able to
identify the handler without guessing between duplicates. Renaming a declaration
without changing its uniquely identified handler needs no new consent.

The host file does not store hook names. If two declarations produce the
same event, matcher, command and options in one file after daem expands
script paths, daem refuses to install the pair. Renaming one declaration
won't resolve the conflict. If an older version installed duplicates, you
can keep them unchanged or release them together without editing the file.

When you change or remove a managed hook, daem preserves other settings and
the relative order of handlers it does not manage. Reordering managed handlers
within an event counts as drift. Removing the last managed handler removes
`/hooks` only if no handlers remain. Daem deletes the file only if no other
settings remain.

Codex hook reconciliation manages `key_path = "/hooks"` inside `hooks.json`
and rejects same-layer inline `[hooks]` in `config.toml` as unmanaged hook
content. Codex hooks written by `daem` are still non-managed Codex hooks,
so Codex may require the user to review and trust them through `/hooks` before
they run. The current support row is summarized under
[Command Hooks](host-integrations.md#command-hooks).

OpenCode and Pi hook targets also remain lock-only, but for a different reason:
their hook-like workflows are plugin or extension event bridges, not
declarative command hook files. Their product row is `diagnostic`; the reason
is `bridge-required`, and doctor exposes it through the detail `command hook
reconciliation requires an extension bridge surface`. The current support rows
are summarized under
[Command Hooks](host-integrations.md#command-hooks).

Antigravity CLI direct hook declarations remain lock-only because direct CLI
hook schema, merge, precedence, removal, and trust evidence are missing. `add
hook` rejects `antigravity-cli`; `remove hook` can still clean existing
manifest declarations without host mutation.

## Hook Assets

Hook assets are declared under `[hook_asset.<name>]`.

```toml
[hook_asset.guard]
source = "hooks/guard.sh"
kind = "file"
scope = "project"
executable = true

[[hook]]
name = "guard"
event = "PreToolUse"
command = "{hook_file:guard} --check"
targets = ["codex", "claude-code"]
```

Fields:

| Field | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| table key | string | yes | none | Stable asset identity used by lockfile, statefile, placeholders, and removal. |
| `source` | string or table | yes | none | A plain string is shorthand for a local source. Local source paths must be absolute at global scope. |
| `kind` | string | yes | none | Must be `file` in the current implementation slice. |
| `scope` | string | no | `defaults.scope` | Asset install scope. A hook may reference only an asset with the same effective scope. |
| `executable` | boolean | no | `false` | Create a new asset with mode `0700` when true, or `0600` when false. |

Daem stores project assets under `.daem/hook-assets/` in the selected project
root. On Unix, global assets go under `$XDG_DATA_HOME/daem/hook-assets/`, or
`~/.local/share/daem/hook-assets/` when `XDG_DATA_HOME` is unset or empty.

Use `{hook_file:<name>}` in hook commands rather than constructing a file path.
Quote the placeholder as a whole argument if the workspace path contains
spaces, for example `command = "'{hook_file:guard}' --check"`.
To find an installed asset, run [`daem list outputs`](cli.md#list) in the same
workspace and look for its managed row, for example `resource="hook_asset/guard"`.
The row's `path` is relative to the project root or starts with `@data/`, which
stands for [daem's data directory](cli.md#daem-storage-roots).

Current validation rules:

- `kind = "file"` is required. Directory assets, `entrypoint`,
  `{hook_dir:<name>}`, plugin-bundled hooks, standalone executable tools, and
  command path rewriting are not current product surfaces.
- Codex and Claude Code hooks of the same effective scope can share an asset
  through `{hook_file:<name>}`. Missing, malformed, cross-scope, or unsupported
  references fail before host mutation.
- Lock records the source and materialized asset identities, executable flag,
  scope, declaration provenance, and creation mode. Changing `executable`
  selects a different installation path. At an existing path, daem leaves the
  current permissions alone, including an executable bit you removed.
- Only a selected hook with `{hook_file:<name>}` requests installation or
  repair. Keep the asset declaration while a hook requests it. A literal
  path alone does not request a file, even when it matches the path daem
  would have inserted.
- If daem prepares a file before its handlers can be managed, the first
  accepted request fulfills the preparation for all tools. Until then,
  removing a request and applying to its target withdraws that part only.
- A managed handler can keep a file in use after the request ends. For
  example, replacing a placeholder with the exact path leaves the command
  unchanged. Changing a flag then ends the old input history, but the
  literal path still refers to the file. Daem checks recorded commands,
  not other programs on the machine. If an uncertain match could change
  whether the old file can be removed, daem stops rather than guessing.
- To update an asset shared by Codex and Claude Code, apply the update to both
  targets. If you apply to Codex alone while Claude Code still uses the old
  file, daem reports the conflict. `apply --ignore` leaves the asset and the
  Codex hook unchanged and applies independent changes.
- `apply --manage-existing` can adopt an unowned regular file at the selected
  asset path when its bytes match the locked asset. Adoption keeps its permissions.
- Import remains command-config-only. It does not infer `[hook_asset.<name>]`
  declarations from absolute, relative, shell, or `PATH` command text.
- Runtime hook trust and approval remain host-owned. Codex may still require
  `/hooks` review before running a rendered command.

## Instructions

Instructions are declared under `[instructions.<name>]`. Changing the
permissions of an installed instruction file does not make its contents stale.
Updating the file's text preserves its current permissions.

```toml
[instructions.project]
source = "AGENTS.md"
targets = ["codex", "claude-code"]

[instructions.project.target.claude-code]
render_to = "CLAUDE.md"
mode = "copy"
```

Git instruction files use the same repository locator and explicit ref as skills:

```toml
[instructions.project]
source = { git = "https://github.com/acme/guidance.git", path = "instructions/AGENTS.md", ref = "main" }
```

The path must resolve to a regular file at the locked commit, not a directory or
link. S3 file object instructions also use a structured source:

```toml
[instructions.project]
source = { s3 = "s3://daem/instructions/AGENTS.md", version_id = "3Lg...", region = "us-east-1" }
targets = ["codex"]
```

| Field | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `source` | string or source object | yes | none | Local instruction file path, local source object, Git file source, or S3 file object source. |
| `targets` | array of strings | no | top-level `targets` | Target hosts for this instruction resource. |
| `scope` | string | no | see below | Install scope. |
| `target` | table of tables | no | none | Target-specific rendering options. |

Instruction scope defaults:

- `[instructions.project]` defaults to `scope = "project"`.
- `[instructions.global]` defaults to `scope = "global"`.
- Other instruction names default to `defaults.scope`.

Instruction target rendering fields:

| Field | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `render_to` | string | no | target default | Target-specific supported instruction placement filename or path, relative to the target scope root. |
| `mode` | string | no | `copy` | Rendering mode for that target. |

Instruction output defaults:

- Codex project instructions render to `AGENTS.md`.
- Codex global instructions render to `AGENTS.md` in the [Codex home](#codex-home).
- Claude Code project instructions render to `CLAUDE.md`.
- Claude Code global instructions render to `~/.claude/CLAUDE.md`.
- OpenCode project/global instructions render to `AGENTS.md` and
  `~/.config/opencode/AGENTS.md`.
- Pi project/global instructions render to `AGENTS.md` and
  `~/.pi/agent/AGENTS.md`.
- Antigravity CLI project instructions render to `AGENTS.md` by default.
  `render_to = "GEMINI.md"` is a supported project-scope alternate.
  Antigravity CLI global instructions render to `~/.gemini/GEMINI.md`.

When `render_to` is set, it must be a canonical slash-separated relative path
that resolves to a supported placement row for the selected target and scope.
It is not an arbitrary output path. Discovery-only and runtime-only instruction
rows are not write destinations. For project scope, placement is relative to
the selected project manifest root. For global scope, `render_to` is still
written relative to the target's global instruction root, for example
`AGENTS.md` rather than `~/.codex/AGENTS.md`. Absolute paths,
parent-directory traversal, backslashes, `~` expansion, and non-canonical forms
such as `./AGENTS.md` or `nested/../AGENTS.md` are rejected during instruction
output planning.

Recognized instruction rendering `mode` values:

- `copy`
- `symlink`

`copy` is the only mode currently executable by `apply --dry-run` and
`apply --yes`. It applies to supported instruction file targets and supported
skill directory targets. Skill directory placement is supported for Codex,
Claude Code, OpenCode, Pi, and Antigravity CLI. Instruction `symlink` and Skill
`symlink`/`hardlink` are accepted by manifest parsing so desired state can be
represented, but their executable actions are rejected before dry-run output
or host mutation until placement, recovery-journal, and statefile semantics are
implemented together.

Validation rules:

- `source` is required.
- Git instruction sources require a repository-relative file path and an explicit ref; locking records the resolved commit.
- Structured local instruction sources must use `mode = "vendor"`.
- S3 instruction sources must use `format = "file"` or omit `format`.
- `targets`, if present, must contain supported target values and no duplicates.
- `[instructions.<name>.target.<target>]` must reference a target declared for that instruction resource.

`daem add instruction` can append a local or Git file instruction declaration or merge
new targets into an existing matching `[instructions.<name>]`. The authoring
command updates the manifest and selected lockfile together, but does not render
host instruction files, apply host changes, or mutate state. For Git, supply
`--ref` and a file path through `--path` or `owner/repo/path` shorthand.
Bare paths without Git options retain local-file interpretation. S3 instruction
file objects remain explicit manifest edits.
OpenCode, Pi, and Antigravity CLI project/global default instruction placements
can be selected through `--target`. Not-yet-implemented target/scope
combinations fail during prospective lock preflight before writing either file.
`daem remove instruction` removes an instruction declaration or selected
targets, including matching target-specific rendering tables, then refreshes
the lockfile from the prospective manifest. Host deletion still requires
explicit `apply`.

## Agent Configuration

`[[agent_config]]` manages selected keys or a dedicated whole configuration file
for Pi, Codex, Claude Code, OpenCode or Antigravity CLI. In key mode, declare only
values you want daem to keep consistent. Other settings, such as
a model or reasoning-effort choice changed by the host, remain unmanaged unless
you include them in the source.

To start from settings already on disk, preview [`daem import agent-config`](cli.md#import-agent-config)
with `--dry-run`. You can select keys from one host file or capture a dedicated
file in full. Before approving, check the local source path (`source`) and the
path it resolves to (`referent`). Secrets masked in the preview are written to
that file in plaintext. Capture leaves the host file, lockfile and ownership
records unchanged.

### Manage Selected Settings

For a project-scoped Codex setting, create `codex-preferences.toml` beside your
manifest:

```toml
[tui]
notifications = false
```

To add the declaration and refresh `daem.lock.toml` in one step, run:

```sh
daem add agent-config codex-preferences ./codex-preferences.toml \
  --target codex --scope project --config-path config.toml
```

Or add this declaration to `daem.toml` by hand and run `daem lock`:

```toml
[[agent_config]]
id = "codex-preferences"
targets = ["codex"]
scope = "project"
path = "config.toml"
source = "./codex-preferences.toml"
ownership = "keys"
```

Then preview, apply, and check:

```sh
daem apply --dry-run
daem apply --yes
daem status --check
```

This manages `tui.notifications` in `.codex/config.toml` under the manifest
directory. It does not copy the source over the entire file or add management
markers to the host document. Change the source and rerun `lock` and `apply` to
update or remove individual managed values. To remove the complete declaration
and refresh the lock, use `daem remove agent-config codex-preferences`. Preview
and apply to remove the managed values; unrelated settings remain. To leave the
host values in place and release management, use
`daem unmanage agent-config codex-preferences` followed by
`daem release agent-config codex-preferences` instead.

For Pi, use `targets = ["pi"]` and a JSON fragment such as
`{"retry":{"enabled":true}}` with `path = "settings.json"`; project placement
is `.pi/settings.json`. Configuration convergence does not establish that the
host has loaded the file or that a particular extension recognizes its values.

### Declaration Fields

| Field | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `id` | string | yes | none | Unique agent configuration declaration name. |
| `targets` | array of strings | no | top-level `targets` | Must resolve to exactly one target: `pi`, `codex`, `claude-code`, `opencode` or `antigravity-cli`. |
| `scope` | string | no | `defaults.scope` | `project` or `global`. |
| `path` | string | yes | none | Canonical slash-separated path relative to the selected agent's configuration root. |
| `source` | string or source object | yes | none | Local regular file, Git file source, or S3 file object; see [Sources](#sources). Local sources use vendor mode; global local sources must be absolute. |
| `ownership` | string | no | `keys` | `keys` manages selected values; `document` manages a dedicated whole file. See the ownership limits below. |
| `syntax` | string | no | target and path default | `json`, `jsonc`, `json-line-comments`, or `toml`. This selects parsing, not a validator for the agent's settings. |

`path` is relative to the selected agent's configuration root:

| Target | Project root | Global root |
| --- | --- | --- |
| `pi` | `<manifest-directory>/.pi` | `PI_CODING_AGENT_DIR`, default `~/.pi/agent` |
| `codex` | `<manifest-directory>/.codex` | [Selected Codex home](#codex-home) |
| `claude-code` | `<manifest-directory>/.claude` | `CLAUDE_CONFIG_DIR`, default `~/.claude` |
| `opencode` | `<manifest-directory>` | `<XDG_CONFIG_HOME>/opencode`, default `~/.config/opencode` |
| `antigravity-cli` | unsupported | `~/.gemini/antigravity-cli` |

OpenCode project paths must be under `.opencode/`, or select one of the root
files `opencode.json`, `opencode.jsonc`, `tui.json` or `tui.jsonc`. Antigravity CLI
declarations require global scope; it has no project preferences layer.
Omit the configuration root prefix from `path`. Absolute paths, `..`, `.`
components, empty components and backslashes are rejected. Preview does not create
missing host directories; confirmed apply creates the selected directories as
needed. Empty directory scaffolding can remain after removal or rollback.

Codex `config.toml` and global `<name>.config.toml` files use TOML. Pi
`settings.json` uses strict JSON; global `models.json` permits line comments.
For other configuration paths, `.json`, `.jsonc` and `.toml` select their matching
grammar. Key ownership requires a supported grammar: specify `syntax` if daem
cannot infer one. A known host document cannot override its required grammar.

### Ownership And Limits

Nonempty objects or tables expand into selected leaf keys. Scalars, JSON `null`,
arrays and explicitly empty objects are atomic values: daem manages each entire
value, not individual array elements. Multiple declarations may share a document
only with nonoverlapping ownership. Whole-file ownership cannot overlap key
ownership of the same physical file, including aliases.

Both ownership modes exclude reserved files and directory trees, such as those
used for authentication, runtime data, caches, installed packages and loading
controls. In shared settings, use dedicated resources for reserved keys such
as Codex `mcp_servers` and Claude Code `hooks`. See the [ownership rules](../openspec/specs/agent-configuration/spec.md#requirement-own-values-without-claiming-their-surrounding-document)
and their linked host profiles for the full restrictions. Do not put secrets
in source files or locks, even for keys that are not reserved.

Daem creates shared settings files with `0600`. If the file already exists,
editing or removing a managed hook, MCP server, or configuration key preserves
its current permissions. When Codex MCP and key declarations share `config.toml`,
daem applies and recovers both sets of changes together, including when the
declarations reach the file through different paths.

Daem refuses an edit that would overwrite or remove another managed output,
even when that output uses a different path to the same file or belongs to a
target outside `--target`. If removing a declaration would remove another
managed value, [exclude the selection](cli.md#unmanage) and
[release it](cli.md#release) without editing the file.

Selected-value drift is not silently overwritten. To take over a different
existing value or replace a changed managed value, use
[`replace agent-config`](cli.md#replace-agent-config) with explicit plan-bound
consent; ordinary `apply` does not gain replacement authority. Interrupted apply
can roll back the selected changes before state commit, or finalize a committed operation
without replaying host writes. A selected value outside both recorded versions
blocks recovery. See [interruption troubleshooting](troubleshooting.md#apply-was-interrupted).

Removing a managed key leaves its parent table or object in place. An empty
TOML profile table may still define a profile, so check how the host uses it
before deleting it manually. If you need to replace an implicit TOML parent
with an explicit header, first remove the managed dotted child through daem.
See the [structured editing rules](../openspec/specs/agent-configuration/spec.md#requirement-limit-structured-editing-to-the-selected-values)
for what is preserved.

Key-mode changes can be applied together with instructions, skills and independent
MCP configuration changes. These direct changes share one recovery operation;
failure before state commit can restore them together. Same-file Codex MCP and
key changes are composed into one document write.

Already-installed Pi packages can be reordered with keys in the same Pi settings
layer, including when the keys are already current. The combined document shares
one recovery operation; package options and unrelated package positions are retained.

Pi package installs, reinstalls and removals can accompany key additions, updates,
removals and ordinary file, skill or direct MCP changes. Desired key values settle before
execution and are checked after each command; key removals and other direct
changes follow the commands and their settings checks. Unexpected settings
changes stop the operation without automatic repair.
Pi adapter-backed MCP and required provider installations use the same sequence:
selected keys first, qualified provider installation if needed, then MCP configuration
and other remaining direct work. An unobservable or incompatible installed provider
version blocks application; it is not treated as a missing package to reinstall.
Codex global plugin installs and removals also support managed project/global
keys, with the same before/after checks and permission recovery. Codex may replace
its user config and tighten its access permissions; daem retains that tightening.
Claude Code, OpenCode and Antigravity CLI plugin commands can also accompany
managed keys when their private write namespaces do not overlap the managed configuration
files. Aliased or nested overlaps without a supported rewrite profile refuse
before effects; different host names alone do not establish separation.
OpenCode's direct removal and order updates retain their exact-source and
per-document rules. Physically separate order updates use the existing direct
execution path, including Pi order when only another settings layer is managed.
Preview and confirmed apply refuse unsupported combinations before effects.
An already-current extension does not by itself block direct changes or trigger
another installation. Pi, Codex, Claude Code, OpenCode and Antigravity CLI refresh
also support already-applied keys and dedicated whole files; they do not apply
pending settings or ownership changes. See
[refresh extension](cli.md#refresh-extension) for their checks and limits.
For a Pi settings layer containing managed keys, package order is reconciled from
the settings observed after extension commands, together with remaining direct work.
Newly discovered managed/foreign precedence
changes still require renewed interactive authorization; `--yes` does not grant
that additional consent. In a noninteractive run, inspect a fresh dry-run and retry.
Completed extension commands are not repeated just to finish the remaining order
change. An unverified removal retains its pending record and management claim.
A retry that confirms absence can settle that removal without repeating the command.
Dedicated whole-file ownership can accompany extension changes during apply when the
file is physically separate from settings the command can rewrite and from the
host's private plugin paths. Key changes settle first; whole-file creation,
updates and removal follow the commands with the other direct file changes.
Unexpected whole-file changes stop the operation before that file phase.
When narrowing a whole file to keys, retained keys and their ownership settle
before extension commands; released content is preserved. An empty key source
releases whole-file ownership after the commands. Matching key-to-whole adoption
also settles afterward and still requires `--manage-existing` and an exact
whole-source match.

### JSON-Family Editing

Structured JSON, JSONC and JSON-with-line-comments edits use the object's local
layout rather than formatting the whole document. Unedited keys are not
reordered or reindented. A nonempty object's trailing-comma preference survives
key addition and removal. The current renderer uses the containing layout
for new objects that have no style of their own, with a two-space multiline
default at the root. It does not keep the layout preferences of removed members
once an object is empty; adding a child to `{}` and then removing it can leave
a line break inside the object.

Writing a changed whole object value, including an MCP server body, serializes
that selected value again; its keys may be reordered and literals respelled.
The current renderer uses the original layout at the same path for nested
objects when available. It writes arrays and the objects inside them in
compact form, even if an array within the changed value did not change.
Comments are retained, but they can move because they are not attached to
particular values. Recovery does not promise to reproduce earlier formatting.
An unchanged assignment is skipped even when another assignment changes.

Retained CRLF line-comment endings are preserved. A lone CR terminating a line comment
is normalized to LF by the shared parser when editing; an unchanged document
retains its original bytes. An edited document without a final LF may gain one.

### Whole Files And Ownership Changes

Use `ownership = "document"` for an eligible dedicated file such as
`prefs.toml` or `prefs.jsonc`. A file with a supported grammar still has to
parse in that grammar. An admitted file without an inferred or explicit
grammar, such as a Pi agent Markdown file, is managed as bytes without parsing
its contents. Apply creates a missing file with mode `0600`. Source updates
replace the managed contents and preserve the file's current permissions.
Changing only its permissions does not trigger an update or block removal.
Removing the declaration deletes the file if its contents still match the
recorded version.
Shared host files such as Codex `config.toml` and Pi `settings.json`, along with
the reserved paths listed above, cannot use whole-document ownership.

To move a dedicated file, keep its declaration ID and change its path, scope,
or target. Run `daem lock`, then preview and apply. If the old file is already
absent at its recorded location, apply can create the file from the locked
source at the new location and retire the old management records without
writing to the old path. If you use `--target` for a move between agents,
select both agents to finish the move in one apply. Use a distinct destination;
another spelling for the same physical file does not transfer ownership.

To retain only selected keys from a managed whole file, keep the declaration's
`id`, target, scope and path. Set `ownership = "keys"` and keep only the keys
you want in the source. Released keys stay in the host file; an empty selection
releases the whole file without deleting it.

If the live bytes still match the recorded whole-file version, apply can
update the retained keys to their locked values while it switches ownership.
If the bytes have changed, even just in formatting, the retained keys must
already match the locked source; in that case, apply changes ownership without
rewriting the file.

If a writable local source in `vendor` mode needs to match new live values first,
`daem import agent-config <id> --update-source --dry-run --json` previews
replacing the selected source values with the values now on disk. To approve
noninteractively, replace `--dry-run` with `--yes --expect-plan <fingerprint>`
using the `fingerprint` from that preview. Make any further desired-value
changes after narrowing the changed file.

Run `daem lock`, preview with `daem apply --dry-run`, and apply to finish the
switch.

Interrupted narrowing follows the existing state-commit boundary. Before commit,
if the file still has the recorded post-apply bytes, rollback restores the exact
pre-operation bytes and keeps the file's current permissions. Otherwise it
restores only selected values, preserving edits to released keys and unrelated comments; a third selected value
blocks recovery. After commit, recovery finalizes without replaying host writes.

To switch from key ownership to whole-file ownership, keep the declaration's `id`,
target, scope and path, and set `ownership` to `document`. Its source must exactly
match the current host file, including comments and formatting. Relock and preview with
`daem apply --dry-run --manage-existing`, then run `daem apply --manage-existing`.
This records whole-file ownership and retires the declaration's
key records without rewriting the file or changing its permissions. A missing file,
different content, or another declaration's ownership blocks the switch; this is
not a way to reset a changed host file.

## Lock Behavior

`daem lock` reads the selected manifest, resolves lockable sources, and writes
`daem.lock.toml` next to that manifest. There is no independent public lockfile
selector. `daem add` and `daem remove` run the same prospective lockfile build
and write the manifest and lockfile as one authoring transaction; direct TOML
edits and imports still use `daem lock` as the explicit lock refresh step.

Current lock behavior:

- Project-scoped local skill and instruction sources are resolved relative to the manifest directory unless their paths are absolute. Global local skill and instruction sources must already be absolute.
- Git uses the system `git`; SHA-1 works without `--object-format`, SHA-256
  requires it. Capable Git always gets explicit `--object-format`;
  `GIT_DEFAULT_HASH` is not inherited. Network format observation contacts only
  the declared locator from a rooted repository, so enclosing `url.*.insteadOf`
  cannot redirect `ls-remote`.
- Git refs are resolved to immutable commits and stored as `resolved_ref`.
- Individual Git skill source `path` values may name a skill directory or `path = "."` when the repository root itself is the skill artifact and contains exact `SKILL.md`. Git `[[skill_group]]` source roots may also use `path = "."`, but there it means the root whose selected direct children are locked as separate skill artifacts.
- Git repository paths are exported from the resolved commit. Archive entries that escape the artifact directory or resolve to links are rejected.
- S3 sources are resolved through the AWS SDK default config chain, with
  per-source `region` as an optional override.
- `resolved_ref` records the VersionId S3 returned, or the requested ID if S3
  omitted it. Daem verifies the `content_hash` even on a cache hit. It can reuse
  an exact source and version match, but refetches objects with no version ID
  or the mutable `null` version and compares their identity with the lock.
  An ETag alone does not identify an immutable version.
- S3 archive extraction rejects path traversal, symlinks, hardlinks, and special
  files. S3 prefix directory sources are unsupported.
- Skill sources are validated as directories with a regular `SKILL.md`.
- Command-only supported Hooks lock no source artifact; each admitted target
  locks one canonical managed-aggregate contribution. The lock admits it
  only when the Hook codec can produce a structurally valid host document within
  enforced byte, depth, event, group, and handler bounds; rendered aggregate
  content is tracked separately.
- Instruction sources are locked as file sources and must resolve to regular files.
- `lock` expands selector-backed `[[skill_group]]` entries at the retained
  revision when one exists. `update` expands selected Git groups at the
  newly resolved revision. Both previews show additions, removals and
  content changes per skill.
- Schema 9 stores each selector group’s source and any resolved commit in
  `[[locked.discovery.skill_group]]`. The `locked.discovery.digest` lets
  readers check group membership and the set of locked configuration keys
  without discovering new skills or keys in working files.
- Daem orders `[[locked.subject]]` rows by `entity_id` then `subject_id`.
  For a selector-backed skill, `skill_set_member.declaration_identity` on the
  source row identifies the group. Direct skills have no group identity.
  Schemas 8 and 9 can also record a member with no active target in
  `[[locked.inactive_skill]]`. Its `entity_id` and `declaration_identity`
  record membership only. Installing it requires a new lock with a source
  and a placement.
- Collection-owned `[[locked.order_constraint]]` rows store profile `class_id`,
  host-load-identity `contract_version`, `runtime_meaning` and ordered `member`
  rows with exact `subject_id` and canonical `host_load_identity`. Rows sort by
  class id; members retain manifest order, never declaration-id order.
- Classes below two locked members are omitted. Persisted classes must contain
  all admitted members exactly once; duplicate host identities,
  dangling/cross-class members and profile contract/runtime drift are rejected.
  OpenCode locks config order, Pi runtime precedence. This neither records
  current host sequence nor mutates config, subject identity or route identity.
- Confirmed apply settles selected carrier install/removal before rereading each
  order class, then converges Pi package or OpenCode server/TUI sequences
  independently. Newly observed precedence changes require renewed confirmation;
  non-interactive apply stops. Partial multi-document success is reported
  without rollback claims, and retry derives work from fresh host files.
- Commands that consume a lock as current authority rederive every persisted
  host-load identity from the locked carrier source and the selected manifest
  context. A mismatch blocks `status`, `apply`, `refresh`, and `probe` until
  `daem lock` regenerates the snapshot. `outdated` and `update` require
  a matching snapshot and cannot repair stale path context.
- Active skills lock one exact-Supply subject and one managed-path projection per
  physical placement. Shared placements coalesce with canonical
  `consumer_targets`, scope, portable destination, content kind, placement mode,
  permission policy, full permission bits when `exact`, and adapter version.
  Exact `0000` differs from omission. No primary target, current filesystem
  state or machine-expanded path is recorded.
- Each Instructions resource locks one exact Supply subject with a
  non-executable file-use contract and deterministic materialization, plus one
  managed-file projection per supported placement. Shared files coalesce into
  one consumer set. Supply without a structurally valid file
  projection is rejected; apply/status require the projection set to match the
  manifest/profile refinement.
- Existing lockfile entries that are no longer declared by the manifest are removed by normal lockfile regeneration.
- Managed-aggregate realizations store a non-root RFC6901 `key_path`; an empty
  property is `/`, while `/a~1b` identifies the literal property `a/b`. The field
  records canonical key identity, not permission to mutate that key. The old
  `content_path` wire field is not accepted in the current schema.
- Daem writes [schema 9](install.md#lockfile-schema-9). Plan readers also
  accept valid locks in schemas 6–8. They translate schema 6 aggregate paths
  to `key_path` in memory, preserving source identities and leaving the
  lockfile untouched.
  Lock readers reject unsupported versions, invalid UTF-8, unknown
  keys and shapes, duplicate or zero-facet subjects, unknown realizations,
  invalid correlations, unsupported exact-Supply forms, malformed identities
  or contracts, missing `exact_permission_mode` for exact projections, and
  noncanonical values. `daem lock` and transactional authoring that regenerate
  the lock may atomically replace schemas 3–6 even without a readable plan.
  They keep compatible versions from a valid schema 6 plan.
  Schemas 3–5 must be regenerated before use as plans. Schema 3 was published by
  daem v0.1.0; earlier unknown and future schemas cannot be replaced, and
  future schemas require newer daem.
- Standalone `daem lock` can replace a file with an intact schema 7, 8 or 9
  header and malformed TOML. The rebuild does not relax what lock readers
  accept. Valid TOML with unrecognized lock contents is kept. Incompatible
  changes to a released lockfile's grammar or schema require a new version.
- The lockfile does not admit `generated_at`; readers reject it as an
  unknown key rather than treating timestamp metadata as lock authority.
- Interpreted lockfiles record canonical delegated package inputs recognized
  from argv and an ecosystem-derived `pin_policy`. Version-like tags, ranges,
  and unmodeled inputs do not establish `pinned`. The public manifest remains
  schema version 1 and needs no migration.
- Existing lockfiles are not replaced when lock generation fails.
- Resolver cache artifacts live under the selected source cache, but cache paths are not serialized into the lockfile.

Lockfile exactness does not delete host outputs. If a manifest resource is removed, `daem lock` removes the stale lockfile entry, but any previously rendered host file remains governed by the selected statefile, live drift checks, and `apply` reconciliation.

During apply, a local source is immutable input authority for that operation.
Daem rejects a host mutation whose physical path equals, contains, or is
contained by any local source consumed by the manifest; it does not delete or
rewrite an input and then claim convergence from the prior lock.

## Complete Example

```toml
version = 1
targets = ["codex", "claude-code"]

[defaults]
scope = "project"
install_mode = "copy"

[instructions.project]
source = "AGENTS.md"
targets = ["codex", "claude-code"]

[instructions.project.target.claude-code]
render_to = "CLAUDE.md"
mode = "copy"

[[skill]]
name = "oracle"
source = { git = "https://github.com/steipete/oracle.git", path = "skills/oracle", ref = "main" }
scope = "global"

[[skill]]
name = "local-review"
source = { path = "skills/local-review", mode = "vendor" }
targets = ["codex"]

[[skill_group]]
names = ["foo", "bar"]
source = { git = "https://github.com/example/skills.git", path = "skills", ref = "main" }
targets = ["codex", "claude-code"]

[[hook]]
name = "bd-prime-session"
event = "SessionStart"
matcher = "startup|resume"
type = "command"
command = "bd prime"
timeout = 30

[[hook.target_override]]
target = "claude-code"
matcher = "startup"
```

## Extension Carriers

`[[extension]]` currently admits five narrow host carrier relation rows: Claude
Code project or explicit-global marketplace plugins, Codex explicit-global
marketplace selectors, OpenCode project/global host-native plugin sources, Pi
project/global host-native package sources, and Antigravity CLI explicit-global
host-native plugin sources. Broader carrier families, targets, scopes, and
source forms remain future rows. Codex project-scoped plugin install is product
`unsupported` with reason `host-unavailable` in the current native Codex plugin
route. Claude Code explicit-global syntax is public `scope = "global"` and
projects to host `--scope user` only inside the supported delegated lifecycle
route. Claude Code `local` plugin scope is product `deferred` with reason
`not-modeled`.

Changing `source` on an already-managed declaration can converge through one
apply of the final manifest. The carrier, target and scope must stay within the
existing management contract; see
[managed source handoffs](host-integrations.md#managed-source-handoffs) for
replacement routes, retry and limits.

Refresh is an operation over this declaration and its exact current lock
contract, not another manifest field. `daem refresh extension <id>` selects one
supported row explicitly and never rewrites manifest or lock bytes. Host,
scope, evidence strength, and broader-effect details are listed in the
[Host Integration Contract](host-integrations.md#explicit-carrier-refresh) and
[CLI Reference](cli.md#refresh-extension).

```toml
[[extension]]
id = "context7-managed"
carrier = "claude-code-plugin"
targets = ["claude-code"]
scope = "project"
source = { marketplace = "context7@market" }

[[extension]]
id = "context7-global"
carrier = "claude-code-plugin"
targets = ["claude-code"]
scope = "global"
source = { marketplace = "context7@market" }

[[extension]]
id = "documents-managed"
carrier = "codex-plugin"
targets = ["codex"]
scope = "global"
source = { marketplace = "documents@openai-primary-runtime" }

[[extension]]
id = "formatter-managed"
carrier = "opencode-plugin"
targets = ["opencode"]
scope = "global"
source = { host_source = "@acme/opencode-formatter" }

[[extension]]
id = "tools-managed"
carrier = "pi-package"
targets = ["pi"]
scope = "project"
source = { host_source = "git:github.com/acme/pi-tools" }

[[extension]]
id = "guidance-managed"
carrier = "antigravity-cli-plugin"
targets = ["antigravity-cli"]
scope = "global"
source = { host_source = "modern-web-guidance@google" }
```

| Field | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `id` | string | yes | none | Stable daem declaration id and managed-instance key component. |
| `carrier` | string | yes | none | Must be `claude-code-plugin`, `codex-plugin`, `opencode-plugin`, `pi-package`, or `antigravity-cli-plugin` in the current implementation. |
| `targets` | array of strings | no | top-level `targets` | Effective target set must be exactly `["claude-code"]` for `claude-code-plugin`, `["codex"]` for `codex-plugin`, `["opencode"]` for `opencode-plugin`, `["pi"]` for `pi-package`, or `["antigravity-cli"]` for `antigravity-cli-plugin`; broad inherited targets are rejected. |
| `scope` | string | no | carrier-specific | Must be `project` or explicit `global` for `claude-code-plugin` in the current implementation. Public `scope = "global"` projects to host `--scope user` only inside the supported delegated host route; public `scope = "user"` is rejected, and Claude Code `local` is product `deferred` with reason `not-modeled`. Defaults do not authorize Claude Code global host mutation. Must be explicit `global` for `codex-plugin` and `antigravity-cli-plugin`; Codex project plugin scope is product `unsupported` with reason `host-unavailable` for the current native host route. Must be `project` or explicit `global` for `opencode-plugin` and `pi-package`; defaults do not authorize global host mutation. Other carrier scopes are unsupported. |
| `source` | table | yes | none | Must be `{ marketplace = "<plugin>@<marketplace>" }` for Claude Code and Codex, or `{ host_source = "<host-native-source>" }` for OpenCode/Pi/Antigravity CLI. Claude uses this canonical selector as both host argv and the installed-inventory key; bare plugin names are rejected. The selected value is passed as one structured argv element and must not begin with `-`; marketplace and host_source are mutually exclusive. The selected source grammar determines punctuation semantics: marketplace `:` and `@` bytes remain selector data, while a scheme-less password-bearing Git or host locator, including an optional host port, is credential userinfo only in a host-source. URL passwords, HTTP userinfo, all query fields, assignment-style fragments, credential-shaped key/value fields, other inline secrets, and raw host config are rejected before lock creation. Inert source fragments such as `#v1` remain valid. |

Credential inspection uses raw and bounded canonical source forms; a marketplace
source gains selector authority only when both retain one `plugin@marketplace`
partition, with no extra delimiter or URL userinfo. See [Host Integration
Contract](host-integrations.md) for source grammar.

Pi local package sources are context-resolved without requiring existence or
following symlinks. Native paths, `file://`, dot segments, and `~` collapse to
one lexical identity; project scope stores clean manifest-root-relative spelling
and global scope clean absolute spelling. Same-scope collisions are rejected.
Normalization does not make an external settings row source-exact or adoptable.

For `pi-package` relations, daem's carrier grammar preserves credential-free
local, remote and opaque npm arguments. Only direct registry specs and npm
aliases establish public package identity; the outer name is the relation
identity. The carrier grammar also classifies generic Git locators, including
`git+http`, `git+https` and `git+ssh` with a valid host and non-empty repository
path. Percent-encoded `@` in that path remains repository data. Daem uses that
classification for checkout identity and coupled removal checks.

The locked source is passed unchanged to Pi; daem does not convert generic Git
locators to Pi-specific package syntax. Use the explicit `git:` form above or
a lowercase `https://` or `ssh://` Git URL accepted by the installed Pi version.
The Pi settings-source dispatch modeled by Native MCP qualification treats bare
`github:`, `git+http://`, `git+https://`, `git+ssh://` and SCP-style
`git@host:owner/repo` entries as local paths, not Git package declarations.
For SSH Git intent, use a server-appropriate `ssh://user@host/owner/repo` URL.
`git:git@host:owner/repo` is an option only when the SSH user is `git`.
Repository path semantics depend on the server; these examples are not automatic
conversion rules. Daem's generic Git classification does not prove
host-parser equivalence. See [Pi Native And Adapter](host-integrations.md#pi-native-and-adapter)
for that qualification profile.

When daem classifies one of those bare spellings as Git, `add extension` warns
about the documented interpretation difference. `status` and `apply`, including
`apply --dry-run`, report it as a nonblocking diagnostic:
`extension.pi_source.bare_github`, `extension.pi_source.git_plus` or
`extension.pi_source.bare_scp`. The warning
identifies the extension and spelling category without repeating its source.
It does not run Pi, test whether a local path exists, or change the source;
`lock`, `update` and `outdated` remain unchanged. It is guidance, not a check of the
installed Pi version's parser or proof that installation will fail.

Lock stores a `host_relation` subject with route identity and operation
contracts. Status/apply preview disclose subject, target/scope, route/admission,
evidence source/availability/freshness, replay boundary, retained effects and
non-claims. Claude observations read version-2
`<CLAUDE_CONFIG_DIR>/plugins/installed_plugins.json`, falling back to
`~/.claude/plugins/installed_plugins.json`. Project rows match canonical
manifest root/`projectPath`; global rows match host `scope = "user"`. Missing
inventory is fresh empty evidence; malformed/unsupported/ambiguous/invalid
selected rows fail closed. The observer never invokes Claude or inspects
bundles, enabled settings, trust, readiness or contributions.

Confirmed apply may execute the exact host/scope install route in [Host
Integrations](host-integrations.md#host-delegated-carrier-lifecycle-routes):
Claude `claude plugin install ... --scope project|user`, Codex `codex plugin add
... --json`, OpenCode `opencode plugin` (`--global` only globally), Pi `pi
install` (`-l` only for project), Antigravity `agy plugin install`.
Codex/Claude/OpenCode/Pi require fresh exact selected-scope absence before
invocation and fresh exact presence for a managed claim. Antigravity selectors
instead require complete-pair absence, then bounded matching import/bundle
presence correlated with the exact pending source/route identity; passive
evidence cannot prove marketplace provenance. Malformed, duplicated, mismatched,
partial, unstable or symlinked selected Antigravity state blocks. Distinct
structural sources collapsing to one plugin name are rejected; identical shared
carriers remain valid.

Attempts and pending facts alone never authorize skip/removal. Interrupted
installs may complete correlation from fresh route-supported evidence; normally
finished attempts without a claim retire pending state. No-observer Antigravity
forms remain unsupported, not missing, and apply retries. Explicit
`--manage-existing` requires source-exact existing relations. Claims record
relation provenance, not artifact/version/cache convergence, enablement, trust,
readiness or contributions. Complete leases serialize shared routes/destinations
across manifests; plans rebuild and revalidate before any effect. Refresh,
removal, local release, unsupported prune, probes and
bundled-contribution import are separate operations. See
[carrier claim settlement](../openspec/specs/carrier-lifecycle/spec.md#requirement-establish-claims-from-qualified-selected-scope-evidence)
for how pending installs become durable claims.

For Claude Code project/global rows, exact desired absence with a durable
managed claim may invoke `claude plugin uninstall <plugin>@<marketplace> --scope
project|user --keep-data`. Apply requires fresh exact presence and no remaining
daem-known consumer, and retires authority only after fresh absence; command
result alone is insufficient. The route retains marketplace declarations, caches, metadata,
data, dependencies, credentials, trust/session state, siblings, and unrelated
resources; it does not prune residue, bundled contributions, ambient consumers,
or runtime state.

For Codex explicit-global desired absence with a durable claim and zero
remaining daem-known consumers, apply may invoke `codex plugin remove
<plugin>@<marketplace> --json`. Both selected config relation and
`plugins/cache/<marketplace>/<plugin>` must be freshly absent at the recorded
[Codex home](#codex-home).
Partial/uncertain results retain claim and pending removal; present config still
invokes with missing cache. Only config already absent before pending removal
allows no-invocation retirement, leaving orphan cache outside prune authority.
Marketplace declarations/snapshots, siblings and other-marketplace
relations/caches, credentials, trust/sessions, unrelated config and external
stores remain. No ambient-consumer or runtime unload/readiness claim is made.

For OpenCode project/global rows, exact desired absence with a durable claim
removes only the exact host-source row from every existing server/TUI JSON or
JSONC candidate; it does not run `opencode uninstall`. Missing candidates are
no-ops and are not created. Bounded structured edits preserve comments,
whitespace, tuples, siblings, unknown fields, empty arrays, and files; partial
success remains retryable until fresh absence from every candidate. Other
scopes, installations, caches, sources, data, credentials, sessions, runtime
activation, unrelated config, and non-selected layers remain untouched.

For a safe Antigravity explicit-global `PLUGIN@MARKETPLACE`, desired absence
with a durable claim, fresh residual correlation and zero remaining daem-known
consumers may invoke `agy plugin uninstall <plugin>`—the name, not selector.
Exit zero is insufficient: claim/pending authority retires only after fresh
absence of both import-manifest row and plugin directory. Partial results remain
retryable; already-absent pairs retire without invocation. Siblings,
credentials, trust/sessions, stores, source setup and IDE state remain;
marketplace provenance and ambient consumers are not proven. Opaque/local
sources receive no removal authority.

`daem add extension <id> <source>` and `daem remove extension <id>` are
authoring helpers for all five supported rows. Add accepts one opaque
carrier-native source operand; selected-target validation determines its
marketplace or host-native interpretation. Omitted target succeeds only when
manifest targets and source compatibility identify one supported row. Codex and
Antigravity CLI require explicit global scope and OpenCode/Pi default to
project. Remove selects the globally unique declaration id; optional target and
scope are safety filters and do not inherit add defaults. These helpers update
manifest and lockfile only. Removing a row expresses desired absence; manual
TOML omission followed by `lock` expresses the same state. Authoring never
invokes a host extension command. A later mutating `apply` may invoke only a
supported install/create or managed-relation removal route backed by durable
exact management authority and fresh route evidence. To keep the installation,
run `daem unmanage extension <id>`, then `daem release extension <id>`.
Neither desired absence nor release grants prune,
credential, trust, session, data, or contribution authority. Plugin-bundled
contributions remain provider-scoped facts, not standalone `[[mcp_server]]`,
`[[skill]]`, `[[hook]]`, instruction, command, rule, or app declarations.
`daem import` authors exact extension declarations for Codex global, Claude
Code project/global, OpenCode project/global, and Pi project/global rows. It
preserves exact host-native source spelling and relative order without
installing, claiming, locking, or mutating the host. Antigravity CLI inventory
does not recover the exact source needed for a declaration, so those rows are
reported as source-provenance skips.
External carrier adoption is an `apply --manage-existing` state-only claim
transition and requires no additional manifest field. It requires a declared
and locked relation, fresh source-exact passive correlation independent of
pending/claim state, no claim conflict, and fully supported install and removal
lifecycle contracts. It invokes no host route. Current support is limited to
the source-exact Claude Code, Codex, OpenCode, and exact-spelling Pi rows in the
[Host Integration Contract](host-integrations.md#external-carrier-adoption);
Antigravity CLI remains source-inexact. Carrier relation visibility alone is
still not adoption authority.

Directly authored and CLI-authored extension rows lower to identical lock,
status, and apply facts. Authoring support alone does not admit a host removal
route: generic managed-absence planning and local release are
current; Codex plugin rows additionally admit exact explicit-global managed
removal, Claude Code and Pi package rows admit exact project/global host-route
removal, and OpenCode plugin rows admit exact project/global direct
config-relation removal. Selector-shaped Antigravity CLI rows admit exact
explicit-global host-route removal. Other target-specific removal,
external-store prune, runtime readiness, current contribution inventory, and
bundled contribution import remain independently matrix-controlled.

## Current Non-Goals

The manifest models targets, scopes, instructions, skills, hooks, and supported
MCP exact-projection relations; intentionally unimplemented surfaces are
summarized in [Feature Support](features.md) and the owning host contracts.

- MCP remains limited to the supported Codex, Claude Code, OpenCode, Pi, and
  Antigravity CLI stdio slices and their documented project/global destinations,
  environment-reference rules, and rejection conditions. Shared Pi settings
  leave reader choice to Pi; the original Native and Adapter contracts remain
  available for existing records. Pi import and automatic migration are unsupported.
  Import does not infer ambient names. Config
  convergence, provider version, trust, approval, runtime readiness, endpoint
  health, tool inventory/policy, credentials, package/cache ownership, and
  broader host ownership remain separate or unsupported concerns. See the [MCP
  Servers](#mcp-servers) table, [Host Integration
  Contract](host-integrations.md#mcp-server-config), and the linked examples.

- Hook asset directory payloads, plugin-bundled hook installation, standalone
  executable installation, and command path rewriting. [Hook Assets](#hook-assets)
  documents the narrower supported regular-file payload boundary.
- Public `[[extension]]` carriers are limited to Codex global marketplace
  selectors, Claude Code project/global marketplace rows, OpenCode host-source
  rows, Pi package host-source rows, and Antigravity CLI explicit-global
  host-source rows. Codex project scope is `unsupported` (`host-unavailable`);
  Claude public global maps to host `--scope user`, public `scope = "user"` is
  rejected, and Claude `local` is `deferred` (`not-modeled`). Pi direct
  `pi-extension`, Antigravity project scope, and Antigravity import/link
  provenance rows are not public syntax. See [Extension
  Carriers](#extension-carriers).
- Symlink placement in mutating apply.
- OpenCode, Pi, or Antigravity CLI hook rendering semantics.
