package gitcli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
)

func isRemotePin(gitSource source.GitSource) bool {
	_, local := gitSource.Locator().LocalPath()
	return !local && gitSource.Ref().IsCommit()
}

func (resolver Resolver) cachedCommit(
	ctx context.Context,
	root *rootedpath.CapturedRoot,
	gitSource source.GitSource,
) (snapshot repositoryResolution, found bool, returnErr error) {
	commit := gitSource.Ref().String()
	format, err := gitObjectFormatFromCommitID(commit)
	if err != nil {
		return repositoryResolution{}, false, err
	}
	repository := newCachedRepository(resolver, gitSource.Locator(), format)
	present, err := repositoryCacheEntryExists(ctx, root, repository)
	if err != nil || !present {
		return repositoryResolution{}, false, err
	}

	handle, err := resolver.openVerifiedRepository(ctx, repository)
	if err != nil {
		return repositoryResolution{}, false, err
	}
	defer func() {
		returnErr = errors.Join(returnErr, handle.Close())
	}()

	object, present, err := handle.inspectCachedObject(ctx, commit)
	if err != nil || !present {
		return repositoryResolution{}, false, err
	}
	if object.id != commit || object.kind != "commit" {
		return repositoryResolution{}, false, fmt.Errorf("git ref %s is not the requested commit", gitSource.Ref().Canonical())
	}
	return repositoryResolution{repository: repository, commit: commit}, true, nil
}

type pinnedRefetch uint8

const (
	refetchOriginRefs pinnedRefetch = iota + 1
	refetchExactCommit
)

// replenishPinnedSnapshot runs only after a clean local observation of missing
// objects. Normal negotiation can omit descendants of a commit already present.
func (resolver Resolver) replenishPinnedSnapshot(
	ctx context.Context,
	snapshot repositoryResolution,
	transfer pinnedRefetch,
	sourceSpec source.Source,
	sourceID artifact.SourceID,
	options acquisition.OperationOptions,
) error {
	var fetch []string
	switch transfer {
	case refetchOriginRefs:
		fetch = refreshArgs()
	case refetchExactCommit:
		fetch = fetchCommitArgs(snapshot.commit)
	default:
		return fmt.Errorf("unsupported pinned Git refetch")
	}

	repository := snapshot.repository
	refetch := func() (repositoryResolution, error) {
		return resolver.withRepositoryCache(ctx, repository.locator, sourceSpec, sourceID, options, func(root *rootedpath.CapturedRoot) (result repositoryResolution, returnErr error) {
			present, err := repositoryCacheEntryExists(ctx, root, repository)
			if err != nil {
				return repositoryResolution{}, err
			}
			if !present {
				return repositoryResolution{}, fmt.Errorf("git repository cache disappeared before replenishing the pinned snapshot")
			}

			handle, err := resolver.openVerifiedRepository(ctx, repository)
			if err != nil {
				return repositoryResolution{}, err
			}
			defer func() {
				returnErr = errors.Join(returnErr, handle.Close())
			}()
			options.Emit(acquisition.EventFetch, sourceSpec, sourceID, artifact.ResolvedRef(snapshot.commit), nil)

			args := append([]string{"fetch", "--refetch"}, fetch[1:]...)
			if err := handle.runGit(ctx, args...); err != nil {
				return repositoryResolution{}, fmt.Errorf("replenish git objects for commit %s: %w", snapshot.commit, err)
			}
			return snapshot, nil
		})
	}
	if resolver.session == nil {
		_, err := refetch()
		return err
	}
	key := immutableRepositoryKey(repository.locator.String(), snapshot.commit)
	key.refetch = transfer
	_, err := resolver.session.resolve(ctx, key, refetch)
	return err
}

type gitObject struct {
	id   string
	kind string
}

