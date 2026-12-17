package lock

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	daempaths "github.com/isty2e/daem/internal/paths"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	sourceresolution "github.com/isty2e/daem/internal/supply/source/resolution"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

const defaultMaxParallelSourceObservations = 4

type sourceObservationFact struct {
	source     source.Source
	resolution acquisition.Resolution
	err        error
}

// SourceScope narrows source reads within the selected targets. Its zero
// value admits all target-selected sources. A named release can need none.
type SourceScope struct {
	only        map[entity.ID]struct{}
	keys        map[topology.SubjectID]struct{}
	reconciling bool
}

func OnlySources(ids []entity.ID) SourceScope {
	scope := SourceScope{only: make(map[entity.ID]struct{}, len(ids))}
	for _, id := range ids {
		scope.only[id] = struct{}{}
	}
	return scope
}

// OnlyKeySource requests evidence for one atomic projection, not a
// comparison of the complete source file.
func OnlyKeySource(subject topology.SubjectID) (SourceScope, error) {
	id, _, ok := topologyprojection.AgentConfigKeyIdentity(subject)
	if !ok {
		return SourceScope{}, fmt.Errorf("key source selection requires a native key projection")
	}
	scope := OnlySources([]entity.ID{id})
	scope.keys = map[topology.SubjectID]struct{}{subject: {}}
	return scope, nil
}

// ForReconciliation checks locked values, not new membership. With no
// explicit key selection, all locked keys in the source scope are required.
func (scope SourceScope) ForReconciliation(keys []topology.SubjectID) SourceScope {
	scope.reconciling = true
	if keys != nil {
		scope.keys = make(map[topology.SubjectID]struct{}, len(keys))
		for _, key := range keys {
			scope.keys[key] = struct{}{}
		}
	}
	return scope
}

func (scope SourceScope) includesKey(subject topology.SubjectID) bool {
	_, selected := scope.keys[subject]
	return scope.keys == nil || selected
}

func (scope SourceScope) includes(id entity.ID) bool {
	_, ok := scope.only[id]
	return scope.only == nil || ok
}

// SourceEpoch owns raw source resolutions for one exact resource selection.
// It never stores repaired output or authorizes reuse across commands.
type SourceEpoch struct {
	MemberDigests   *artifact.MemberDigests
	selectedTargets []target.Target
	scope           SourceScope
	instructions    []instructionObservationCandidate
	skills          []skillObservationCandidate
	hookAssets      []hookAssetObservationCandidate
	nativeDocuments []nativeDocumentObservationCandidate
	keyRecipes      map[entity.ID]nativeDocumentObservationCandidate
	resolver        acquisition.BatchResolver
	byEntity        map[entity.ID]sourceObservationFact
	initialized     bool
}

// ResolveSourceEpoch resolves all selected exact-Supply source requests in one
// bounded batch while retaining entity-specific result slots.
func ResolveSourceEpoch(
	ctx context.Context,
	paths daempaths.Paths,
	environment desired.Environment,
	locked lock.File,
	selection targetselection.Selection,
) (SourceEpoch, error) {
	return resolveSourceEpochWithResolver(ctx, sourceresolution.NewObservationBatch(paths, nil), environment, locked, selection)
}

// ResolveSelectedSourceEpoch uses the same observation batch for ordinary
// files and any native documents admitted by the selected lock.
func ResolveSelectedSourceEpoch(ctx context.Context, resolver acquisition.BatchResolver, environment desired.Environment, locked lock.File, selection targetselection.Selection, limits configdocument.Limits, scope SourceScope) (SourceEpoch, error) {
	if locked.ContainsAgentConfig() {
		return resolveNativeDocumentSourceEpoch(ctx, resolver, environment, locked, selection, limits, scope)
	}
	if err := admitOrdinarySourceEpoch(environment); err != nil {
		return SourceEpoch{}, err
	}
	return resolveSourceEpochCandidates(ctx, resolver, environment, locked, selection, nil, scope)
}

