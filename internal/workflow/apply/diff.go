package apply

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	outputmodel "github.com/isty2e/daem/internal/output"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/supply/artifact"
	artifactaccess "github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

const (
	// MaximumDryRunDiffInputBytes bounds the retained current and desired bytes
	// for one managed-file diff.
	MaximumDryRunDiffInputBytes     int64 = 4 << 20
	maximumDryRunDiffOperationBytes int64 = 16 << 20
)

// DryRunDiffOmissionReason identifies why one planned file has no retained
// inline-diff payload.
type DryRunDiffOmissionReason string

const (
	DryRunDiffOmittedInputLimit     DryRunDiffOmissionReason = "input_limit_exceeded"
	DryRunDiffOmittedOperationLimit DryRunDiffOmissionReason = "operation_limit_exceeded"
)

type DryRunDiff struct {
	EntityID       entity.ID
	Targets        []target.Target
	Scope          target.Scope
	Destination    string
	CurrentLabel   string
	CurrentContent []byte
	DesiredLabel   string
	DesiredContent []byte
	OmissionReason DryRunDiffOmissionReason
}

// DryRunDiffCollection is the bounded collection result for one optional dry-run
// diff request. UninspectedManagedPathCount records canonical decisions that
// were not visited after the operation item budget was exhausted.
type DryRunDiffCollection struct {
	Diffs                       []DryRunDiff
	UninspectedManagedPathCount int
}

func buildDryRunDiffs(
	ctx context.Context,
	paths daempaths.Paths,
	requests readiness.CopyPreviews,
	physicalBudget rootedpath.PhysicalTraversalBudget,
) (result DryRunDiffCollection, resultErr error) {
	if err := ctx.Err(); err != nil {
		return DryRunDiffCollection{}, err
	}
	diffs := make([]DryRunDiff, 0, len(requests.Files))
	result = DryRunDiffCollection{
		Diffs:                       diffs,
		UninspectedManagedPathCount: requests.Uninspected,
	}
	var projectRoot *rootedpath.CapturedRoot
	if managedFileDiffNeedsProjectRoot(requests.Files) {
		capturedRoot, captureErr := rootedpath.CaptureRoot(paths.ManifestRoot)
		if captureErr != nil {
			return DryRunDiffCollection{}, fmt.Errorf("capture diff project root: %w", captureErr)
		}
		projectRoot = capturedRoot
		defer func() {
			resultErr = errors.Join(resultErr, projectRoot.Close())
		}()
	}
	resolver := destinationResolver(paths).ForBudget(physicalBudget).Resolve
	budget := dryRunDiffCollectionBudget{remainingBytes: maximumDryRunDiffOperationBytes}

	for _, req := range requests.Files {
		decision := req.Decision
		if err := ctx.Err(); err != nil {
			return DryRunDiffCollection{}, err
		}
		consumers := decision.ConsumerTargets()
		if len(consumers) == 0 {
			return DryRunDiffCollection{}, fmt.Errorf("managed file diff subject %q has no selected consumer", decision.Subject())
		}

		diff := DryRunDiff{
			EntityID:     req.Entity,
			Targets:      append([]target.Target(nil), consumers...),
			Scope:        decision.Scope(),
			Destination:  decision.Destination().String(),
			CurrentLabel: "/dev/null",
			DesiredLabel: "desired/" + decision.Destination().String(),
		}
		if budget.remainingBytes == 0 {
			diff.OmissionReason = DryRunDiffOmittedOperationLimit
			diffs = append(diffs, diff)
			continue
		}

		currentContent := []byte(nil)
		if req.ReadCurrent {
			currentLimit := min(MaximumDryRunDiffInputBytes, budget.remainingBytes)
			var omitted bool
			var readErr error
			if req.Native != nil {
				currentContent, omitted, readErr = readNativeWholeFileForDiff(ctx, *req.Native, decision.LiveHash(), currentLimit, physicalBudget)
			} else {
				currentContent, omitted, readErr = readManagedFileForDiff(
					ctx,
					projectRoot,
					decision.Scope(),
					decision.Destination(),
					decision.LiveHash(),
					resolver,
					currentLimit,
				)
			}
			if readErr != nil {
				return DryRunDiffCollection{}, fmt.Errorf("read current destination %q: %w", decision.Destination(), readErr)
			}
			if omitted {
				budget.consume(currentLimit)
				diff.OmissionReason = dryRunDiffLimitReason(
					currentLimit,
					MaximumDryRunDiffInputBytes,
				)
				diffs = append(diffs, diff)
				continue
			}
			diff.CurrentLabel = "current/" + decision.Destination().String()
			budget.consume(int64(len(currentContent)))
		}

		pairRemaining := MaximumDryRunDiffInputBytes - int64(len(currentContent))
		if budget.remainingBytes == 0 {
			diff.OmissionReason = DryRunDiffOmittedOperationLimit
			diffs = append(diffs, diff)
			continue
		}
		if pairRemaining == 0 {
			diff.OmissionReason = DryRunDiffOmittedInputLimit
			diffs = append(diffs, diff)
			continue
		}
		desiredLimit := min(pairRemaining, budget.remainingBytes)
		desiredContent, omitted, err := readDesiredFileForDiff(ctx, req.Desired, desiredLimit)
		if err != nil {
			return DryRunDiffCollection{}, fmt.Errorf("read desired destination %q: %w", decision.Destination(), err)
		}
		if omitted {
			budget.consume(desiredLimit)
			diff.OmissionReason = dryRunDiffLimitReason(desiredLimit, pairRemaining)
			diffs = append(diffs, diff)
			continue
		}
		budget.consume(int64(len(desiredContent)))
		diff.CurrentContent = currentContent
		diff.DesiredContent = desiredContent
		diffs = append(diffs, diff)
	}

	result.Diffs = diffs
	return result, nil
}

