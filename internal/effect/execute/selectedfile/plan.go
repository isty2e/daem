// Package selectedfile qualifies a managed instruction or hook asset for journal capture.
package selectedfile

import (
	"context"
	"fmt"
	"io/fs"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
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
	options   Options
	placement record.SelectedFilePlacement
	identity  mutationfs.EntryIdentity
}

func (p Plan) Placement() record.SelectedFilePlacement {
	out := p.placement
	out.Consumers = slices.Clone(out.Consumers)
	return out
}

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
	before, err := b.observe(ctx, artifact.MaximumInstalledTreeBytes, nil)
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
	parent, err := b.observeParent(ctx)
	if err != nil {
		return Plan{}, err
	}
	placement := record.SelectedFilePlacement{
		SubjectKey: id.String(), Projection: state.Subject().Namespace(), Scope: state.Scope(),
		Destination: state.Destination().String(), Consumers: state.ConsumerTargets(), HostPath: options.Destination.HostPath(),
		RootPath: provenance.PhysicalRoot(), RootObject: provenance.ObjectFingerprint(), RootMount: provenance.MountFingerprint(),
		ParentObject: parent.ObjectFingerprint(), ParentMount: parent.MountFingerprint(),
		InstalledBaseline: state.ContentHash(), InstalledMode: state.FileMode(), DesiredSource: options.OutputHash, DesiredInstalled: hash,
		Permissions: state.PermissionPolicy(), DesiredMode: desiredMode, Before: before.image, After: after,
	}
	if err := placement.Validate(); err != nil {
		return Plan{}, err
	}
	return Plan{options: options, placement: placement, identity: before.identity}, nil
}
