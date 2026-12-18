package observation

import (
	"context"
	"errors"
	"fmt"

	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"

	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
)

type nativePlanningOwnershipBaseline struct {
	namespace       journalnamespace.Location
	comparison      pathauthority.Exact
	claims          []ownership.Claim
	required        map[output.Footprint]struct{}
	bindingConflict bool
	failure         error
}

// OwnershipProjection answers read-only questions about the batch's
// retained Registry and qualified before facts. It neither observes again nor
// grants live state, root, source or mutation authority.
type OwnershipProjection struct {
	owner       stateauthority.Authority
	registry    ownership.Registry
	before      journaldocument.SnapshotIndex
	baselines   map[aggregate.DocumentAddress]nativePlanningOwnershipBaseline
	budget      *physicalwork.Budget
	initialized bool
	failure     error
}

func (batch Batch) Ownership(ctx context.Context) (OwnershipProjection, error) {
	projection, err := batch.InspectOwnership(ctx)
	if err != nil {
		return OwnershipProjection{}, err
	}
	if projection.failure != nil {
		return OwnershipProjection{}, projection.failure
	}
	return projection, nil
}

// InspectOwnership retains inconsistent membership for diagnosis, not capture.
func (batch Batch) InspectOwnership(ctx context.Context) (OwnershipProjection, error) {
	if ctx == nil || !batch.initialized {
		return OwnershipProjection{}, fmt.Errorf("native observation batch and context are required")
	}
	if err := errors.Join(ctx.Err(), batch.budget.RequireCapturePending()); err != nil {
		return OwnershipProjection{}, err
	}
	before, err := journaldocument.IndexSnapshotForClaims(ctx, batch.before, journaldocument.NativeClaims)
	if err != nil {
		return OwnershipProjection{}, err
	}
	native, err := before.NativeDestinations(ctx)
	if err != nil {
		return OwnershipProjection{}, err
	}
	owned := make(map[string][]ownership.Claim)
	for _, claim := range batch.registry.Claims() {
		if err := ctx.Err(); err != nil {
			return OwnershipProjection{}, err
		}
		if claim.OwnedBy(batch.owner) {
			owned[claim.Address().Path()] = append(owned[claim.Address().Path()], claim)
		}
	}
	baselines := make(map[aggregate.DocumentAddress]nativePlanningOwnershipBaseline)
	input := nativeCaptureOwnershipInput{owner: batch.owner}
	var firstFailure error
	for _, namespace := range batch.Locations() {
		footprints, err := before.Footprints(ctx, namespace.Addresses())
		if err != nil {
			return OwnershipProjection{}, err
		}
		comparison, claims, claimErr := nativeDocumentClaimBaseline(namespace, owned, footprints)
		bindings, bindingErr := input.documentBindings(ctx, namespace, batch.registry, native, native)
		failure := errors.Join(claimErr, bindingErr)
		if firstFailure == nil {
			firstFailure = failure
		}
		if claimErr != nil {
			comparison, _ = namespace.Observation().Exact()
		}
		if comparison.IsZero() {
			for _, binding := range bindings {
				if value, present := binding.Before().Get(); present {
					comparison = value.PathAuthority()
					break
				}
			}
		}
		for _, alias := range namespace.Addresses() {
			recorded, err := before.Footprints(ctx, []aggregate.DocumentAddress{alias})
			if err != nil {
				return OwnershipProjection{}, err
			}
			destination := alias.AggregateRoot()
			_, required := native[destination]
			binding, present := batch.registry.DocumentBinding(batch.owner.Key(), destination)
			baselines[alias] = nativePlanningOwnershipBaseline{
				namespace: namespace, comparison: comparison, claims: claims, required: recorded, failure: failure,
				bindingConflict: required && (!present || !namespace.Observation().MatchesRetainedExact(binding.PathAuthority())),
			}
		}
	}
	projection := OwnershipProjection{owner: batch.owner, registry: batch.registry, before: before, baselines: baselines, budget: batch.budget, initialized: true, failure: firstFailure}
	if err := projection.validate(ctx); err != nil {
		return OwnershipProjection{}, err
	}
	return projection, nil
}

func (projection OwnershipProjection) validate(ctx context.Context) error {
	if ctx == nil || !projection.initialized {
		return fmt.Errorf("native ownership projection and context are required")
	}
	return errors.Join(ctx.Err(), projection.budget.RequireCapturePending())
}

