package hostmutation

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"

	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/supply/artifact"
)

func (operation *Operation) VerifyAggregatePreconditions(
	ctx context.Context,
	preconditions []aggregate.OperationPrecondition,
) error {
	for _, precondition := range preconditions {
		document := precondition.DocumentAddress()
		destination, err := operation.destinations.Resolve(
			document.Scope(),
			document.AggregateRoot(),
		)
		if err != nil {
			return err
		}
		exists, err := operation.entryExists(ctx, destination)
		if err != nil {
			return fmt.Errorf(
				"inspect aggregate operation precondition %q: %w",
				document.AggregateRoot(),
				err,
			)
		}
		satisfied := precondition.Kind() != aggregate.OperationPreconditionDocumentAbsent || !exists
		if !satisfied {
			return fmt.Errorf("%s", precondition.UnsatisfiedDetail())
		}
	}
	return nil
}

func (operation *Operation) CommitAggregate(
	ctx context.Context,
	destination mutationnamespace.Destination,
	effect effectpreparation.AggregateEffect,
	codecs aggregate.CodecCatalog,
) error {
	if !destination.IsRooted() {
		return fmt.Errorf("aggregate mutation destination is invalid")
	}
	capability, err := operation.destinations.Acquire(destination)
	if err != nil {
		return err
	}
	codec, ok := codecs.Lookup(effect.CodecContractID())
	if !ok {
		_ = capability.Close()
		return fmt.Errorf("aggregate codec %q is not admitted", effect.CodecContractID())
	}
	content, mode, identity, readErr := operation.filesystem.ReadRootedRegularFileUpTo(
		ctx,
		capability,
		codec.MaximumDocumentBytes(),
	)
	exists := readErr == nil
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		_ = capability.Close()
		return readErr
	}
	current := aggregate.AbsentDocument()
	if exists {
		current = aggregate.ExistingDocument(content)
	}
	candidate, err := validateAndRenderAggregate(effect, current, codec)
	if err != nil {
		_ = capability.Close()
		return err
	}
	err = operation.commitRootedAggregateCandidate(
		ctx,
		destination,
		capability,
		identity,
		current,
		current.ModeForWrite(mode),
		candidate,
	)
	if err != nil {
		return err
	}
	if err := operation.verifyAggregatePostcondition(ctx, destination, effect, candidate, codecs); err != nil {
		return mutationfs.MarkEffectIndeterminate(err)
	}
	return nil
}

func (operation *Operation) commitRootedAggregateCandidate(
	ctx context.Context,
	destination mutationnamespace.Destination,
	capability rootedpath.CommitCapability,
	identity mutationfs.EntryIdentity,
	current aggregate.Document,
	writeMode os.FileMode,
	candidate aggregate.Document,
) error {
	switch {
	case !candidate.Exists() && !current.Exists():
		if err := capability.Close(); err != nil {
			return err
		}
		return nil
	case !candidate.Exists():
		_, err := operation.removals.RemoveRootedEntry(ctx, destination, capability, identity, artifact.InstalledFileHash(current.Content()))
		return err
	case !current.Exists():
		return operation.filesystem.CreateRootedFile(
			ctx,
			capability,
			candidate.Content(),
			writeMode,
		)
	default:
		return operation.filesystem.ReplaceRootedFile(
			ctx,
			capability,
			candidate.Content(),
			writeMode,
			identity,
		)
	}
}

func validateAndRenderAggregate(
	effect effectpreparation.AggregateEffect,
	current aggregate.Document,
	codec aggregate.Codec,
) (aggregate.Document, error) {
	if err := validateAggregateBefore(effect, current, codec); err != nil {
		return aggregate.Document{}, err
	}
	rendered, failure := effect.CodecPlan().Composition().Render(codec, current)
	if failure != nil {
		return aggregate.Document{}, failure
	}
	if !rendered.Document().Equal(effect.Rendered().Document()) || !rendered.Expected().Equal(effect.Rendered().Expected()) {
		return aggregate.Document{}, fmt.Errorf("aggregate codec candidate changed after planning")
	}
	return rendered.Document(), nil
}

