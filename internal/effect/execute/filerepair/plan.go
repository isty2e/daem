// Package filerepair selects a single already-managed instruction or hook
// asset file. Lease, ownership/protection, selection and consent remain with
// the calling workflow; no other file or ancestor is published by this adapter.
package filerepair

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type Options struct {
	Namespace   mutationnamespace.Namespace
	Destination mutationnamespace.Destination
	Installed   durable.ManagedPathState
	Source      access.View
	Desired     artifact.ExactIdentity
	OutputHash  artifact.ContentHash
	Executable  bool
	Filesystem  mutationfs.RootedReader
}

type Plan struct {
	options     Options
	placement   record.SelectedFilePlacement
	fingerprint string
	identity    mutationfs.EntryIdentity
}

func (p Plan) Fingerprint() string { return p.fingerprint }
func (p Plan) Placement() record.SelectedFilePlacement {
	out := p.placement
	out.Consumers = slices.Clone(out.Consumers)
	return out
}
func (p Plan) InstalledHash() artifact.ContentHash { return p.placement.DesiredInstalled }

func Prepare(ctx context.Context, options Options) (Plan, error) {
	if ctx == nil || options.Filesystem == nil || !options.Destination.IsRooted() {
		return Plan{}, fmt.Errorf("selected file repair requires a rooted managed placement")
	}
	state := options.Installed
	if state.ContentKind() != realization.PathProjectionFile || state.TreeMembers().Known() {
		return Plan{}, fmt.Errorf("selected file requires an installed file baseline")
	}
	if options.Destination.Scope() != state.Scope() || options.Destination.Logical() != state.Destination() {
		return Plan{}, fmt.Errorf("selected file repair cannot move a managed placement")
	}
	id, ok := topologyprojection.EntityID(state.Subject())
	if !ok || id.Kind() != entity.KindInstructions && id.Kind() != entity.KindHookAsset {
		return Plan{}, fmt.Errorf("selected file requires an owned instruction or hook asset")
	}
	after, hash, err := sourceImage(ctx, options.Source, options.Desired, options.OutputHash, options.Executable)
	if err != nil {
		return Plan{}, err
	}
	var desiredMode fs.FileMode
	if id.Kind() == entity.KindHookAsset {
		desiredMode = after.Mode
	}
	b := binding{options.Namespace, options.Destination, options.Filesystem}
	before, err := b.observe(ctx, artifact.MaximumInstalledTreeBytes)
	if err != nil {
		return Plan{}, err
	}
	if before.image.Present {
		after.Group = before.image.Group
		if id.Kind() == entity.KindInstructions {
			after.Mode = before.image.Mode
		}
	}
	if after != before.image {
		group, err := b.writableGroup(ctx)
		if err != nil {
			return Plan{}, err
		}
		if before.image.Present && group != before.image.Group {
			return Plan{}, fmt.Errorf("selected file replacement cannot preserve its group")
		}
		after.Group = group
	}
	provenance, err := options.Destination.RootedPath().Root().Provenance()
	if err != nil {
		return Plan{}, err
	}
	parent, _, err := b.observeParent(ctx)
	if err != nil {
		return Plan{}, err
	}
	placement := record.SelectedFilePlacement{SubjectKey: id.String(), Projection: state.Subject().Namespace(), Scope: state.Scope(), Destination: state.Destination().String(), Consumers: state.ConsumerTargets(), HostPath: options.Destination.HostPath(), RootPath: provenance.PhysicalRoot(), RootObject: provenance.ObjectFingerprint(), RootMount: provenance.MountFingerprint(), ParentObject: parent.ObjectFingerprint(), ParentMount: parent.MountFingerprint(), InstalledBaseline: state.ContentHash(), InstalledMode: state.FileMode(), DesiredSource: options.OutputHash, DesiredInstalled: hash, Permissions: state.PermissionPolicy(), DesiredMode: desiredMode, Before: before.image, After: after}
	p := Plan{options: options, placement: placement, identity: before.identity}
	p.fingerprint, err = p.signature(placement)
	return p, err
}

// ApprovalFingerprint binds the entry identity and the change, not ordinary
// instruction permissions which the writer preserves from the fresh file.
func (p Plan) ApprovalFingerprint() (string, error) {
	placement := p.Placement()
	if id, _ := entity.Parse(placement.SubjectKey); id.Kind() == entity.KindInstructions && placement.Before.Present {
		placement.Before.Mode, placement.After.Mode = 0, 0
	}
	return p.signature(placement)
}

func (p Plan) signature(placement record.SelectedFilePlacement) (string, error) {
	wire, err := placement.Fingerprint()
	if err != nil {
		return "", err
	}
	object := ""
	if p.identity != nil {
		witness, ok := p.identity.(interface{ ObjectFingerprint() (string, error) })
		if !ok {
			return "", fmt.Errorf("selected file object evidence is unavailable")
		}
		object, err = witness.ObjectFingerprint()
		if err != nil {
			return "", err
		}
	}
	approved, err := json.Marshal(struct {
		Placement string
		Object    string
		Source    artifact.SourceID
		Ref       artifact.ResolvedRef
	}{wire, object, p.options.Desired.SourceID(), p.options.Desired.ResolvedRef()})
	if err != nil {
		return "", err
	}
	return record.Fingerprint(approved), nil
}

// StageBlobs checks the exact approved placement before copying actual displaced
// bytes and locked desired bytes into an unpublished selected journal.
func (p Plan) StageBlobs(ctx context.Context, placement record.SelectedFilePlacement, blobs []record.SelectedFileBlob, writer mutationfs.RootedTreeWriter) error {
	if err := p.requirePlacement(placement); err != nil {
		return err
	}
	for _, blob := range blobs {
		if !blob.Before {
			if err := copyFileSource(ctx, p.options.Source, p.options.Desired, fileSink{open: func(_ fs.FileMode, size int64) (sink io.WriteCloser, err error) {
				if size != blob.Image.Size {
					return nil, fmt.Errorf("locked selected file changed size")
				}
				return stageImage(writer, blob)
			}}); err != nil {
				return err
			}
			continue
		}
		capability, err := p.options.Namespace.Acquire(p.options.Destination)
		if err != nil {
			return err
		}
		sink, err := stageImage(writer, blob)
		if err != nil {
			return errors.Join(err, capability.Close())
		}
		mode, id, err := commit.CopyRootedSkillFile(ctx, capability, blob.Image.Size, sink)
		if err == nil && (mode != blob.Image.Mode || p.identity == nil || !p.identity.Equal(id)) {
			err = fmt.Errorf("displaced file changed before capture")
		}
		if err := errors.Join(err, sink.close(err), capability.Close()); err != nil {
			return err
		}
	}
	return nil
}

func (p Plan) requirePlacement(placement record.SelectedFilePlacement) error {
	want, err := p.placement.Fingerprint()
	if err != nil {
		return err
	}
	got, err := placement.Fingerprint()
	if err != nil {
		return err
	}
	if p.fingerprint == "" || want != got {
		return fmt.Errorf("journal does not contain the exact selected file placement")
	}
	return nil
}
