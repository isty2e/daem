package skillrepair

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/storage/commit"
)

// Execute requalifies exactly the approved plan. The caller must have retained
// the existing lease and published this placement's record before calling it.
func (p Plan) Execute(ctx context.Context, active inventory.ActiveJournal) error {
	if p.fingerprint == "" {
		return fmt.Errorf("skill repair plan is unavailable")
	}
	fresh, err := Prepare(ctx, p.options)
	if err != nil {
		return err
	}
	if p.fingerprint != fresh.fingerprint {
		return fmt.Errorf("skill member effects changed since the approved preview")
	}
	b := binding{p.options.Namespace, p.options.Destination, p.options.Filesystem}
	blobs, copyBlob, err := b.openBlobs(ctx, active, p.placement, false)
	if err != nil {
		return err
	}
	defer blobs.Close()
	return b.apply(ctx, fresh.placement.Effects, fresh.qualified, copyBlob)
}

// PrepareRollback verifies the entire recorded set before host compensation.
// It reads only member evidence and the topology needed to remove a directory.
func PrepareRollback(ctx context.Context, namespace mutationnamespace.Namespace, destination mutationnamespace.Destination, filesystem mutationfs.RootedReader, p record.SkillPlacement) ([]record.SkillMemberEffect, error) {
	actions, _, err := prepareRollback(ctx, namespace, destination, filesystem, p, nil)
	return actions, err
}

func PrepareRollbackWithWork(ctx context.Context, namespace mutationnamespace.Namespace, destination mutationnamespace.Destination, filesystem mutationfs.RootedReader, p record.SkillPlacement) ([]record.SkillMemberEffect, int, error) {
	var listings int
	actions, _, err := prepareRollback(ctx, namespace, destination, filesystem, p, &listings)
	return actions, listings, err
}

func prepareRollback(ctx context.Context, namespace mutationnamespace.Namespace, destination mutationnamespace.Destination, filesystem mutationfs.RootedReader, p record.SkillPlacement, listingWork *int) ([]record.SkillMemberEffect, map[string]mutationfs.EntryIdentity, error) {
	if err := p.Validate(); err != nil {
		return nil, nil, err
	}
	if p.Scope != destination.Scope() || p.Destination != destination.Logical().String() || p.HostPath != destination.HostPath() {
		return nil, nil, fmt.Errorf("recorded skill placement differs from qualified destination")
	}
	prov, err := p.Provenance()
	if err != nil {
		return nil, nil, err
	}
	if err := prov.Match(destination.RootedPath().Root()); err != nil {
		return nil, nil, err
	}
	b := binding{namespace, destination, filesystem}
	observed := make(map[string]observed, len(p.Effects))
	intended := make(map[string]record.SkillMemberState, len(p.Effects))
	var actions []record.SkillMemberEffect
	topology := newObservationSet()
	for _, e := range p.Effects {
		limit := max(e.Before.Size, e.After.Size)
		current, err := topology.observe(ctx, b, e.Path, limit, true)
		if err != nil {
			return nil, nil, fmt.Errorf("qualify recovery at %q: %w", e.Path, err)
		}
		observed[e.Path], intended[e.Path] = current, e.Before
		if current.state.Equal(e.Before) {
			continue
		}
		transitionAbsence := current.state.Kind == record.SkillAbsent && e.Before.Kind != e.After.Kind
		if !current.state.Equal(e.After) && !transitionAbsence {
			return nil, nil, fmt.Errorf("skill member %q is neither recorded state", e.Path)
		}
		actions = append(actions, record.SkillMemberEffect{Path: e.Path, Before: current.state, After: e.Before})
	}
	// Remove newly shipped directories only when the recorded members account
	// for every descendant that would leave. An adopted extra can keep a pure
	// addition as an unmanaged container, never one that must restore a file.
	slices.SortFunc(actions, compareSkillEffectPath)
	kept := make(map[string]bool)
	for i := len(actions) - 1; i >= 0; i-- {
		e := actions[i]
		if e.Before.Kind != record.SkillDirectory || e.After.Kind == record.SkillDirectory {
			continue
		}
		dir, err := loadListing(ctx, b, e.Path, observed[e.Path], topology.listings, &topology.remaining)
		if err != nil {
			return nil, nil, err
		}
		for child := range dir.entries {
			member := path.Join(e.Path, child)
			if intended[member].Kind == record.SkillAbsent && !kept[member] {
				continue
			}
			if e.After.Kind != record.SkillAbsent {
				return nil, nil, fmt.Errorf("unmanaged entry prevents restoring a file at skill directory %q", e.Path)
			}
			kept[e.Path] = true
			break
		}
	}
	actions = slices.DeleteFunc(actions, func(e record.SkillMemberEffect) bool { return kept[e.Path] })
	for _, e := range actions {
		if e.Before.Kind == record.SkillAbsent || e.Before.Kind == e.After.Kind {
			continue
		}
		if err := b.qualifyRemoval(ctx, e.Path, observed[e.Path]); err != nil {
			return nil, nil, err
		}
	}
	if err := b.requireWritableParents(ctx, actions, topology.entries); err != nil {
		return nil, nil, err
	}
	qualified := make(map[string]mutationfs.EntryIdentity, len(topology.entries))
	for name, entry := range topology.entries {
		if entry.id != nil {
			qualified[name] = entry.id
		}
	}
	if listingWork != nil {
		*listingWork = recoveryListingWork(p.Effects, topology.listings)
	}
	return actions, qualified, nil
}