func validateAggregateBefore(
	effect effectpreparation.AggregateEffect,
	current aggregate.Document,
	codec aggregate.Codec,
) error {
	if !current.Equal(effect.BeforeDocument()) {
		return fmt.Errorf("aggregate document changed after planning")
	}
	selection, err := effect.BeforeSnapshot().Selection()
	if err != nil {
		return err
	}
	snapshot, failure := codec.Read(current, selection)
	if failure != nil {
		return failure
	}
	if !snapshot.Equal(effect.BeforeSnapshot()) {
		return fmt.Errorf("aggregate selected projection changed after planning")
	}
	return nil
}

func (operation *Operation) VerifyAggregateBefore(
	ctx context.Context,
	destination mutationnamespace.Destination,
	effect effectpreparation.AggregateEffect,
	codecs aggregate.CodecCatalog,
) error {
	codec, ok := codecs.Lookup(effect.CodecContractID())
	if !ok {
		return fmt.Errorf("aggregate codec %q is not admitted", effect.CodecContractID())
	}
	current, _, err := operation.ReadDocument(
		ctx,
		destination,
		codec.MaximumDocumentBytes(),
	)
	if err != nil {
		return err
	}
	return validateAggregateBefore(effect, current, codec)
}

func (operation *Operation) verifyAggregatePostcondition(
	ctx context.Context,
	destination mutationnamespace.Destination,
	effect effectpreparation.AggregateEffect,
	expectedDocument aggregate.Document,
	codecs aggregate.CodecCatalog,
) error {
	codec, ok := codecs.Lookup(effect.CodecContractID())
	if !ok {
		return fmt.Errorf("aggregate codec %q is not admitted", effect.CodecContractID())
	}
	current, _, err := operation.ReadDocument(
		ctx,
		destination,
		codec.MaximumDocumentBytes(),
	)
	if err != nil {
		return fmt.Errorf("reread aggregate postcondition: %w", err)
	}
	if !current.Equal(expectedDocument) {
		return fmt.Errorf("aggregate document postcondition differs from rendered candidate")
	}
	return verifyAggregateSnapshot(codec, current, effect.Rendered().Expected())
}

// VerifyAbsentAggregateRetirements rechecks selected values before State publication.
func (operation *Operation) VerifyAbsentAggregateRetirements(
	ctx context.Context,
	effects []effectpreparation.AggregateEffect,
	codecs aggregate.CodecCatalog,
) error {
	for _, effect := range effects {
		if !effect.HasAbsentRetirements() {
			continue
		}
		destination, err := operation.destinations.Resolve(effect.Scope(), effect.Destination())
		if err != nil {
			return err
		}
		codec, ok := codecs.Lookup(effect.CodecContractID())
		if !ok {
			return fmt.Errorf("aggregate codec %q is not admitted", effect.CodecContractID())
		}
		current, _, err := operation.ReadDocument(ctx, destination, codec.MaximumDocumentBytes())
		if err != nil {
			return err
		}
		if err := verifyAggregateSnapshot(codec, current, effect.Rendered().Expected()); err != nil {
			return fmt.Errorf("recheck absent retirement at %q: %w", effect.Destination(), err)
		}
	}
	return nil
}

func verifyAggregateSnapshot(codec aggregate.Codec, document aggregate.Document, expected aggregate.Snapshot) error {
	selection, err := expected.Selection()
	if err != nil {
		return err
	}
	snapshot, failure := codec.Read(document, selection)
	if failure != nil {
		return failure
	}
	if !snapshot.Equal(expected) {
		return fmt.Errorf("aggregate selected projection postcondition failed")
	}
	return nil
}

func (operation *Operation) ReadDocument(
	ctx context.Context,
	destination mutationnamespace.Destination,
	maximumBytes int64,
) (aggregate.Document, os.FileMode, error) {
	content, mode, err := operation.readFile(ctx, destination, maximumBytes)
	if errors.Is(err, os.ErrNotExist) {
		return aggregate.AbsentDocument(), 0, nil
	}
	if err != nil {
		return aggregate.Document{}, 0, err
	}
	return aggregate.ExistingDocument(content), mode, nil
}