func resolveSourceEpochWithResolver(
	ctx context.Context,
	resolver acquisition.BatchResolver,
	environment desired.Environment,
	locked lock.File,
	selection targetselection.Selection,
) (SourceEpoch, error) {
	if err := admitOrdinarySourceEpoch(environment); err != nil {
		return SourceEpoch{}, err
	}
	return resolveSourceEpochCandidates(ctx, resolver, environment, locked, selection, nil, SourceScope{})
}

func admitOrdinarySourceEpoch(environment desired.Environment) error {
	if len(environment.ManagedAgentConfigs()) != 0 {
		return fmt.Errorf("native source observation requires explicit native selection")
	}
	return nil
}

func resolveSourceEpochCandidates(
	ctx context.Context,
	resolver acquisition.BatchResolver,
	environment desired.Environment,
	locked lock.File,
	selection targetselection.Selection,
	nativeDocuments []nativeDocumentObservationCandidate,
	scope SourceScope,
) (SourceEpoch, error) {
	instructions, err := environment.ManagedInstructions()
	if err != nil {
		return SourceEpoch{}, err
	}
	skills, err := environment.ManagedSkills()
	if err != nil {
		return SourceEpoch{}, err
	}

	instructionCandidates := instructionLockObservationCandidates(instructions, locked, selection, environment.Unmanaged())
	skillCandidates := skillLockObservationCandidates(skills, locked, selection, environment.Unmanaged())
	hooks, err := environment.ManagedHooks()
	if err != nil {
		return SourceEpoch{}, err
	}
	hookAssetCandidates, err := hookAssetLockObservationCandidates(
		environment.ManagedHookAssets(), hooks,
		locked,
		selection,
	)
	if err != nil {
		return SourceEpoch{}, err
	}

	if scope.only != nil {
		instructionCandidates = slices.DeleteFunc(instructionCandidates, func(c instructionObservationCandidate) bool {
			return !scope.includes(c.resource.ID())
		})
		skillCandidates = slices.DeleteFunc(skillCandidates, func(c skillObservationCandidate) bool {
			return !scope.includes(c.resource.ID())
		})
		hookAssetCandidates = slices.DeleteFunc(hookAssetCandidates, func(c hookAssetObservationCandidate) bool {
			return !scope.includes(c.resource.ID())
		})
	}
	// A removal can depend on a different recipe for the same document.
	// Keep those declarations without authorizing or fetching their outputs.
	var keyRecipes map[entity.ID]nativeDocumentObservationCandidate
	if scope.reconciling {
		keyRecipes = make(map[entity.ID]nativeDocumentObservationCandidate)
		for _, candidate := range nativeDocuments {
			if candidate.placement.UsesKeyOwnership() {
				keyRecipes[candidate.resource.ID()] = candidate
			}
		}
	}
	nativeDocuments = slices.DeleteFunc(nativeDocuments, func(c nativeDocumentObservationCandidate) bool {
		placement, _ := c.locked.AgentConfigPlacement()
		return !selection.Includes(placement.Target()) || !scope.includes(c.resource.ID())
	})

	var batch sourceObservationBatch
	for _, candidate := range instructionCandidates {
		if err := batch.add(candidate.resource.ID(), candidate.resource.Source(), candidate.locked); err != nil {
			return SourceEpoch{}, err
		}
	}
	for _, candidate := range skillCandidates {
		if err := batch.add(candidate.resource.ID(), candidate.resource.Source(), candidate.locked); err != nil {
			return SourceEpoch{}, err
		}
	}
	for _, candidate := range hookAssetCandidates {
		if err := batch.add(candidate.resource.ID(), candidate.resource.Source(), candidate.locked); err != nil {
			return SourceEpoch{}, err
		}
	}
	for _, candidate := range nativeDocuments {
		if candidate.emptySelection(scope) {
			continue
		}
		if err := batch.add(candidate.resource.ID(), candidate.resource.Source(), candidate.locked); err != nil {
			return SourceEpoch{}, err
		}
	}
	byEntity, err := batch.resolve(ctx, resolver)
	if err != nil {
		return SourceEpoch{}, err
	}

	return SourceEpoch{
		selectedTargets: selection.Targets(),
		instructions:    instructionCandidates,
		skills:          skillCandidates,
		hookAssets:      hookAssetCandidates,
		nativeDocuments: nativeDocuments,
		keyRecipes:      keyRecipes,
		resolver:        resolver,
		byEntity:        byEntity,
		scope:           scope,
		initialized:     true,
	}, nil
}