func Rollback(ctx context.Context, namespace mutationnamespace.Namespace, destination mutationnamespace.Destination, filesystem mutationfs.RootedReader, p record.SkillPlacement, active inventory.ActiveJournal) error {
	actions, qualified, err := prepareRollback(ctx, namespace, destination, filesystem, p, nil)
	if err != nil {
		return err
	}
	b := binding{namespace, destination, filesystem}
	blobs, copyBlob, err := b.openBlobs(ctx, active, p, true)
	if err != nil {
		return err
	}
	defer blobs.Close()
	return b.apply(ctx, actions, qualified, copyBlob)
}

type copySkillBlob func(string, io.Writer) error

func (b binding) openBlobs(ctx context.Context, active inventory.ActiveJournal, p record.SkillPlacement, before bool) (*inventory.SkillBlobs, copySkillBlob, error) {
	r, ok := active.Record().Skill()
	if !ok {
		return nil, nil, fmt.Errorf("skill member effects require their published journal")
	}
	wanted, err := p.Fingerprint()
	if err != nil {
		return nil, nil, err
	}
	index := -1
	for i, placement := range r.Placements() {
		if placement.Scope != p.Scope || placement.Destination != p.Destination {
			continue
		}
		if got, err := placement.Fingerprint(); err == nil && wanted == got {
			index = i
		}
		break
	}
	if index < 0 {
		return nil, nil, fmt.Errorf("published journal does not contain the exact skill member placement")
	}
	blobs, err := inventory.OpenSkillBlobs(ctx, active, b.filesystem, b.namespace.MemberTraversalBudget())
	if err != nil {
		return nil, nil, err
	}
	if err := blobs.Verify(ctx, r); err != nil {
		return nil, nil, errors.Join(err, blobs.Close())
	}
	selected := make(map[string]record.SkillBlob)
	for _, blob := range r.Blobs() {
		if blob.Placement == index && blob.Before == before {
			selected[blob.Member] = blob
		}
	}
	return blobs, func(name string, sink io.Writer) error {
		blob, ok := selected[name]
		if !ok {
			return fmt.Errorf("no published blob for skill member %q", name)
		}
		return blobs.Copy(ctx, blob, sink)
	}, nil
}

func compareSkillEffectPath(a, b record.SkillMemberEffect) int {
	if a.Path == "." && b.Path != "." {
		return -1
	}
	if b.Path == "." && a.Path != "." {
		return 1
	}
	return strings.Compare(a.Path, b.Path)
}

func (b binding) apply(ctx context.Context, effects []record.SkillMemberEffect, qualified map[string]mutationfs.EntryIdentity, copyBlob copySkillBlob) error {
	ordered := slices.Clone(effects)
	slices.SortFunc(ordered, compareSkillEffectPath)
	for i := len(ordered) - 1; i >= 0; i-- {
		e := ordered[i]
		if e.Before.Kind == record.SkillAbsent || e.Before.Kind == e.After.Kind {
			continue
		}
		if err := b.applyMember(ctx, e.Path, e.Before, absent, qualified, copyBlob); err != nil {
			return fmt.Errorf("remove skill member %q: %w", e.Path, err)
		}
		delete(qualified, e.Path)
	}
	for _, e := range ordered {
		if e.After.Kind == record.SkillAbsent {
			continue
		}
		before := e.Before
		if before.Kind != e.After.Kind {
			before = absent
		}
		if err := b.applyMember(ctx, e.Path, before, e.After, qualified, copyBlob); err != nil {
			return fmt.Errorf("publish skill member %q: %w", e.Path, err)
		}
	}
	return nil
}

