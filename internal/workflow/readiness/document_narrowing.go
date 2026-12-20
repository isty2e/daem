package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile/build/documenttransition"
)

type nativeDocumentNarrowingInput struct {
	baseline       durable.ManagedPathState
	current        aggregate.Document
	desired        []aggregate.ContributionSet
	codec          aggregate.Codec
	documentLimits configdocument.Limits
}

type nativeDocumentNarrowing struct {
	plan     *aggregate.Plan
	expected aggregate.Document
}

func prepareNativeDocumentNarrowing(ctx context.Context, input nativeDocumentNarrowingInput) (nativeDocumentNarrowing, error) {
	if ctx == nil {
		return nativeDocumentNarrowing{}, fmt.Errorf("native narrowing context is required")
	}
	if err := ctx.Err(); err != nil {
		return nativeDocumentNarrowing{}, err
	}
	if err := input.documentLimits.Validate(); err != nil {
		return nativeDocumentNarrowing{}, err
	}
	if err := documenttransition.ValidateNativeDocumentBaseline(input.baseline); err != nil {
		return nativeDocumentNarrowing{}, err
	}
	if !input.current.Exists() {
		return nativeDocumentNarrowing{}, fmt.Errorf("narrowing requires an existing native document")
	}

	syntaxName, _ := aggregate.AgentConfigSyntaxForCodec(input.codec.ContractID())
	syntax, err := configdocument.ParseSyntax(syntaxName)
	if err != nil {
		return nativeDocumentNarrowing{}, err
	}
	currentDocument, err := configdocument.Parse(ctx, input.current.Content(), syntax, input.documentLimits)
	if err != nil {
		return nativeDocumentNarrowing{}, err
	}
	root, present, err := currentDocument.Lookup(output.KeyPath{})
	if err != nil || !present || !root.IsObject() {
		return nativeDocumentNarrowing{}, configdocument.ErrInvalidDocument
	}
	if len(input.desired) == 0 {
		return nativeDocumentNarrowing{expected: input.current}, nil
	}

	contracts := make([]aggregate.ProjectionContract, len(input.desired))
	for index, set := range input.desired {
		if err := input.codec.ValidateContributions(set); err != nil {
			return nativeDocumentNarrowing{}, err
		}
		contract := set.Contract()
		if !documenttransition.MatchesNativeDocumentPlacement(input.baseline, contract.Address().Document()) {
			return nativeDocumentNarrowing{}, fmt.Errorf("narrowing changes the managed document placement")
		}
		contracts[index] = contract
	}
	selection, err := aggregate.NewSelection(contracts)
	if err != nil {
		return nativeDocumentNarrowing{}, err
	}
	observation, err := aggregate.ObserveDocument(input.codec, input.current, selection)
	if err != nil {
		return nativeDocumentNarrowing{}, err
	}
	plan, err := documenttransition.BuildNativeNarrowingPlan(observation, input.desired, input.baseline)
	if err != nil {
		return nativeDocumentNarrowing{}, err
	}

	rendered, failure := plan.Composition().Render(input.codec, input.current)
	if failure != nil {
		return nativeDocumentNarrowing{}, failure
	}
	return nativeDocumentNarrowing{plan: &plan, expected: rendered.Document()}, nil
}
