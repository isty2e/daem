package inventory

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"slices"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
)

// ManagementReleaseOptions selects the metadata-only journal reader. Other
// purposes must go through their own recovery and retirement paths.
func ManagementReleaseOptions(filesystem mutationfs.Reader, work rootedpath.PhysicalTraversalBudget) Options {
	return Options{Filesystem: filesystem, PhysicalPathBudget: work, Decoder: journalrecord.DecodeManagementReleaseSnapshot}
}

// ReopenManagementRelease matches the active tree, including when an
// interruption left its prepared retirement control alongside it.
func ReopenManagementRelease(ctx context.Context, expected ActiveJournal, filesystem mutationfs.Reader, work rootedpath.PhysicalTraversalBudget) (source ActiveJournal, retiring bool, err error) {
	if _, ok := expected.Record().ManagementRelease(); !ok {
		return ActiveJournal{}, false, fmt.Errorf("management release needs an independently selected active record")
	}
	observed, err := loadRoot(ctx, filepath.Dir(expected.OperationDir()), ManagementReleaseOptions(filesystem, work), true)
	if err != nil {
		return ActiveJournal{}, false, err
	}
	state := observed.Decision().State()
	if state != retirement.StateActive && state != retirement.StatePrepared {
		return ActiveJournal{}, false, fmt.Errorf("management release is not active (%s): %s", state, observed.Decision().Detail())
	}
	current := observed.Active()
	if current == nil || !current.MatchesRevision(expected.Identity(), expected.OperationDir(), expected.PhysicalAuthority()) {
		return ActiveJournal{}, false, fmt.Errorf("management release active directory or record changed")
	}
	return *current, state == retirement.StatePrepared, nil
}

// StateImage returns a copy of a verified member of this active release.
func (active ActiveJournal) StateImage(name string) []byte {
	return slices.Clone(active.stateImages[name])
}

func readReleaseImages(ctx context.Context, options Options, directory string, snapshot mutationfs.DirectorySnapshot, release journalrecord.ManagementRelease) (map[string][]byte, error) {
	images := release.StateImages()
	if len(images) == 0 {
		return nil, nil
	}
	work, ok := options.PhysicalPathBudget.(interface{ AdmitPhysicalWork(int, int, int64) error })
	if !ok {
		work = physicalwork.NewCaptureBudget(options.PhysicalPathBudget)
	}

	files := make(map[string][]byte, len(images))
	members := snapshot.Entries()
	for _, image := range images {
		idx := slices.IndexFunc(members, func(member mutationfs.DirectoryEntrySnapshot) bool { return member.Name() == image.Name })
		if idx < 0 {
			return nil, fmt.Errorf("management release lacks %s", image.Name)
		}
		member := members[idx]
		if member.Kind() != mutationfs.EntryKindFile || !member.OwnedByInvoker() || member.Mode() != journalrecord.Mode || member.Size() != image.Size {
			return nil, fmt.Errorf("management release %s has invalid metadata", image.Name)
		}
		if err := work.AdmitPhysicalWork(0, 1, image.Size); err != nil {
			return nil, err
		}
		file, err := options.Filesystem.ReadRegularFileSnapshotUpTo(ctx, filepath.Join(directory, image.Name), image.Size)
		if err != nil {
			return nil, err
		}
		if file.Identity() == nil || !file.Identity().Equal(member.Identity()) || file.Mode() != member.Mode() {
			return nil, fmt.Errorf("management release %s changed while reading", image.Name)
		}
		content := file.Content()
		if err := image.Verify(content); err != nil {
			return nil, err
		}
		files[image.Name] = content
	}
	return files, nil
}

func validateManagementReleaseLayout(ctx context.Context, filesystem mutationfs.Reader, directory string, snapshot mutationfs.DirectorySnapshot, release journalrecord.ManagementRelease) error {
	members := snapshot.Entries()
	if snapshot.RootMode().Perm() != retirement.DirectoryMode || len(members) != 2+len(release.StateImages()) {
		return fmt.Errorf("management release has a different private journal layout")
	}
	var local mutationfs.DirectoryEntrySnapshot
	for _, member := range members {
		switch member.Name() {
		case journalrecord.FileName, journalrecord.StateBeforeName, journalrecord.StateAfterName:
			// Inventory has already checked the record and every declared image.
		case journalrecord.ReleasePhaseDirectory:
			local = member
		default:
			return fmt.Errorf("management release journal contains an unexpected member")
		}
	}
	if local.Kind() != mutationfs.EntryKindDirectory || !local.OwnedByInvoker() || local.Mode().Perm() != retirement.DirectoryMode {
		return fmt.Errorf("management release phase directory is not qualified")
	}
	localDir := filepath.Join(directory, journalrecord.ReleasePhaseDirectory)
	current, err := filesystem.SnapshotDirectory(ctx, localDir, 1)
	if err != nil {
		return err
	}
	if current.RootIdentity() == nil || !current.RootIdentity().Equal(local.Identity()) || current.RootMode() != local.Mode() || !current.RootOwnedByInvoker() {
		return fmt.Errorf("management release phase directory changed while inspecting")
	}
	children := current.Entries()
	if len(children) != 1 {
		return fmt.Errorf("management release requires exactly one phase file")
	}
	entry := children[0]
	if entry.Name() != journalrecord.ReleaseReadyName && entry.Name() != journalrecord.ReleaseCommittedName {
		return fmt.Errorf("management release contains an unknown phase file")
	}
	witness := release.Witness()
	if entry.Kind() != mutationfs.EntryKindFile || !entry.OwnedByInvoker() || entry.Mode().Perm() != journalrecord.Mode || entry.Size() != int64(len(witness)) {
		return fmt.Errorf("management release phase file is not qualified")
	}
	proof, err := filesystem.ReadRegularFileSnapshotUpTo(ctx, filepath.Join(localDir, entry.Name()), int64(len(witness)))
	if err != nil {
		return err
	}
	if proof.Identity() == nil || !proof.Identity().Equal(entry.Identity()) || proof.Mode() != entry.Mode() || !bytes.Equal(proof.Content(), witness) {
		return fmt.Errorf("management release phase file differs from its immutable record")
	}
	return ctx.Err()
}
