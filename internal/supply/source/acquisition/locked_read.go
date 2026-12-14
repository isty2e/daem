package acquisition

import (
	"context"

	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
)

// LockedRead keeps the declaration used for comparison separate from the
// address the backend must read. It does not attest to the returned content.
type LockedRead struct {
	declared  source.Source
	requested source.Source
}

// ReadForComparison selects a recorded revision only for its own declaration.
// An edited declaration is observed under its own identity for stale-lock reporting.
func ReadForComparison(declared source.Source, locked artifact.ExactIdentity) (LockedRead, error) {
	id, err := source.SourceIDFor(declared)
	if err != nil {
		return LockedRead{}, err
	}
	read := LockedRead{declared: declared, requested: declared}
	if id != locked.SourceID() {
		return read, nil
	}

	read.requested, err = declared.AtRevision(id, locked.ResolvedRef())
	if err != nil {
		return LockedRead{}, err
	}
	return read, nil
}

func (read LockedRead) Declared() source.Source  { return read.declared }
func (read LockedRead) Requested() source.Source { return read.requested }

// Correlate checks the actual request before restoring the declaration's ID.
// Revision, kind, hash and access all come from the observed artifact.
func (read LockedRead) Correlate(result Resolution) (Resolution, error) {
	if err := result.Validate(read.requested); err != nil {
		return Resolution{}, err
	}
	return result.forSource(read.declared)
}

// AtRevision pins a freshly resolved selector child to the revision actually
// read, just as if the group listing had supplied that revision up front.
func (result Resolution) AtRevision(declared source.Source) (source.Source, Resolution, error) {
	actual := result.Identity()
	pinned, err := declared.AtRevision(actual.SourceID(), actual.ResolvedRef())
	if err != nil {
		return source.Source{}, Resolution{}, err
	}
	resolved, err := result.forSource(pinned)
	return pinned, resolved, err
}

func (result Resolution) forSource(spec source.Source) (Resolution, error) {
	id, err := source.SourceIDFor(spec)
	if err != nil {
		return Resolution{}, err
	}
	actual := result.Identity()
	if id == actual.SourceID() {
		return result, nil
	}
	identity, err := artifact.NewExactIdentity(id, actual.ResolvedRef(), actual.Kind(), actual.ContentHash())
	if err != nil {
		return Resolution{}, err
	}
	return NewResolution(spec, identity, result.View())
}

// ResolveForComparison uses the same selection and correlation as batched
// observation. Consumers still compare the result with their expected input.
func ResolveForComparison(ctx context.Context, resolver Resolver, declared source.Source, locked artifact.ExactIdentity) (Resolution, error) {
	read, err := ReadForComparison(declared, locked)
	if err != nil {
		return Resolution{}, err
	}
	result, err := resolver.Resolve(ctx, read.requested, OperationOptions{})
	if err != nil {
		return Resolution{}, err
	}
	return read.Correlate(result)
}
