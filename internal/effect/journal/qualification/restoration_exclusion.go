package qualification

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/mutation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/target"
)

// RestorationRegistry joins the journal's before image to a fresh read for
// the final ordinary and document write checks of the same rollback.
func (observed NativeRecoveryAssessment) RestorationRegistry(registry ownership.Registry) ownership.Registry {
	return registry.WithCapturedEntries(observed.assessment.captured)
}

// RecheckDocumentRestoration compares the same proposed writes with the
// registry seen at the final guard, using the journal that admitted them.
func (observed NativeRecoveryAssessment) RecheckDocumentRestoration(registry ownership.Registry) error {
	journal, native := observed.source.Record().Native()
	if !observed.RequiresRollback() || !native {
		return fmt.Errorf("document restoration requires an admitted native rollback")
	}
	return observed.assessment.checkDocumentRestoration(journal.Owner(), observed.RestorationRegistry(registry))
}

func (assessment Assessment) checkDocumentRestoration(owner stateauthority.Authority, registry ownership.Registry) error {
	documents := assessment.Documents()
	if len(assessment.facts.stages) != documents.Len() {
		return fmt.Errorf("native restoration stages differ from the qualified documents")
	}
	for index, stage := range assessment.facts.stages {
		namespace, located := documents.NamespaceAt(index)
		loaded, recorded := documents.DocumentAt(index)
		if !located || !recorded {
			return fmt.Errorf("native recovery document[%d] is incomplete", index)
		}
		if err := RequireRestorationWriteExclusion(owner, registry, namespace.Observation(), stage.Restoration(), loaded.Claims()); err != nil {
			return fmt.Errorf("native document[%d] restoration ownership: %w", index, err)
		}
	}
	return nil
}

// RequireRestorationWriteExclusion binds semantic effects to independently
// observed path authority. It neither admits a recovery phase nor grants writes.
func RequireRestorationWriteExclusion(owner stateauthority.Authority, registry ownership.Registry, observed mutation.DirectoryEntryAuthorityObservation, restoration journaldocument.Restoration, claims ownershipmutation.DocumentClaimTransition) error {
	if err := restoration.Validate(); err != nil {
		return err
	}
	if !restoration.Changed() {
		return nil
	}
	recorded, err := ownership.NewClaimConvergence(nil)
	if err != nil {
		return err
	}
	if len(claims.Before()) != 0 || len(claims.Prepared()) != 0 {
		change, err := claims.Rollback()
		if err != nil {
			return err
		}
		recorded, err = recorded.WithDocumentChanges([]ownership.DocumentClaimChange{change})
		if err != nil {
			return err
		}
	}
	return requireRestorationEffectsWriteExclusion(owner.Key(), registry, recorded, observed, restoration.ValueFootprints(), restoration.ChangesExistence(), restoration.ChangesMode())
}

func RequireRestorationEffectsWriteExclusion(owner stateauthority.Key, registry ownership.Registry, observed mutation.DirectoryEntryAuthorityObservation, effects recovery.RestorationEffects, scope target.Scope, transitions []ownershipmutation.ClaimTransition) error {
	if err := effects.Validate(); err != nil {
		return err
	}
	if !effects.Changed() {
		return nil
	}
	// Project installations have no registry claim of their own. In global
	// scope the journal may cover several entries restored in one write.
	var atLocation []ownershipmutation.ClaimTransition
	if scope == target.ScopeGlobal {
		site, err := ownership.NewPlacement(observed, output.WholePathFootprint())
		if err != nil {
			return err
		}
		for _, transition := range transitions {
			if site.MatchesLocation(transition.Address()) {
				atLocation = append(atLocation, transition)
			}
		}
	}
	set, err := ownershipmutation.NewClaimTransitionSet(atLocation)
	if err != nil {
		return err
	}
	recorded, err := set.Rollback()
	if err != nil {
		return err
	}
	return requireRestorationEffectsWriteExclusion(owner, registry, recorded, observed, effects.ValueFootprints(), effects.ChangesExistence(), effects.ChangesMode())
}

func requireRestorationEffectsWriteExclusion(owner stateauthority.Key, registry ownership.Registry, recorded ownership.ClaimConvergence, observed mutation.DirectoryEntryAuthorityObservation, footprints []output.Footprint, changesExistence, changesMode bool) error {
	if err := observed.Validate(); err != nil {
		return err
	}
	if physical, exact := observed.Exact(); exact {
		var values []ownership.ManagedAddress
		for _, footprint := range footprints {
			address, err := ownership.NewManagedAddress(physical, footprint)
			if err != nil {
				return err
			}
			values = append(values, address)
		}
		var existence, modes []pathauthority.Exact
		if changesExistence {
			existence = []pathauthority.Exact{physical}
		}
		if changesMode {
			modes = []pathauthority.Exact{physical}
		}
		return registry.RequireWriteExclusion(owner, recorded, values, existence, modes, nil)
	}
	if missing, provisional := observed.Provisional(); provisional {
		return registry.RequireWriteExclusion(owner, recorded, nil, nil, nil, []pathauthority.Provisional{missing})
	}
	return fmt.Errorf("restoration has no independently qualified exact or provisional path")
}