func readNativeWholeFileForDiff(ctx context.Context, native readiness.NativeComparison, expectedHash artifact.ContentHash, maximumBytes int64, budget rootedpath.PhysicalTraversalBudget) (content []byte, omitted bool, resultErr error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	path, err := rootedpath.ResolveReferentPathBounded(native.Path, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		return nil, false, err
	}
	observed, err := mutation.ObserveDirectoryEntryAuthorityBounded(path, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil || !observed.Equal(native.Entry) {
		return nil, false, errors.Join(fmt.Errorf("native whole-file diff namespace changed after planning"), err)
	}
	root, bound, err := rootedpath.CaptureDestinationBounded(path, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		return nil, false, err
	}
	defer func() { resultErr = errors.Join(resultErr, root.Close()) }()
	return readBoundFileForDiff(ctx, root, bound, expectedHash, maximumBytes)
}

func readManagedFileForDiff(
	ctx context.Context,
	projectRoot *rootedpath.CapturedRoot,
	scope target.Scope,
	destination outputmodel.Destination,
	expectedHash artifact.ContentHash,
	resolver func(outputmodel.Destination) (string, error),
	maximumBytes int64,
) (content []byte, omitted bool, resultErr error) {
	if maximumBytes <= 0 {
		return nil, true, nil
	}
	var root *rootedpath.CapturedRoot
	var bound rootedpath.Destination
	var err error
	switch scope {
	case target.ScopeProject:
		if projectRoot == nil {
			return nil, false, fmt.Errorf("project root authority is required")
		}
		authority, authorityErr := projectRoot.Authority()
		if authorityErr != nil {
			return nil, false, authorityErr
		}
		relative, relativeErr := rootedpath.NewRelativeDestination(destination.RelativePath())
		if relativeErr != nil {
			return nil, false, relativeErr
		}
		bound, err = authority.Bind(relative)
		root = projectRoot
	case target.ScopeGlobal:
		hostPath, resolveErr := resolver(destination)
		if resolveErr != nil {
			return nil, false, resolveErr
		}
		root, bound, err = rootedpath.CaptureDestination(hostPath)
		if err == nil {
			defer func() {
				resultErr = errors.Join(resultErr, root.Close())
			}()
		}
	default:
		return nil, false, fmt.Errorf("unsupported scope %q", scope)
	}
	if err != nil {
		return nil, false, err
	}
	return readBoundFileForDiff(ctx, root, bound, expectedHash, maximumBytes)
}

func readBoundFileForDiff(ctx context.Context, root *rootedpath.CapturedRoot, bound rootedpath.Destination, expectedHash artifact.ContentHash, maximumBytes int64) (content []byte, omitted bool, resultErr error) {
	capability, err := root.Acquire(bound)
	if err != nil {
		return nil, false, err
	}
	defer func() {
		resultErr = errors.Join(resultErr, capability.Close())
	}()
	content, _, _, err = storagecommit.ReadRootedRegularFileUpTo(
		ctx,
		capability,
		maximumBytes,
	)
	if err != nil {
		if errors.Is(err, storagecommit.ErrRegularFileReadLimitExceeded) {
			return nil, true, nil
		}
		return nil, false, err
	}
	if !expectedHash.MatchesFile(content) {
		return nil, false, fmt.Errorf("content changed after planning")
	}
	return content, false, nil
}

func readDesiredFileForDiff(ctx context.Context, desired readiness.DesiredFile, maximumBytes int64) ([]byte, bool, error) {
	data, err := desired.Read(ctx, maximumBytes)
	if err != nil {
		var limitErr *artifactaccess.LimitError
		if errors.As(err, &limitErr) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return data, false, nil
}

type dryRunDiffCollectionBudget struct {
	remainingBytes int64
}

func (budget *dryRunDiffCollectionBudget) consume(bytes int64) {
	budget.remainingBytes -= bytes
}

func dryRunDiffLimitReason(
	admittedBytes int64,
	perDiffRemaining int64,
) DryRunDiffOmissionReason {
	if admittedBytes < perDiffRemaining {
		return DryRunDiffOmittedOperationLimit
	}
	return DryRunDiffOmittedInputLimit
}

func managedFileDiffNeedsProjectRoot(files []readiness.CopyPreview) bool {
	for _, req := range files {
		if req.ReadCurrent && req.Native == nil && req.Decision.Scope() == target.ScopeProject {
			return true
		}
	}
	return false
}