// BaselineFailures can outlive the borrowed observation roots. They can
// refuse publication of a complete successor but cannot authorize a write.
func (projection OwnershipProjection) BaselineFailures() map[aggregate.DocumentAddress]error {
	failures := make(map[aggregate.DocumentAddress]error)
	for alias, baseline := range projection.baselines {
		if baseline.failure != nil {
			failures[alias] = baseline.failure
		}
	}
	return failures
}

func (projection OwnershipProjection) RequireBaseline(alias aggregate.DocumentAddress) error {
	baseline, ok := projection.baselines[alias]
	if !ok {
		return fmt.Errorf("native baseline requires an observed alias")
	}
	return baseline.failure
}

type ProjectDepartures map[aggregate.DocumentAddress]map[output.Footprint]bool

func (members ProjectDepartures) Add(document aggregate.DocumentAddress, unit output.Footprint) {
	if members[document] == nil {
		members[document] = make(map[output.Footprint]bool)
	}
	members[document][unit] = true
}

// Only active claims in a verified, readable project baseline can be
// attributed to a participant of the same forward operation.
func (projection OwnershipProjection) accountDepartures(alias aggregate.DocumentAddress, unit output.Footprint, competing []ownership.Claim, departures ProjectDepartures, checks *observe.SettingClaims) {
	baseline := projection.baselines[alias]
	if len(competing) == 0 || len(departures) == 0 || baseline.failure != nil || alias.Scope() != target.ScopeProject {
		return
	}
	if _, available := baseline.namespace.(journalnamespace.DocumentNamespace); !available {
		return
	}
	for _, member := range baseline.namespace.Addresses() {
		if member.Scope() != target.ScopeProject {
			continue
		}
		for _, claim := range competing {
			other := claim.Address().Footprint()
			if _, recorded := projection.baselines[member].required[other]; recorded && departures[member][other] &&
				claim.OwnedBy(projection.owner) && claim.State() == ownership.ClaimActive && baseline.comparison.Equal(claim.Address().PathAuthority()) {
				checks.AccountForDeparture(alias, unit, claim)
			}
		}
	}
}

// Setting separates the registration of one record from other occupants of
// the same file. An inconsistent document can still expose a competing claim.
func (projection OwnershipProjection) Setting(ctx context.Context, alias aggregate.DocumentAddress, footprint output.Footprint, departures ProjectDepartures, checks *observe.SettingClaims) error {
	if err := projection.validate(ctx); err != nil {
		return err
	}
	baseline, present := projection.baselines[alias]
	if !present {
		return fmt.Errorf("setting ownership requires an observed alias")
	}
	location := baseline.namespace.Observation()
	if err := checks.Check(alias, footprint, location, projection.registry); err != nil {
		return err
	}
	_, required := baseline.required[footprint]
	history := observe.SettingHistory{InvalidBaseline: baseline.failure != nil, BindingConflict: baseline.bindingConflict}
	if required {
		history.Registration = observe.MissingRegistration
	}
	claims, _ := checks.Competing(alias, footprint)
	for _, claim := range claims {
		if required && claim.OwnedBy(projection.owner) && claim.State() == ownership.ClaimActive &&
			claim.Address().Footprint() == footprint && location.MatchesRetainedExact(claim.Address().PathAuthority()) {
			history.Registration = observe.ActiveRegistration
			break
		}
	}
	checks.Record(alias, footprint, history)
	projection.accountDepartures(alias, footprint, claims, departures, checks)
	return nil
}