type sourceObservationSlot struct {
	entity entity.ID
	read   acquisition.LockedRead
}

type sourceObservationBatch struct {
	requests []acquisition.Request
	slots    []sourceObservationSlot
}

func (batch *sourceObservationBatch) add(id entity.ID, sourceSpec source.Source, contract lock.LockedSubjectContract) error {
	identity, ok := contract.ExactSupply()
	if !ok {
		return fmt.Errorf("lock observation for %s has no exact supply", id)
	}
	read, err := acquisition.ReadForComparison(sourceSpec, identity)
	if err != nil {
		return fmt.Errorf("lock observation for %s: %w", id, err)
	}
	request, err := acquisition.NewRequest(
		acquisition.RequestID(fmt.Sprintf("lock-observe:%s:%s", id.Kind(), id.Name())),
		len(batch.requests),
		acquisition.OperationResolve,
		read.Requested(),
	)
	if err != nil {
		return err
	}
	batch.requests = append(batch.requests, request)
	batch.slots = append(batch.slots, sourceObservationSlot{entity: id, read: read})
	return nil
}

func (batch sourceObservationBatch) resolve(ctx context.Context, resolver acquisition.BatchResolver) (map[entity.ID]sourceObservationFact, error) {
	requests, slots := batch.requests, batch.slots
	results, err := resolver.ResolveBatch(
		ctx,
		requests,
		acquisition.NewBatchOptions(defaultMaxParallelSourceObservations, nil),
	)
	if err != nil {
		return nil, err
	}
	if len(results) != len(requests) {
		return nil, fmt.Errorf(
			"lock observation source batch returned %d results for %d requests",
			len(results),
			len(requests),
		)
	}

	byEntity := make(map[entity.ID]sourceObservationFact, len(results))
	for index, result := range results {
		if err := result.Validate(); err != nil {
			return nil, fmt.Errorf("lock observation source result[%d]: %w", index, err)
		}
		if !result.Request().Equal(requests[index]) {
			return nil, fmt.Errorf("lock observation source result[%d] does not match its request", index)
		}
		fact := sourceObservationFact{
			source: slots[index].read.Declared(),
			err:    result.Err(),
		}
		if fact.err == nil {
			resolution, ok := result.Resolution()
			if !ok {
				return nil, fmt.Errorf(
					"lock observation source result[%d] has no resolution",
					index,
				)
			}
			fact.resolution, err = slots[index].read.Correlate(resolution)
			if err != nil {
				return nil, fmt.Errorf("lock observation source result[%d]: %w", index, err)
			}
		}
		byEntity[slots[index].entity] = fact
	}
	return byEntity, ctx.Err()
}

// UsesSourceCache reports whether the selected entity's source uses the cache.
func (epoch SourceEpoch) UsesSourceCache(id entity.ID) bool {
	fact, ok := epoch.byEntity[id]
	return ok && sourceresolution.UsesCache(fact.source)
}

func (epoch SourceEpoch) sourceResolution(
	id entity.ID,
	sourceSpec source.Source,
) (acquisition.Resolution, error) {
	if !epoch.initialized {
		return acquisition.Resolution{}, fmt.Errorf("lock observation source epoch is not initialized")
	}
	fact, ok := epoch.byEntity[id]
	if !ok {
		return acquisition.Resolution{}, fmt.Errorf(
			"lock observation source epoch has no result for %s %q",
			id.Kind(),
			id.Name(),
		)
	}
	if fact.source != sourceSpec {
		return acquisition.Resolution{}, fmt.Errorf(
			"lock observation source epoch source changed for %s %q",
			id.Kind(),
			id.Name(),
		)
	}
	if fact.err != nil {
		return acquisition.Resolution{}, fact.err
	}
	return fact.resolution, nil
}

