package managementrelease

import (
	"context"
	"errors"
	"fmt"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	outputstore "github.com/isty2e/daem/internal/output/ownership/store"
)

type registries struct {
	roots        []*rootedpath.CapturedRoot
	outputStore  outputstore.Store
	carrierStore carrierclaim.OwnReleaseStore
	outputs      *journalrecord.ReleaseOutputs
	carriers     *journalrecord.ReleaseCarriers
}

func (operation *operation) bindRegistries() (_ registries, resultErr error) {
	bound := registries{}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, bound.close())
		}
	}()
	work, depth := operation.options.Work, physicalwork.MaximumPhysicalPathDepth
	if outputs, present := operation.release.Outputs(); present {
		root, destination, err := rootedpath.CaptureDestinationBounded(operation.paths.OutputRegistry, depth, work)
		if err != nil {
			return registries{}, err
		}
		bound.roots = append(bound.roots, root)
		bound.outputStore, err = outputstore.NewRooted(root, destination, depth, work)
		if err != nil {
			return registries{}, err
		}
		bound.outputs = &outputs
	}
	if carriers, present := operation.release.Carriers(); present {
		root, destination, err := rootedpath.CaptureDestinationBounded(operation.paths.CarrierRegistry, depth, work)
		if err != nil {
			return registries{}, err
		}
		bound.roots = append(bound.roots, root)
		bound.carrierStore, err = carrierclaim.BindOwnReleaseStore(root, destination, carriers.Registry, work)
		if err != nil {
			return registries{}, err
		}
		bound.carriers = &carriers
	}
	return bound, nil
}

func (stores registries) close() (err error) {
	for _, root := range stores.roots {
		err = errors.Join(err, root.Close())
	}
	return err
}

func (stores registries) requireBefore(ctx context.Context) error {
	return stores.qualify(ctx, false, false)
}

func (stores registries) qualify(ctx context.Context, afterCommit, requireSettled bool) error {
	if stores.outputs != nil {
		registry, err := stores.outputStore.LoadOwnOutputReleaseRegistry(ctx, stores.outputs.Registry)
		if err != nil {
			return err
		}
		if afterCommit {
			_, needsRelease, matchErr := stores.outputs.Selected.ApplyAfterCommit(registry)
			err = requireSettledMatch(requireSettled, needsRelease, matchErr)
		} else {
			err = stores.outputs.Selected.RequireBefore(registry)
		}
		if err != nil {
			return err
		}
	}
	if stores.carriers != nil {
		registry, err := stores.carrierStore.LoadRecorded(ctx)
		if err != nil {
			return err
		}
		if afterCommit {
			_, needsRelease, matchErr := stores.carriers.Selected.ApplyAfterCommit(registry)
			err = requireSettledMatch(requireSettled, needsRelease, matchErr)
		} else {
			err = stores.carriers.Selected.RequireBefore(registry)
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func requireSettledMatch(requireSettled, needsRelease bool, err error) error {
	if err != nil {
		return err
	}
	if requireSettled && needsRelease {
		return fmt.Errorf("retiring management release still has selected registry facts")
	}
	return nil
}

// Qualify both selected stores before the first write. They are not an
// atomic pair: the active journal permits an idempotent retry between them.
func (stores registries) convergeAfterCommit(ctx context.Context) error {
	if err := stores.qualify(ctx, true, false); err != nil {
		return err
	}
	if stores.outputs != nil {
		if _, err := stores.outputStore.ConvergeOwnOutputReleaseAfterCommit(ctx, stores.outputs.Registry, stores.outputs.Selected); err != nil {
			return err
		}
	}
	if stores.carriers != nil {
		if _, err := stores.carrierStore.ConvergeAfterCommit(ctx, stores.carriers.Selected); err != nil {
			return err
		}
	}
	return ctx.Err()
}
