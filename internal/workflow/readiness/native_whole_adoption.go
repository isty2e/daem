package readiness

import (
	"context"

	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	journalobservation "github.com/isty2e/daem/internal/effect/journal/observation"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"

	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"

	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile/build/projection"
)

type NativeWholeAdoptionInput struct {
	Source                 lockobserve.NativeSourceObservation
	Documents              journalpublication.NativeDocumentObservationBatch
	ManageUnmanagedMatches bool
}

func (input NativeWholeAdoptionInput) change() setting.ModeChange {
	whole, present := input.Source.WholeProjection()
	if !present {
		return setting.ModeChange{}
	}
	change := setting.ModeChange{File: whole.SubjectID()}
	for _, row := range input.Documents.Evidence().BeforeState().ManagedAggregates() {
		id, _, key := topologyprojection.AgentConfigKeyIdentity(row.Subject())
		if key && id == input.Source.SourceContract().EntityID() {
			change.Keys = append(change.Keys, row.Subject())
		}
	}
	return change
}

func (input NativeWholeAdoptionInput) prepare(ctx context.Context, claims journalobservation.OwnershipProjection, change setting.ModeChange) (projection.NativeWholeAdoptionPlan, error) {
	if err := input.Source.Validate(); err != nil {
		return projection.NativeWholeAdoptionPlan{}, err
	}
	source := input.Source.SourceContract()
	placement, _ := source.AgentConfigPlacement()
	alias, err := aggregate.NewDocumentAddress(placement.Target(), placement.Scope(), placement.Destination())
	if err != nil {
		return projection.NativeWholeAdoptionPlan{}, err
	}
	participants, err := claims.Participants(ctx, alias)
	if err != nil {
		return projection.NativeWholeAdoptionPlan{}, err
	}
	var facts ownershipobserve.Result
	if err := collectNativeOwnership(ctx, claims, alias, output.WholePathFootprint(), &facts); err != nil {
		return projection.NativeWholeAdoptionPlan{}, err
	}
	for _, key := range change.Keys {
		_, path, _ := topologyprojection.AgentConfigKeyIdentity(key)
		unit, _ := output.NewKeyFootprint(path)
		if err := collectNativeOwnership(ctx, claims, alias, unit, &facts); err != nil {
			return projection.NativeWholeAdoptionPlan{}, err
		}
	}
	current, err := nativeWholePathEvidence(ctx, change.File, alias, input.Documents.Evidence())
	if err != nil {
		return projection.NativeWholeAdoptionPlan{}, err
	}
	return projection.BuildNativeWholeAdoption(ctx, projection.NativeWholeAdoptionInput{
		Source: source, Current: current, Participants: participants,
		Settings:               setting.NewControl(participants.Owner(), facts.SettingClaims).WithChanges([]setting.ModeChange{change}),
		ManageUnmanagedMatches: input.ManageUnmanagedMatches,
	})
}