func (resolver Resolver) qualifyPinnedObjects(
	ctx context.Context,
	snapshot repositoryResolution,
	sourceSpec source.Source,
	sourceID artifact.SourceID,
	options acquisition.OperationOptions,
	probe func() (missing bool, err error),
) error {
	missing, err := probe()
	if err != nil || !missing {
		return err
	}

	// A server may refuse an exact request for a historical commit that it
	// would supply through its advertised refs. Use normal acquisition order.
	for _, transfer := range [...]pinnedRefetch{refetchOriginRefs, refetchExactCommit} {
		if err := resolver.replenishPinnedSnapshot(ctx, snapshot, transfer, sourceSpec, sourceID, options); err != nil {
			return err
		}
		missing, err = probe()
		if err != nil || !missing {
			return err
		}
	}
	return fmt.Errorf("git snapshot at %s still has missing required objects after fetch", snapshot.commit)
}

func (resolver Resolver) checkPinnedArchive(ctx context.Context, snapshot repositoryResolution, gitPath string) (missing bool, returnErr error) {
	handle, err := resolver.openVerifiedRepository(ctx, snapshot.repository)
	if err != nil {
		return false, err
	}
	defer func() {
		returnErr = errors.Join(returnErr, handle.Close())
	}()

	missing, err = handle.snapshotMissingObjects(ctx, snapshot.commit)
	if err != nil {
		return false, fmt.Errorf("qualify pinned git archive at %s: %w", snapshot.commit, err)
	}
	if missing {
		_, _, err = handle.locatePinnedPath(ctx, snapshot.commit, gitPath)
		if err != nil {
			return false, err
		}
	}
	return missing, nil
}

func (handle *repositoryHandle) pinnedListingObject(ctx context.Context, commit string, gitPath string) (gitObject, bool, error) {
	object, present, err := handle.inspectCachedObject(ctx, gitObjectName(commit, gitPath))
	if err != nil || present {
		return object, present, err
	}

	entry, found, err := handle.locatePinnedPath(ctx, commit, gitPath)
	if err != nil || !found {
		return gitObject{}, false, err
	}
	if entry.kind != "tree" && entry.kind != "blob" {
		return gitObject{}, false, fmt.Errorf("git source path %q at %s has unsupported object kind %q", gitPath, commit, entry.kind)
	}
	object, present, err = handle.inspectCachedObject(ctx, entry.id)
	if err != nil || !present {
		return gitObject{}, false, err
	}
	if object != entry {
		return gitObject{}, false, fmt.Errorf("git tree entry does not match its cached object")
	}
	return object, true, nil
}

func (handle *repositoryHandle) inspectCachedObject(ctx context.Context, name string) (gitObject, bool, error) {
	reply, err := handle.inspectLocalGit(
		ctx, name+"\n", max(len(name), 64)+12,
		"cat-file", "--batch-check=%(objectname) %(objecttype)",
	)
	if err != nil {
		return gitObject{}, false, fmt.Errorf("inspect cached git object: %w", err)
	}
	if reply == name+" missing\n" {
		return gitObject{}, false, nil
	}

	line, complete := strings.CutSuffix(reply, "\n")
	id, kind, separated := strings.Cut(line, " ")
	if !complete || !separated || !isGitObjectID(id) {
		return gitObject{}, false, fmt.Errorf("git object inspection returned a malformed record")
	}
	switch kind {
	case "blob", "tree", "commit", "tag":
		return gitObject{id: id, kind: kind}, true, nil
	default:
		return gitObject{}, false, fmt.Errorf("git object inspection returned an unsupported type")
	}
}

// snapshotMissingObjects checks only the pinned commit's tree, not its history.
// Git archive can otherwise omit a missing attributes blob without failing.
func (handle *repositoryHandle) snapshotMissingObjects(ctx context.Context, commit string) (bool, error) {
	missing := false
	err := handle.consumeLocalGit(ctx, "", func(output io.Reader) error {
		reader := bufio.NewReaderSize(output, len(commit)+2)
		for {
			record, err := reader.ReadSlice('\n')
			if len(record) == 0 && errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("read missing git objects: %w", err)
			}
			if len(record) != len(commit)+2 || record[0] != '?' || !isGitObjectID(string(record[1:len(record)-1])) {
				return fmt.Errorf("git object walk returned a malformed missing-object record")
			}
			missing = true
		}
	}, "rev-list", "--quiet", "--objects", "--no-walk", "--missing=print", commit, "--")
	return missing, err
}

