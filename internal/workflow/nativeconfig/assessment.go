package nativeconfig

import (
	"context"
	"fmt"

	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

func assessRetainedInputs(ctx context.Context, input readiness.Input, operation *AssessmentOperation) (readiness.Assessment, error) {
	if operation == nil || input.PersistenceEpoch == nil {
		return readiness.Assessment{}, fmt.Errorf("CLI assessment requires its selected operation and persistence epoch")
	}
	if _, err := input.PersistenceEpoch.Snapshot(); err != nil {
		return readiness.Assessment{}, err
	}
	codecs, err := Codecs(ctx)
	if err != nil {
		return readiness.Assessment{}, err
	}
	input.Codecs = codecs
	switch input.NativeReplacement.(type) {
	case topologyprojection.HookReplacementSelection, topologyprojection.MCPReplacementSelection:
		addresses, err := readiness.SelectedContributionAddresses(input)
		if err != nil {
			return readiness.Assessment{}, err
		}
		operation.documents, err = ObserveSelectedContributionDocuments(ctx, DocumentObservationInput{
			Paths: input.Paths, Environment: input.Environment, Lockfile: input.Lockfile, Selection: input.Selection, PersistenceEpoch: input.PersistenceEpoch,
		}, addresses)
		if err != nil {
			return readiness.Assessment{}, err
		}
		native, ok := operation.documents.NativeInput()
		if !ok {
			return readiness.Assessment{}, fmt.Errorf("selected contribution has no retained observation")
		}
		input.Native = &native
		return readiness.Assess(ctx, input)
	}
	if input.SourceEpoch == nil {
		epoch, err := ResolveSourceEpoch(ctx, input.Paths, input.Environment, input.Lockfile, input.Selection)
		if err != nil {
			return readiness.Assessment{}, err
		}
		input.SourceEpoch = &epoch
	}
	operation.documents = &DocumentObservation{}
	input.Native, err = observeRetainedDocumentInputs(ctx, input, input.NativeReplacement == nil, operation.documents)
	if err != nil {
		return readiness.Assessment{}, readiness.ExplainOrdinaryCodexPlacementFailure(ctx, input, err)
	}
	result, err := readiness.Assess(ctx, input)
	if err != nil {
		return readiness.Assessment{}, readiness.ExplainOrdinaryCodexPlacementFailure(ctx, input, err)
	}
	if input.Native != nil {
		result.NativeApproval, err = input.Native.Documents.Evidence().ApprovalEvidence()
	}
	return result, err
}
