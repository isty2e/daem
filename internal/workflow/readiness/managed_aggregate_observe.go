package readiness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/isty2e/daem/internal/assurance/observe"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/filesnapshot"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

func observeAggregatePrecondition(
	ctx context.Context,
	resolver liveobserve.DestinationResolver,
	precondition aggregate.OperationPrecondition,
) (bool, error) {
	document := precondition.DocumentAddress()
	logical := document.AggregateRoot()
	if err := liveobserve.ValidateAggregateReadPreconditions(ctx, logical, resolver); err != nil {
		return false, err
	}
	physical, err := resolver(logical)
	if err != nil {
		return false, fmt.Errorf("resolve aggregate operation precondition %q: %w", logical, err)
	}
	_, err = os.Lstat(physical)
	switch {
	case err == nil:
		return precondition.Kind() != aggregate.OperationPreconditionDocumentAbsent, nil
	case errors.Is(err, os.ErrNotExist):
		return precondition.Kind() == aggregate.OperationPreconditionDocumentAbsent, nil
	default:
		return false, fmt.Errorf("inspect aggregate operation precondition %q: %w", logical, err)
	}
}

func (observations *aggregateDocumentObservations) readCodexAggregateDocument(
	ctx context.Context,
	path string,
	maximumBytes int64,
	budget rootedpath.PhysicalTraversalBudget,
) (configRead, error) {
	if err := ctx.Err(); err != nil {
		return configRead{}, err
	}
	physical := path
	read, retained := observations.codexReads[path]
	if !retained && budget != nil {
		// Resolve only the parent: the regular-file reader must still reject
		// a symlink in place of the document itself.
		parent, err := rootedpath.ResolveFutureReferentPathBounded(filepath.Dir(path), physicalwork.MaximumPhysicalPathDepth, budget)
		if err != nil {
			return configRead{}, err
		}
		physical = filepath.Join(parent, filepath.Base(path))
		read, retained = observations.codexReads[physical]
	}
	if !retained {
		var err error
		read.document, read.mode, err = readAggregateDocument(ctx, physical, maximumBytes)
		if err != nil {
			if reason, local := ordinaryDocumentUnavailable(err); local && ctx.Err() == nil {
				read = configRead{unavailable: reason}
			} else {
				return configRead{}, err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return configRead{}, err
	}
	if maximumBytes <= 0 || read.document.ContentSize() > maximumBytes {
		return configRead{}, filesnapshot.ErrLimitExceeded
	}
	observations.codexReads[physical] = read
	observations.codexReads[path] = read
	return read, nil
}

// An open error here follows inspection of the final entry by filesnapshot.
func ordinaryDocumentUnavailable(err error) (observe.DocumentReadUnavailable, bool) {
	if errors.Is(err, filesnapshot.ErrNotRegular) {
		return observe.DocumentReadWrongType, true
	}
	if errors.Is(err, filesnapshot.ErrOpenPermission) {
		return observe.DocumentReadPermission, true
	}
	return "", false
}

func readAggregateDocument(
	ctx context.Context,
	path string,
	maximumBytes int64,
) (aggregate.Document, os.FileMode, error) {
	snapshot, exists, err := filesnapshot.ReadRegularFileSnapshotContext(ctx, path, maximumBytes)
	if !exists && err == nil {
		return aggregate.AbsentDocument(), 0, nil
	}

	if err != nil {
		return aggregate.Document{}, 0, err
	}
	return aggregate.ExistingDocument(snapshot.Content()), snapshot.Mode(), nil
}