// FileResolution returns the exact-file resolution retained for one entity in
// this immutable source epoch.
func (epoch SourceEpoch) FileResolution(id entity.ID) (acquisition.Resolution, error) {
	if !epoch.initialized {
		return acquisition.Resolution{}, fmt.Errorf("lock observation source epoch is not initialized")
	}
	fact, ok := epoch.byEntity[id]
	if !ok {
		return acquisition.Resolution{}, fmt.Errorf(
			"lock observation source epoch has no result for %s %q",
			id.Kind(),
			id.Name(),
		)
	}
	if fact.err != nil {
		return acquisition.Resolution{}, fact.err
	}
	resolution := fact.resolution
	if resolution.Identity().Kind() != artifact.ArtifactKindFile {
		return acquisition.Resolution{}, fmt.Errorf(
			"lock observation source epoch result for %s %q is not a file",
			id.Kind(),
			id.Name(),
		)
	}
	return resolution, nil
}

// SkillResolution returns one raw local skill resolution only when the caller
// supplies the exact selection and desired source used to create this epoch.
func (epoch SourceEpoch) SkillResolution(
	resource skill.Skill,
	selection targetselection.Selection,
) (acquisition.Resolution, bool) {
	if !epoch.initialized || !slices.Equal(epoch.selectedTargets, selection.Targets()) {
		return acquisition.Resolution{}, false
	}
	if _, local := resource.Source().Local(); !local {
		return acquisition.Resolution{}, false
	}
	resolution, err := epoch.sourceResolution(resource.ID(), resource.Source())
	return resolution, err == nil
}

// InspectionObservations keeps independent checks available if acquisition
// failed for an instruction, skill or configuration. Missing evidence blocks
// each dependent placement; validation and replay errors still fail the batch.
func (epoch SourceEpoch) InspectionObservations(ctx context.Context) (ObservationSet, error) {
	epoch.instructions = slices.DeleteFunc(slices.Clone(epoch.instructions), func(candidate instructionObservationCandidate) bool {
		return epoch.byEntity[candidate.resource.ID()].err != nil
	})
	epoch.skills = slices.DeleteFunc(slices.Clone(epoch.skills), func(candidate skillObservationCandidate) bool {
		return epoch.byEntity[candidate.resource.ID()].err != nil
	})
	epoch.nativeDocuments = slices.DeleteFunc(slices.Clone(epoch.nativeDocuments), func(candidate nativeDocumentObservationCandidate) bool {
		fact, present := epoch.byEntity[candidate.resource.ID()]
		return present && (fact.err != nil || fact.resolution.Identity().Kind() != artifact.ArtifactKindFile)
	})
	return epoch.Observations(ctx)
}

// Observations validates the epoch's raw resolutions against the lockfile.
func (epoch SourceEpoch) Observations(ctx context.Context) (ObservationSet, error) {
	if !epoch.initialized {
		return ObservationSet{}, fmt.Errorf("lock observation source epoch is not initialized")
	}
	instructions, err := instructionLockObservations(ctx, epoch, epoch.instructions)
	if err != nil {
		return ObservationSet{}, err
	}
	skills, err := skillLockObservations(ctx, epoch, epoch.skills)
	if err != nil {
		return ObservationSet{}, err
	}
	hookAssets, err := hookAssetLockObservations(ctx, epoch, epoch.hookAssets)
	if err != nil {
		return ObservationSet{}, err
	}
	nativeDocuments, err := epoch.nativeDocumentLockObservations(ctx)
	if err != nil {
		return ObservationSet{}, err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return ObservationSet{}, err
		}
	}
	exactSupplies := make([]observe.ExactSupplyObservation, 0, len(skills)+len(instructions)+len(hookAssets)+len(nativeDocuments))
	exactSupplies = append(exactSupplies, skills...)
	exactSupplies = append(exactSupplies, instructions...)
	exactSupplies = append(exactSupplies, hookAssets...)
	exactSupplies = append(exactSupplies, nativeDocuments...)
	return ObservationSet{exactSupplies: exactSupplies}, nil
}
