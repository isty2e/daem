package filerepair

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/storage/commit"
)

// Execute mutates only the already-published selected file under the caller's
// existing lease, claim/protection and approval fences.
func (p Plan) Execute(ctx context.Context, active inventory.ActiveJournal) error {
	if p.fingerprint == "" {
		return fmt.Errorf("selected file plan is unavailable")
	}
	fresh, err := Prepare(ctx, p.options)
	if err != nil {
		return err
	}
	if fresh.fingerprint != p.fingerprint {
		return fmt.Errorf("selected file changed since the approved preview")
	}
	b := binding{p.options.Namespace, p.options.Destination, p.options.Filesystem}
	return b.transition(ctx, active, p.placement, liveFile{p.placement.Before, fresh.identity}, false)
}

func (p Plan) RequirePublished(ctx context.Context) error {
	if p.fingerprint == "" {
		return fmt.Errorf("selected file plan is unavailable")
	}
	b := binding{p.options.Namespace, p.options.Destination, p.options.Filesystem}
	if _, err := b.requireParent(ctx, p.placement); err != nil {
		return err
	}
	live, err := b.observe(ctx, p.placement.After.Size)
	if err != nil {
		return err
	}
	if live.image != p.placement.After {
		return fmt.Errorf("selected file is not in its recorded published state")
	}
	_, err = b.requireParent(ctx, p.placement)
	return err
}

type RollbackEvidence struct {
	Needed bool
	Object string
}

// PrepareRollback compares the recorded before and after states without
// observing Supply. Evidence carries no file bytes or mutation capability.
func PrepareRollback(ctx context.Context, space mutationnamespace.Namespace, destination mutationnamespace.Destination, filesystem mutationfs.RootedReader, p record.SelectedFilePlacement) (RollbackEvidence, error) {
	current, needed, err := (binding{space, destination, filesystem}).undo(ctx, p)
	if err != nil || !needed {
		return RollbackEvidence{}, err
	}
	witness, ok := current.identity.(interface{ ObjectFingerprint() (string, error) })
	if !ok {
		return RollbackEvidence{}, fmt.Errorf("selected file object evidence is unavailable")
	}
	id, err := witness.ObjectFingerprint()
	if err != nil {
		return RollbackEvidence{}, err
	}
	return RollbackEvidence{Needed: true, Object: id}, nil
}

func (b binding) undo(ctx context.Context, p record.SelectedFilePlacement) (liveFile, bool, error) {
	if err := p.Validate(); err != nil {
		return liveFile{}, false, err
	}
	if p.Scope != b.destination.Scope() || p.Destination != b.destination.Logical().String() || p.HostPath != b.destination.HostPath() {
		return liveFile{}, false, fmt.Errorf("recorded selected filename differs from qualified placement")
	}
	provenance, err := p.Provenance()
	if err != nil {
		return liveFile{}, false, err
	}
	if err := provenance.Match(b.destination.RootedPath().Root()); err != nil {
		return liveFile{}, false, err
	}
	if _, err := b.requireParent(ctx, p); err != nil {
		return liveFile{}, false, err
	}
	current, err := b.observe(ctx, max(p.Before.Size, p.After.Size))
	if err != nil {
		return liveFile{}, false, err
	}
	if current.image == p.Before {
		return current, false, nil
	}
	if current.image != p.After {
		return liveFile{}, false, fmt.Errorf("selected file is neither recorded state")
	}
	group, err := b.writableGroup(ctx)
	if err != nil {
		return liveFile{}, false, err
	}
	if p.Before.Present {
		if group != p.Before.Group {
			return liveFile{}, false, fmt.Errorf("selected file cannot reconstruct the displaced group")
		}
	} else {
		capability, err := b.namespace.Acquire(b.destination)
		if err != nil {
			return liveFile{}, false, err
		}
		_, qualErr := commit.QualifyRootedSkillMember(ctx, capability, current.identity, true)
		if err := errors.Join(qualErr, capability.Close()); err != nil {
			return liveFile{}, false, err
		}
	}
	return current, true, nil
}

func Rollback(ctx context.Context, space mutationnamespace.Namespace, destination mutationnamespace.Destination, filesystem mutationfs.RootedReader, p record.SelectedFilePlacement, active inventory.ActiveJournal) error {
	b := binding{space, destination, filesystem}
	current, needed, err := b.undo(ctx, p)
	if err != nil || !needed {
		return err
	}
	return b.transition(ctx, active, p, current, true)
}

func (b binding) transition(ctx context.Context, active inventory.ActiveJournal, p record.SelectedFilePlacement, current liveFile, undo bool) error {
	journal, ok := active.Record().SelectedFile()
	if !ok {
		return fmt.Errorf("selected file effect requires its published journal")
	}
	want, err := p.Fingerprint()
	if err != nil {
		return err
	}
	index := -1
	for i, placement := range journal.Placements() {
		if placement.Scope != p.Scope || placement.Destination != p.Destination {
			continue
		}
		got, err := placement.Fingerprint()
		if err != nil {
			return err
		}
		if got == want {
			index = i
		}
		break
	}
	if index < 0 {
		return fmt.Errorf("selected file effect differs from its published journal")
	}
	images, err := inventory.OpenSelectedPayloads(ctx, active, b.store, b.namespace.MemberTraversalBudget())
	if err != nil {
		return err
	}
	defer images.Close()
	if err := images.Verify(ctx, journal); err != nil {
		return err
	}
	if p.Before == p.After {
		return nil
	}
	after := p.After
	if undo {
		after = p.Before
	}
	parent, err := b.requireParent(ctx, p)
	if err != nil {
		return err
	}
	capability, err := b.namespace.Acquire(b.destination)
	if err != nil {
		return err
	}
	if !after.Present {
		return commit.RemoveRootedSelectedFile(ctx, capability, current.identity, parent)
	}
	for _, blob := range journal.Blobs() {
		if blob.Placement == index && blob.Before == undo {
			return commit.WriteRootedSelectedFile(ctx, capability, after.Size, after.Digest, after.Group, func(w io.Writer) error { return images.Copy(ctx, blob.Payload(), w) }, after.Mode, current.identity, parent)
		}
	}
	return errors.Join(fmt.Errorf("selected file image is missing from its record"), capability.Close())
}

func (b binding) requireParent(ctx context.Context, p record.SelectedFilePlacement) (mutationfs.EntryIdentity, error) {
	expected, err := p.ParentProvenance()
	if err != nil {
		return nil, err
	}
	current, id, err := b.observeParent(ctx)
	if err != nil {
		return nil, err
	}
	if expected != current {
		return nil, fmt.Errorf("selected file parent authority differs from its recorded placement")
	}
	return id, nil
}
