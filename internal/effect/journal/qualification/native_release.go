package qualification

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/effect/fileset"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output/ownership"
)

type NativeReleaseReadOptions struct {
	Paths              journalrecord.NativeReleaseControlPaths
	OperationAuthority *rootedpath.EntryAuthority
	LocalAuthorities   []*rootedpath.EntryAuthority
	Filesystem         mutationfs.RootedReader
	Budget             *physicalwork.Budget
	State              durable.SnapshotReader
	Registry           func(context.Context) (ownership.Registry, error)
}

// NativeReleaseAssessment is produced only after the local FileSet fence is
// clear. Before preserves own metadata; After may still need own convergence.
type NativeReleaseAssessment struct {
	source       journalinventory.ActiveJournal
	after        bool
	needsRelease bool
	valid        bool
}

func (assessment NativeReleaseAssessment) CleanBefore() bool {
	return assessment.valid && !assessment.after
}

func (assessment NativeReleaseAssessment) CleanAfter() bool {
	return assessment.valid && assessment.after && !assessment.needsRelease
}

func (assessment NativeReleaseAssessment) NeedsOwnRelease() bool {
	return assessment.valid && assessment.after && assessment.needsRelease
}

func (assessment NativeReleaseAssessment) MatchesRevision(identity retirement.Identity, directory string, physical journalinventory.ActiveJournalAuthority) bool {
	return assessment.valid && assessment.source.MatchesRevision(identity, directory, physical)
}

func AssessNativeRelease(ctx context.Context, source journalinventory.ActiveJournal, options NativeReleaseReadOptions) (result NativeReleaseAssessment, resultErr error) {
	if ctx == nil || options.OperationAuthority == nil || options.Filesystem == nil || options.Budget == nil || options.State == nil || options.Registry == nil || len(options.LocalAuthorities) != 3 {
		return NativeReleaseAssessment{}, fmt.Errorf("native release assessment requires complete selected control and journal authority")
	}
	release, present := source.Record().NativeRelease()
	if !present {
		return NativeReleaseAssessment{}, fmt.Errorf("native release assessment requires its inventory purpose")
	}
	targets, err := MatchNativeReleaseTargets(ctx, release, options.Paths, options.Budget)
	if err != nil {
		return NativeReleaseAssessment{}, err
	}
	if err := ValidateNativeRevision(ctx, source.OperationDir(), source.Identity().JournalAuthorityFingerprint(), source.PhysicalAuthority(), options.Filesystem, options.OperationAuthority, options.Budget); err != nil {
		return NativeReleaseAssessment{}, err
	}
	capability, err := options.OperationAuthority.Acquire()
	if err != nil {
		return NativeReleaseAssessment{}, err
	}
	snapshot, readErr := options.Filesystem.SnapshotRootedDirectoryEntries(ctx, capability, 1)
	closeErr := capability.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return NativeReleaseAssessment{}, err
	}
	entries := snapshot.Entries()
	if !source.PhysicalAuthority().Matches(snapshot.RootIdentity()) || snapshot.RootMode() != retirement.DirectoryMode || !snapshot.RootOwnedByInvoker() ||
		len(entries) != 1 || entries[0].Name() != journalrecord.FileName || entries[0].Kind() != mutationfs.EntryKindFile || !entries[0].OwnedByInvoker() {
		return NativeReleaseAssessment{}, fmt.Errorf("native release journal-only evidence changed")
	}

	var phase fileset.CommitPointPhase
	paths := []string{options.Paths.Manifest, options.Paths.DefaultLock, options.Paths.State}
	for index, target := range targets {
		if options.LocalAuthorities[index] == nil {
			return NativeReleaseAssessment{}, fmt.Errorf("native release local target authority is missing")
		}
		capability, err := options.LocalAuthorities[index].Acquire()
		if err != nil {
			return NativeReleaseAssessment{}, err
		}
		if target.CommitPoint {
			phase, err = fileset.ObserveSettledIntentCommitPoint(ctx, filepath.Dir(target.Path), target, capability, options.Filesystem, options.Budget)
		} else {
			err = RequireOperationDestination(capability, paths[index])
		}
		if err := errors.Join(err, capability.Close()); err != nil {
			return NativeReleaseAssessment{}, err
		}
	}

	var expected durable.Snapshot
	switch phase {
	case fileset.CommitPointBefore:
		expected = release.Before()
	case fileset.CommitPointAfter:
		expected = release.After()
	default:
		return NativeReleaseAssessment{}, fmt.Errorf("native release requires its State commit point")
	}
	current, err := options.State(ctx)
	if err != nil {
		return NativeReleaseAssessment{}, err
	}
	if !current.Equal(expected) {
		return NativeReleaseAssessment{}, fmt.Errorf("native release State does not match its selected commit phase")
	}

	after := phase == fileset.CommitPointAfter
	registry, err := options.Registry(ctx)
	if err != nil {
		return NativeReleaseAssessment{}, err
	}
	needsRelease := false
	if after {
		_, needsRelease, err = release.Metadata().ApplyAfterCommit(registry)
	} else {
		err = release.Metadata().RequireBefore(registry)
	}
	if err != nil {
		return NativeReleaseAssessment{}, err
	}
	if err := ValidateNativeRevision(ctx, source.OperationDir(), source.Identity().JournalAuthorityFingerprint(), source.PhysicalAuthority(), options.Filesystem, options.OperationAuthority, options.Budget); err != nil {
		return NativeReleaseAssessment{}, err
	}
	if err := ctx.Err(); err != nil {
		return NativeReleaseAssessment{}, err
	}
	return NativeReleaseAssessment{source: source, after: after, needsRelease: needsRelease, valid: true}, nil
}