func (projection OwnershipProjection) Global(ctx context.Context, alias aggregate.DocumentAddress, footprint output.Footprint) (observe.OwnershipObservation, error) {
	if err := projection.validate(ctx); err != nil {
		return observe.OwnershipObservation{}, err
	}
	baseline, present := projection.baselines[alias]
	if !present || alias.Scope() != target.ScopeGlobal {
		return observe.OwnershipObservation{}, fmt.Errorf("global ownership requires an observed global alias")
	}
	if err := footprint.Validate(); err != nil {
		return observe.OwnershipObservation{}, err
	}
	claims, err := observe.SettingOverlaps(footprint, baseline.namespace.Observation(), projection.registry)
	if err != nil {
		return observe.OwnershipObservation{}, err
	}
	claimValue := ownership.NoClaim()
	for i, claim := range claims {
		// The global observation names one blocker. A local claim cannot
		// obscure a different owner's overlapping unit.
		if !claim.OwnedBy(projection.owner) {
			claimValue, _ = ownership.PresentClaim(claim)
			break
		}
		if i == 0 {
			claimValue, _ = ownership.PresentClaim(claim)
		}
	}
	if err := projection.validate(ctx); err != nil {
		return observe.OwnershipObservation{}, err
	}
	if exact, current := baseline.namespace.Observation().Exact(); current {
		address, err := ownership.NewManagedAddress(exact, footprint)
		if err != nil {
			return observe.OwnershipObservation{}, err
		}
		return observe.NewExactOwnershipObservation(alias.AggregateRoot(), footprint, address, claimValue)
	}
	missing, _ := baseline.namespace.Observation().Provisional()
	return observe.NewProvisionalOwnershipObservation(alias.AggregateRoot(), footprint, missing, claimValue)
}

func (projection OwnershipProjection) Participants(ctx context.Context, alias aggregate.DocumentAddress) (observe.NativeDocumentParticipants, error) {
	if err := projection.validate(ctx); err != nil {
		return observe.NativeDocumentParticipants{}, err
	}
	baseline, present := projection.baselines[alias]
	if !present {
		return observe.NativeDocumentParticipants{}, fmt.Errorf("native participants require an observed alias")
	}
	var bindings []ownership.DocumentBinding
	var err error
	if exact, current := baseline.namespace.Observation().Exact(); current {
		bindings, err = projection.registry.DocumentBindingsAt(exact)
	} else if missing, provisional := baseline.namespace.Observation().Provisional(); provisional {
		bindings, err = projection.registry.DocumentBindingsForMissing(missing)
	} else {
		return observe.NativeDocumentParticipants{}, fmt.Errorf("native participants require the selected namespace observation")
	}
	if err != nil {
		return observe.NativeDocumentParticipants{}, err
	}
	aliases := baseline.namespace.Addresses()
	subjects, err := projection.before.Subjects(ctx, aliases)
	if err != nil {
		return observe.NativeDocumentParticipants{}, err
	}
	result, err := observe.NewNativeDocumentParticipants(observe.NativeDocumentParticipantsInput{
		Owner: projection.owner, Aliases: aliases, BeforeSubjects: subjects, CurrentBindings: bindings,
	})
	if err != nil {
		return observe.NativeDocumentParticipants{}, err
	}
	if err := projection.validate(ctx); err != nil {
		return observe.NativeDocumentParticipants{}, err
	}
	return result, nil
}

func (projection OwnershipProjection) Document(ctx context.Context, alias aggregate.DocumentAddress) (observe.NativeDocumentClaimObservation, error) {
	if err := projection.validate(ctx); err != nil {
		return observe.NativeDocumentClaimObservation{}, err
	}
	baseline, present := projection.baselines[alias]
	if present && baseline.failure != nil {
		return observe.NativeDocumentClaimObservation{}, baseline.failure
	}
	if !present || baseline.comparison.IsZero() {
		return observe.NativeDocumentClaimObservation{}, fmt.Errorf("document claim projection requires an observed comparison namespace")
	}
	whole, err := ownership.NewManagedAddress(baseline.comparison, output.WholePathFootprint())
	if err != nil {
		return observe.NativeDocumentClaimObservation{}, err
	}
	claims, err := projection.registry.Overlapping(whole)
	if err != nil {
		return observe.NativeDocumentClaimObservation{}, err
	}
	bindings, err := projection.registry.DocumentBindingsAt(baseline.comparison)
	if err != nil {
		return observe.NativeDocumentClaimObservation{}, err
	}
	aliases := baseline.namespace.Addresses()
	subjects, err := projection.before.Subjects(ctx, aliases)
	if err != nil {
		return observe.NativeDocumentClaimObservation{}, err
	}
	result, err := observe.NewNativeDocumentClaimObservation(observe.NativeDocumentClaimObservationInput{
		Owner: projection.owner, Aliases: aliases, Comparison: baseline.comparison,
		BeforeSubjects: subjects, BeforeClaims: baseline.claims, CurrentClaims: claims, CurrentBindings: bindings,
	})
	if err != nil {
		return observe.NativeDocumentClaimObservation{}, err
	}
	if err := projection.validate(ctx); err != nil {
		return observe.NativeDocumentClaimObservation{}, err
	}
	return result, nil
}
