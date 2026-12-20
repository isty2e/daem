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
	"github.com/isty2e/daem/internal/realization/profile/configuration"
)

func observeAggregatePrecondition(
	ctx context.Context,
	resolver liveobserve.DestinationResolver,
	precondition aggregate.OperationPrecondition,
) (bool, error) {
	document := precondition.DocumentAddress()
	logical := document.AggregateRoot()
	if err := liveobserve.ValidateAggregateReadPreconditions(ctx, logical, resolver, nil); err != nil {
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

func (observations *aggregateDocumentObservations) readOrdinary(ctx context.Context, request documentReads, address aggregate.DocumentAddress, path string, limit int64) (configRead, error) {
	requirements := request.purpose.Requirements(address)
	var read configRead
	var err error
	if requirements.ShareImage {
		read, err = observations.readSharedImage(ctx, path, limit, request.budget, nil)
	} else {
		read, err = readAggregateDocument(ctx, path, limit)
	}
	// Only an independently qualified prerequisite may follow this link.
	// Do not cache a link as a failed read of its referent.
	if err == filesnapshot.ErrSymlink && request.purpose == configuration.InspectOutputs {
		return configRead{unavailable: observe.DocumentReadWrongType}, nil
	}
	if err != nil {
		return configRead{}, err
	}
	if read.unavailable != "" && !requirements.LocalFailure &&
		!(requirements.ReportOpenDenial && read.unavailable == observe.DocumentReadPermission) {
		return configRead{}, read.unavailable
	}
	return read, nil
}

func (observations *aggregateDocumentObservations) readSharedImage(
	ctx context.Context,
	path string,
	maximumBytes int64,
	budget rootedpath.PhysicalTraversalBudget,
	nativeReads map[string]configRead,
) (configRead, error) {
	if err := ctx.Err(); err != nil {
		return configRead{}, err
	}
	if read, retained := nativeReads[path]; retained {
		return read, nil
	}
	physical := path
	read, retained := observations.sharedReads[path]
	if !retained && budget != nil {
		// Resolve only the parent: the regular-file reader must still reject
		// a symlink in place of the document itself.
		parent, err := rootedpath.ResolveFutureReferentPathBounded(filepath.Dir(path), physicalwork.MaximumPhysicalPathDepth, budget)
		if err != nil {
			return configRead{}, err
		}
		physical = filepath.Join(parent, filepath.Base(path))
		if read, retained := nativeReads[physical]; retained {
			return read, nil
		}
		read, retained = observations.sharedReads[physical]
	}
	if !retained {
		var err error
		read, err = readAggregateDocument(ctx, physical, maximumBytes)
		if err != nil {
			return configRead{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return configRead{}, err
	}
	if maximumBytes <= 0 || read.document.ContentSize() > maximumBytes {
		return configRead{}, filesnapshot.ErrLimitExceeded
	}
	observations.sharedReads[physical] = read
	observations.sharedReads[path] = read
	return read, nil
}

func (observations *aggregateDocumentObservations) codexHookConfigReader(
	budget rootedpath.PhysicalTraversalBudget,
	native []nativeAssessmentSources,
) func(context.Context, string, int64) ([]byte, bool, error) {
	var nativeReads map[string]configRead
	return func(ctx context.Context, path string, maximumBytes int64) ([]byte, bool, error) {
		if nativeReads == nil {
			var err error
			nativeReads, err = nativeConfigReads(native)
			if err != nil {
				return nil, false, err
			}
		}
		read, err := observations.readSharedImage(ctx, path, maximumBytes, budget, nativeReads)
		if err == filesnapshot.ErrSymlink {
			// Only this read-only prerequisite follows a final symlink.
			return liveobserve.ReadCodexInlineConfigReferent(ctx, path, maximumBytes)
		}
		if err != nil {
			return nil, false, err
		}
		return read.contents(maximumBytes)
	}
}

func readAggregateDocument(
	ctx context.Context,
	path string,
	maximumBytes int64,
) (configRead, error) {
	snapshot, exists, err := filesnapshot.ReadRegularFileSnapshotContext(ctx, path, maximumBytes)
	if canceled := ctx.Err(); canceled != nil {
		return configRead{}, canceled
	}
	if err != nil {
		if reason := liveobserve.ConfigurationReadUnavailable(err); reason != "" {
			return configRead{unavailable: reason}, nil
		}
		return configRead{}, err
	}
	if !exists {
		return configRead{document: aggregate.AbsentDocument()}, nil
	}
	return configRead{document: aggregate.ExistingDocument(snapshot.Content()), mode: snapshot.Mode()}, nil
}