func (b binding) applyMember(ctx context.Context, name string, before, after record.SkillMemberState, qualified map[string]mutationfs.EntryIdentity, copyBlob copySkillBlob) (result error) {
	capability, err := b.acquire(name)
	if err != nil {
		return err
	}
	parentID, err := commit.CaptureRootedSelectedFileParent(ctx, capability)
	if err != nil {
		return errors.Join(err, capability.Close())
	}
	if name != "." && !mutationfs.SameEntryObject(qualified[path.Dir(name)], parentID) {
		return errors.Join(fmt.Errorf("skill parent directory changed before the guarded write"), capability.Close())
	}
	current, err := b.filesystem.CaptureRootedEntryIdentity(ctx, capability)
	if before.Kind == record.SkillAbsent {
		if !errors.Is(err, fs.ErrNotExist) {
			return errors.Join(fmt.Errorf("skill member no longer has qualified absence"), err, capability.Close())
		}
		current = nil
	} else {
		if err != nil {
			return errors.Join(err, capability.Close())
		}
		id := qualified[name]
		matched := id != nil && id.Equal(current)
		if before.Kind == record.SkillDirectory && mutationfs.SameEntryObject(id, current) {
			mode, qualErr := commit.QualifyRootedSkillMember(ctx, capability, current, false)
			group, groupErr := commit.ObserveRootedSkillGroup(ctx, capability, current)
			if err := errors.Join(qualErr, groupErr); err != nil {
				return errors.Join(err, capability.Close())
			}
			matched = mode == before.Mode && group == before.Group
		}
		if !matched {
			return errors.Join(fmt.Errorf("skill member changed before the guarded write"), capability.Close())
		}
		if err := commit.RequireRootedSelectedSpelling(ctx, capability, current); err != nil {
			return errors.Join(err, capability.Close())
		}
	}
	switch after.Kind {
	case record.SkillAbsent:
		return commit.RemoveRootedSkillMember(ctx, capability, current)
	case record.SkillFile:
		return commit.WriteRootedSelectedFile(ctx, capability, after.Size, after.Digest, after.Group, func(sink io.Writer) error { return copyBlob(name, sink) }, after.Mode, current, parentID)
	case record.SkillDirectory:
		prepared, err := commit.PrepareRootedSkillDirectory(ctx, capability, after.Mode, after.Group)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, prepared.Abort(context.WithoutCancel(ctx))) }()
		publisher, ok := prepared.(interface {
			CommitWithPublishedIdentity(context.Context) (mutationfs.CommitOutcome, commit.EntryIdentity, error)
		})
		if !ok {
			return fmt.Errorf("prepared skill directory cannot supply publication evidence")
		}
		_, id, err := publisher.CommitWithPublishedIdentity(ctx)
		if err != nil {
			return err
		}
		if id.Kind() != mutationfs.EntryKindDirectory {
			return fmt.Errorf("skill directory publication has no entry witness")
		}
		qualified[name] = id
		return nil
	default:
		_ = capability.Close()
		return fmt.Errorf("invalid skill member effect")
	}
}

// RequirePublished validates the terminal host states without requiring the
// pre-write topology to still exist or reading the latest lock again.
func (p Plan) RequirePublished(ctx context.Context) error {
	if p.fingerprint == "" {
		return fmt.Errorf("skill repair plan is unavailable")
	}
	b := binding{p.options.Namespace, p.options.Destination, p.options.Filesystem}
	topology := newObservationSet()
	for _, effect := range p.placement.Effects {
		current, err := topology.observe(ctx, b, effect.Path, effect.After.Size, true)
		if err != nil {
			return err
		}
		if !current.state.Equal(effect.After) {
			return fmt.Errorf("published skill member %q differs from the terminal state", effect.Path)
		}
	}
	return nil
}
