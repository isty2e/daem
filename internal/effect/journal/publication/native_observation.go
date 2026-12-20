package publication

import (
	"context"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe/relation/selecteddoc"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	journalobservation "github.com/isty2e/daem/internal/effect/journal/observation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output/ownership"
)

// NativeDocumentObservationBatch pairs evidence with the operation's borrowed
// roots. Only observation and selection can construct a matching pair.
type NativeDocumentObservationBatch struct {
	evidence   journalobservation.Batch
	roots      journalnamespace.Roots
	protection journalnamespace.ReservationSelectors
	owner      stateauthority.Authority
	budget     *physicalwork.Budget
}

func ObserveNativeDocuments(ctx context.Context, input journalobservation.Input) (NativeDocumentObservationBatch, error) {
	evidence, err := journalobservation.Observe(ctx, input)
	if err != nil {
		return NativeDocumentObservationBatch{}, err
	}
	return NativeDocumentObservationBatch{evidence: evidence, roots: input.Roots, protection: input.Protection, owner: input.Owner, budget: input.Budget}, nil
}

// Evidence returns observation facts, not the operation's retained root set.
func (batch NativeDocumentObservationBatch) Evidence() journalobservation.Batch {
	return batch.evidence
}

// CaptureMembers selects metadata while preserving the original borrowed roots;
// it neither requalifies those roots nor acquires publication authority.
func (batch NativeDocumentObservationBatch) CaptureMembers(after durable.Snapshot, operationID string, orders ...selecteddoc.SelectedDocumentEdit) (NativeDocumentObservationBatch, []journalobservation.Member, error) {
	selected, members, err := batch.evidence.CaptureMembers(after, operationID, orders...)
	if err != nil {
		return NativeDocumentObservationBatch{}, nil, err
	}
	return NativeDocumentObservationBatch{evidence: selected, roots: batch.roots, protection: batch.protection, owner: batch.owner, budget: batch.budget}, members, nil
}

func (batch NativeDocumentObservationBatch) captureMembers(ctx context.Context, after durable.Snapshot, orders ...selecteddoc.SelectedDocumentEdit) (NativeDocumentObservationBatch, error) {
	selected, err := batch.evidence.SelectCaptureMembers(ctx, after, orders...)
	if err != nil {
		return NativeDocumentObservationBatch{}, err
	}
	return NativeDocumentObservationBatch{evidence: selected, roots: batch.roots, protection: batch.protection, owner: batch.owner, budget: batch.budget}, nil
}

func (batch NativeDocumentObservationBatch) prepareOwnership(ctx context.Context, after durable.Snapshot, operationID string) ([]journalobservation.CaptureInput, error) {
	return batch.evidence.PrepareOwnership(ctx, batch.roots, after, operationID)
}

func (batch NativeDocumentObservationBatch) ValidateRetainedMembers(ctx context.Context, registry ownership.Registry) error {
	return batch.evidence.ValidateRetainedMembers(ctx, batch.roots, registry)
}

func (batch NativeDocumentObservationBatch) RecheckRetainedMembers(ctx context.Context, reader ownershipmutation.RegistryReader) error {
	if len(batch.evidence.UnavailableDocuments()) == 0 {
		return ctx.Err()
	}
	registry, err := batch.evidence.ReadRegistry(ctx, reader)
	if err != nil {
		return err
	}
	return batch.ValidateRetainedMembers(ctx, registry)
}

func (batch NativeDocumentObservationBatch) validateOriginals(ctx context.Context) error {
	return batch.evidence.ValidateOriginals(ctx, batch.roots)
}
