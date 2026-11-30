package gitcli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
)

// ListSourceRoot lists direct child directories of a Git source root without exporting or hashing the root tree.
func (resolver Resolver) ListSourceRoot(
	ctx context.Context,
	sourceSpec source.Source,
	options acquisition.OperationOptions,
) (source.RootListing, error) {
	if ctx == nil {
		return source.RootListing{}, fmt.Errorf("git root listing context is required")
	}
	if err := ctx.Err(); err != nil {
		return source.RootListing{}, err
	}

	gitSource, ok := sourceSpec.Git()
	if !ok {
		return source.RootListing{}, fmt.Errorf("git resolver only supports git sources, got %q", sourceSpec.Kind())
	}
	sourceID, err := source.SourceIDFor(sourceSpec)
	if err != nil {
		return source.RootListing{}, err
	}
	snapshot, err := resolver.resolveRepositoryCommit(ctx, gitSource, sourceSpec, sourceID, options)
	if err != nil {
		return source.RootListing{}, err
	}

	gitPath := gitSource.RepositoryPath().String()
	budget := options.RootListingBudget()
	if !isRemotePin(gitSource) {
		listing, _, err := resolver.listSnapshot(ctx, snapshot, gitPath, false, sourceSpec, budget)
		return listing, err
	}

	var listing source.RootListing
	if err := resolver.qualifyPinnedObjects(ctx, snapshot, sourceSpec, sourceID, options, func() (bool, error) {
		var missing bool
		var err error
		listing, missing, err = resolver.listSnapshot(ctx, snapshot, gitPath, true, sourceSpec, budget)
		return missing, err
	}); err != nil {
		return source.RootListing{}, err
	}
	return listing, nil
}

func (resolver Resolver) listSnapshot(
	ctx context.Context,
	snapshot repositoryResolution,
	gitPath string,
	pinned bool,
	sourceSpec source.Source,
	budget *source.RootListingBudget,
) (listing source.RootListing, missing bool, returnErr error) {
	handle, err := resolver.openVerifiedRepository(ctx, snapshot.repository)
	if err != nil {
		return source.RootListing{}, false, err
	}
	defer func() {
		returnErr = errors.Join(returnErr, handle.Close())
	}()

	objectName := gitObjectName(snapshot.commit, gitPath)
	var objectKind string
	if pinned {
		object, present, err := handle.pinnedListingObject(ctx, snapshot.commit, gitPath)
		if err != nil || !present {
			return source.RootListing{}, !present && err == nil, err
		}
		objectName, objectKind = object.id, object.kind
	} else {
		output, err := handle.gitOutput(ctx, inspectObjectArgs(objectName)...)
		if err != nil {
			return source.RootListing{}, false, absentGitPath(snapshot.commit, gitPath)
		}
		objectKind = strings.TrimSpace(output)
	}

	var childNames []string
	var artifactKind artifact.ArtifactKind
	switch objectKind {
	case "tree":
		childNames, err = handle.listTreeDirectories(ctx, objectName, budget, pinned)
		if err != nil {
			return source.RootListing{}, false, fmt.Errorf("list git source path %q at %s: %w", gitPath, snapshot.commit, err)
		}
		artifactKind = artifact.ArtifactKindDirectory
	case "blob":
		artifactKind = artifact.ArtifactKindFile
	default:
		return source.RootListing{}, false, fmt.Errorf(
			"git source path %q at %s has unsupported object kind %q", gitPath, snapshot.commit, objectKind,
		)
	}
	if err := ctx.Err(); err != nil {
		return source.RootListing{}, false, err
	}
	listing, err = source.NewRootListing(sourceSpec, artifact.ResolvedRef(snapshot.commit), artifactKind, childNames)
	return listing, false, err
}

func (handle *repositoryHandle) listTreeDirectories(
	ctx context.Context,
	objectName string,
	budget *source.RootListingBudget,
	pinned bool,
) ([]string, error) {
	var childNames []string
	read := func(output io.Reader) error {
		var err error
		childNames, err = readGitTreeDirectories(output, budget)
		return err
	}
	args := listTreeArgs(objectName)
	if pinned {
		err := handle.consumeLocalGit(ctx, "", read, args...)
		return childNames, err
	}
	err := handle.consumeGitOutput(ctx, read, args...)
	return childNames, err
}

func readGitTreeDirectories(
	output io.Reader,
	budget *source.RootListingBudget,
) ([]string, error) {
	childNames := make([]string, 0)
	maximumEntryNameBytes := budget.MaximumEntryNameBytes()
	readerSize := int(maximumEntryNameBytes) + 256
	reader := bufio.NewReaderSize(output, readerSize)
	for {
		record, readErr := reader.ReadSlice(0)
		if errors.Is(readErr, io.EOF) && len(record) == 0 {
			return childNames, nil
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			return nil, budget.AdmitEntryName(int(maximumEntryNameBytes) + 1)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil, fmt.Errorf("git tree listing ended without a NUL record terminator")
			}
			return nil, readErr
		}

		entry, err := parseGitTreeRecord(record[:len(record)-1])
		if err != nil {
			return nil, err
		}
		if err := budget.AdmitEntryName(len(entry.name)); err != nil {
			return nil, err
		}
		if entry.object.kind == "tree" {
			childNames = append(childNames, entry.name)
		}
	}
}

type gitTreeEntry struct {
	name   string
	object gitObject
}

func parseGitTreeRecord(record []byte) (gitTreeEntry, error) {
	metadata, name, ok := strings.Cut(string(record), "\t")
	if !ok || len(name) == 0 {
		return gitTreeEntry{}, fmt.Errorf("git tree listing contains a malformed record")
	}
	fields := strings.Fields(metadata)
	if len(fields) != 3 || fields[0] == "" || fields[2] == "" {
		return gitTreeEntry{}, fmt.Errorf("git tree listing contains malformed metadata")
	}
	switch fields[1] {
	case "tree", "blob", "commit":
		return gitTreeEntry{name: name, object: gitObject{kind: fields[1], id: fields[2]}}, nil
	default:
		return gitTreeEntry{}, fmt.Errorf("git tree listing contains unsupported object kind %q", fields[1])
	}
}

func gitObjectName(commit string, gitPath string) string {
	if gitPath == "." {
		return commit + "^{tree}"
	}

	return commit + ":" + gitPath
}
