package readiness

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/isty2e/daem/internal/assurance/observe"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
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

// An open error here follows inspection of the final entry by filesnapshot.
func ordinaryDocumentUnavailable(err error) (observe.DocumentReadUnavailable, bool) {
	if errors.Is(err, filesnapshot.ErrNotRegular) {
		return observe.DocumentReadWrongType, true
	}
	var pathError *os.PathError
	if errors.As(err, &pathError) && pathError.Op == "open" && errors.Is(pathError, os.ErrPermission) {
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
