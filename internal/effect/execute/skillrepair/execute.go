package skillrepair

import (
	"context"
	"errors"
	"fmt"
	"io"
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
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if p.Scope != destination.Scope() || p.Destination != destination.Logical().String() || p.HostPath != destination.HostPath() {
		return nil, fmt.Errorf("recorded skill placement differs from qualified destination")
	}
	prov, err := p.Provenance()
	if err != nil {
		return nil, err
	}
	if err := prov.Match(destination.RootedPath().Root()); err != nil {
		return nil, err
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
			return nil, fmt.Errorf("qualify recovery at %q: %w", e.Path, err)
		}
		observed[e.Path], intended[e.Path] = current, e.Before
		if current.state.Equal(e.Before) {
			continue
		}
		transitionAbsence := current.state.Kind == record.SkillAbsent && e.Before.Kind != e.After.Kind
		if !current.state.Equal(e.After) && !transitionAbsence {
			return nil, fmt.Errorf("skill member %q is neither recorded state", e.Path)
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
			return nil, err
		}
		for child := range dir.entries {
			member := path.Join(e.Path, child)
			if intended[member].Kind == record.SkillAbsent && !kept[member] {
				continue
			}
			if e.After.Kind != record.SkillAbsent {
				return nil, fmt.Errorf("unmanaged entry prevents restoring a file at skill directory %q", e.Path)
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
			return nil, err
		}
	}
	if err := b.requireWritableParents(ctx, actions, topology.entries); err != nil {
		return nil, err
	}
	return actions, nil
}

func Rollback(ctx context.Context, namespace mutationnamespace.Namespace, destination mutationnamespace.Destination, filesystem mutationfs.RootedReader, p record.SkillPlacement, active inventory.ActiveJournal) error {
	actions, err := PrepareRollback(ctx, namespace, destination, filesystem, p)
	if err != nil {
		return err
	}
	b := binding{namespace, destination, filesystem}
	blobs, copyBlob, err := b.openBlobs(ctx, active, p, true)
	if err != nil {
		return err
	}
	defer blobs.Close()
	return b.apply(ctx, actions, nil, copyBlob)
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
	observations := newObservationSet()
	current, err := observations.observe(ctx, b, name, before.Size, true)
	if err != nil {
		return err
	}
	if !current.state.Equal(before) {
		return fmt.Errorf("skill member changed before the guarded write")
	}
	if before.Kind != record.SkillAbsent {
		if id := qualified[name]; id != nil && !mutationfs.SameEntryObject(id, current.id) {
			return fmt.Errorf("skill member object changed before the guarded write")
		}
	}
	if name != "." {
		for parent := path.Dir(name); ; parent = path.Dir(parent) {
			if id := qualified[parent]; id != nil && id.Kind() == mutationfs.EntryKindDirectory && !mutationfs.SameEntryObject(id, observations.entries[parent].id) {
				return fmt.Errorf("skill parent directory %q changed before the guarded write", parent)
			}
			if parent == "." {
				break
			}
		}
	}
	capability, err := b.acquire(name)
	if err != nil {
		return err
	}
	switch after.Kind {
	case record.SkillAbsent:
		return commit.RemoveRootedSkillMember(ctx, capability, current.id)
	case record.SkillFile:
		return commit.WriteRootedSkillFile(ctx, capability, after.Size, after.Digest, after.Group, func(sink io.Writer) error { return copyBlob(name, sink) }, after.Mode, current.id)
	case record.SkillDirectory:
		prepared, err := commit.PrepareRootedSkillDirectory(ctx, capability, after.Mode, after.Group)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, prepared.Abort(context.WithoutCancel(ctx))) }()
		return prepared.Commit(ctx)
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
