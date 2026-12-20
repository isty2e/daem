package reconcile

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ConversionMove is a refused change of both ownership mode and placement.
// Placement identifies a selected configuration, even when the selected
// endpoint has no output units. A failed source check is an additional
// finding, not evidence that the configuration is empty.
type ConversionMove struct {
	Placement       topology.SubjectID
	Document        aggregate.DocumentAddress
	NoUnits         bool
	PlacementDetail string
	Verification    ActionReason
}

func (move ConversionMove) Detail() string {
	const conflict = "cannot change ownership mode and move a configuration at the same time"
	if move.PlacementDetail != "" {
		return conflict + "; " + move.PlacementDetail
	}
	return conflict
}

func (ConversionMove) NextStep() string {
	return "keep the target, scope and path unchanged. To move, first exclude the old configuration to keep its contents or remove its declaration to delete them. Relock, preview and apply before adding the new configuration"
}

func (result Result) ConversionMoves() []ConversionMove {
	return slices.Clone(result.conversionMoves)
}

func canonicalConversionMoves(input []ConversionMove) ([]ConversionMove, error) {
	moves := slices.Clone(input)
	slices.SortFunc(moves, func(a, b ConversionMove) int { return topology.CompareSubjectID(a.Placement, b.Placement) })
	for i, move := range moves {
		id, ok := topologyprojection.EntityID(move.Placement)
		doc := move.Document
		subject, err := aggregate.AgentConfigDocumentSubject(id, doc.Target(), doc.Scope())
		if !ok || err != nil || !move.NoUnits && move.PlacementDetail != "" || subject != move.Placement || doc.Validate() != nil ||
			(i > 0 && moves[i-1].Placement == move.Placement) ||
			(move.Verification != "" && move.Verification != ReasonStaleLock && move.Verification != ReasonMissingLiveObservation) {
			return nil, fmt.Errorf("invalid or duplicate configuration conversion at %q", move.Placement)
		}
	}
	return moves, nil
}

func (result Result) ContainsAgentConfig() bool {
	if len(result.nativeNarrowings) != 0 || len(result.conversionMoves) != 0 {
		return true
	}
	for _, decision := range result.managedPaths {
		if aggregate.IsAgentConfigDocumentSubject(decision.Subject()) {
			return true
		}
	}
	for _, decision := range result.aggregates {
		if _, native := aggregate.AgentConfigSyntaxForCodec(decision.CodecContractID()); native {
			return true
		}
	}
	return false
}