// locatePinnedPath proves absence from tree entries, not from an ambiguous
// commit:path lookup. A missing ancestor object is not a missing path.
func (handle *repositoryHandle) locatePinnedPath(ctx context.Context, commit string, gitPath string) (gitObject, bool, error) {
	root, err := handle.inspectLocalGit(ctx, "", len(commit)+1,
		"log", "--no-walk", "--no-patch", "--no-decorate", "--no-notes", "--no-show-signature", "--format=%T", commit, "--")
	if err != nil {
		return gitObject{}, false, fmt.Errorf("inspect pinned git commit tree: %w", err)
	}
	id, complete := strings.CutSuffix(root, "\n")
	if !complete || len(id) != len(commit) || !isGitObjectID(id) {
		return gitObject{}, false, fmt.Errorf("git commit inspection returned a malformed tree id")
	}
	object := gitObject{id: id, kind: "tree"}
	if gitPath == "." {
		return object, true, nil
	}

	for component := range strings.SplitSeq(gitPath, "/") {
		if object.kind != "tree" {
			return gitObject{}, false, absentGitPath(commit, gitPath)
		}
		tree, present, err := handle.inspectCachedObject(ctx, object.id)
		if err != nil || !present {
			return gitObject{}, false, err
		}
		if tree != object {
			return gitObject{}, false, fmt.Errorf("git tree entry does not match its cached object")
		}

		record, err := handle.inspectLocalGit(ctx, "", len(component)+len(commit)+32,
			"--literal-pathspecs", "ls-tree", "-z", "--full-tree", tree.id, "--", component)
		if err != nil {
			return gitObject{}, false, fmt.Errorf("inspect cached git tree member: %w", err)
		}
		if record == "" {
			return gitObject{}, false, absentGitPath(commit, gitPath)
		}
		line, complete := strings.CutSuffix(record, "\x00")
		entry, err := parseGitTreeRecord([]byte(line))
		if err != nil {
			return gitObject{}, false, err
		}
		if !complete || entry.name != component || len(entry.object.id) != len(commit) || !isGitObjectID(entry.object.id) {
			return gitObject{}, false, fmt.Errorf("git tree inspection returned an unexpected entry")
		}
		object = entry.object
	}
	return object, true, nil
}

func absentGitPath(commit string, gitPath string) error {
	return fmt.Errorf("git source path %q does not exist at %s", gitPath, commit)
}

func (handle *repositoryHandle) inspectLocalGit(ctx context.Context, input string, limit int, args ...string) (string, error) {
	var reply []byte
	err := handle.consumeLocalGit(ctx, input, func(reader io.Reader) error {
		var err error
		reply, err = io.ReadAll(io.LimitReader(reader, int64(limit)+1))
		if err == nil && len(reply) > limit {
			return fmt.Errorf("git inspection exceeds its expected output size")
		}
		return err
	}, args...)
	return string(reply), err
}

func (handle *repositoryHandle) consumeLocalGit(ctx context.Context, input string, consume func(io.Reader) error, args ...string) error {
	command, finish, err := handle.prepareCommand(ctx, args)
	if err != nil {
		return err
	}
	disableGitTransport(command)
	disableGitInspectionTracing(command)
	if input != "" {
		command.Stdin = strings.NewReader(input)
	}
	runErr := runGitCapture(ctx, command, consume, true)
	return errors.Join(runErr, finish(), ctx.Err())
}

func disableGitTransport(command *exec.Cmd) {
	command.Env = append(command.Env, "GIT_ALLOW_PROTOCOL=")
}

func disableGitInspectionTracing(command *exec.Cmd) {
	command.Env = slices.DeleteFunc(command.Env, func(entry string) bool {
		return strings.HasPrefix(entry, "GIT_TRACE")
	})
	// Trace2 can also be enabled through system or global configuration.
	command.Env = append(command.Env, "GIT_TRACE2=0", "GIT_TRACE2_EVENT=0", "GIT_TRACE2_PERF=0")
}
