package managementrelease

import (
	"context"
	"errors"

	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
)

// InspectPublished classifies one selected active release without changing its
// files, registry entries or retirement evidence. Execution qualifies it again.
func InspectPublished(ctx context.Context, source journalinventory.ActiveJournal, paths Paths, options InspectionOptions) (_ recoveryoperation.ManagementReleaseInspection, resultErr error) {
	var inspected recoveryoperation.ManagementReleaseInspection
	operation, err := observeOperation(ctx, source, paths, options)
	if err != nil {
		return inspected, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.close()) }()
	return operation.inspectStateRelease(ctx)
}
