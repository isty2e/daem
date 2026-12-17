package build

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired"
	desiredhook "github.com/isty2e/daem/internal/desired/hook"
	"github.com/isty2e/daem/internal/desired/hookasset"
	"github.com/isty2e/daem/internal/desired/instructions"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/realization/aggregate/hook"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
)

// Options controls lock/build source execution policy.
type Options struct {
	Discovery               *DiscoveryRequest
	MaxParallelSourceOps    int
	Events                  EventSink
	SourceEvents            acquisition.EventSink
	HookContributionEncoder commandhook.ContributionEncoder
	MCPContributionEncoder  refine.MCPContributionEncoder
	ExtensionOrderIdentity  refine.ExtensionOrderIdentityResolver
}

// BuildWithOptions resolves lockable resources into a canonical lock file.
func BuildWithOptions(ctx context.Context, environment desired.Environment, resolver acquisition.Resolver, options Options) (lock.File, error) {
	if err := ctx.Err(); err != nil {
		return lock.File{}, err
	}
	if err := environment.Validate(); err != nil {
		return lock.File{}, fmt.Errorf("desired environment: %w", err)
	}
	if len(environment.AgentConfigs()) > 0 {
		return lock.File{}, fmt.Errorf("host configuration is not supported by this lock builder")
	}
	return buildResolved(ctx, environment, resolver, options, nil, configdocument.Limits{})
}

func resolutionSession(resolver acquisition.Resolver) (acquisition.Resolver, error) {
	if sessionProvider, ok := resolver.(acquisition.ResolutionSessionProvider); ok {
		sessionResolver, err := sessionProvider.NewResolutionSession()
		if err != nil {
			return nil, fmt.Errorf("begin source resolution session: %w", err)
		}
		if sessionResolver == nil {
			return nil, fmt.Errorf("begin source resolution session: provider returned nil resolver")
		}
		resolver = sessionResolver
	}
	return resolver, nil
}

func buildResolved(ctx context.Context, environment desired.Environment, resolver acquisition.Resolver, options Options,
	documents []nativeDocumentInput, limits configdocument.Limits,
) (lock.File, error) {
	request := options.Discovery
	if request != nil && request.Update != nil {
		if request.Previous == nil {
			return lock.File{}, fmt.Errorf("update requires an existing lock; run daem lock")
		}
	} else if request != nil && request.Previous != nil {
		if err := lock.Validate(*request.Previous); err != nil {
			return lock.File{}, fmt.Errorf("previous lock: %w", err)
		}
	}
	resolver, err := resolutionSession(resolver)
	if err != nil {
		return lock.File{}, err
	}

	instructionResources, err := environment.ManagedInstructions()
	if err != nil {
		return lock.File{}, err
	}
	hooks, err := lowerManagedHooks(environment)
	if err != nil {
		return lock.File{}, err
	}
	hookAssets := slices.Clone(hooks.assets)
	var skills []lockableSkill
	var inactive []lock.InactiveSkill
	var listings []lock.SkillListing
	var update *sourceUpdate
	if request != nil && request.Update != nil {
		update, err = request.Update.qualify(environment, *request.Previous, documents, hooks.topology)
		if err != nil {
			return lock.File{}, err
		}
		if err := update.verifyLegacyKeys(ctx, documents, resolver, options, limits); err != nil {
			return lock.File{}, err
		}
		hookAssets = slices.DeleteFunc(hookAssets, func(asset hookasset.HookAsset) bool { return !update.selected[asset.ID()] })
		instructionResources = slices.DeleteFunc(instructionResources, func(value instructions.Instructions) bool { return !update.selected[value.ID()] })
		documents = slices.DeleteFunc(documents, func(doc nativeDocumentInput) bool { return !update.selected[doc.config.ID()] })
		skills, inactive, listings, err = update.skills(ctx, environment, resolver, options)
	} else {
		skills, inactive, listings, err = lockableSkills(ctx, environment, resolver, options)
	}
	if err != nil {
		return lock.File{}, err
	}

	concreteSources, err := resolveConcreteSources(ctx, skills, hookAssets, instructionResources, documents, resolver, options)
	if err != nil {
		return lock.File{}, err
	}

	skillInputs, err := newSkillLockAssemblyInputs(skills, concreteSources.skills)
	if err != nil {
		return lock.File{}, err
	}
	assemblyInput := lockAssemblyInput{Skills: skillInputs}
	if err := assemblyInput.validate(); err != nil {
		return lock.File{}, err
	}
	lockedSkills, err := lockResolvedSkills(ctx, assemblyInput.Skills, lock.LockedSection{}, options)
	if err != nil {
		return lock.File{}, err
	}

	instructionInputs, err := newInstructionLockAssemblyInputs(instructionResources, concreteSources.instructions)
	if err != nil {
		return lock.File{}, err
	}
	assemblyInput.Instructions = instructionInputs
	if err := assemblyInput.validate(); err != nil {
		return lock.File{}, err
	}
	lockedInstructions, err := lockResolvedInstructions(ctx, assemblyInput.Instructions, lock.LockedSection{}, options)
	if err != nil {
		return lock.File{}, err
	}

	hookAssetInputs, err := newHookAssetLockAssemblyInputs(hookAssets, concreteSources.hookAssets)
	if err != nil {
		return lock.File{}, err
	}
	assemblyInput.HookAssets = hookAssetInputs
	if err := assemblyInput.validate(); err != nil {
		return lock.File{}, err
	}
	lockedHookAssets, err := lockResolvedHookAssets(ctx, assemblyInput.HookAssets, options)
	if err != nil {
		return lock.File{}, err
	}
	if update != nil {
		lockedHookAssets = append(lockedHookAssets, update.assets...)
	}
	lockedDocuments, err := lockResolvedNativeDocuments(ctx, documents, concreteSources.documents, limits, options)
	if err != nil {
		return lock.File{}, err
	}
	lockedSubjects := append(lockedSkills, lockedInstructions...)
	lockedSubjects = append(lockedSubjects, lockedDocuments...)
	if update != nil {
		lockedSubjects = append(lockedSubjects, update.retained...)
	}
	file, err := assembleSnapshot(environment, hooks, lockedSubjects, lockedHookAssets, inactive, listings, options)
	if err != nil {
		return lock.File{}, err
	}
	if update != nil {
		delta := lock.BuildDelta(*request.Previous, file)
		for _, entry := range delta.Entries() {
			if entry.Status == lock.DeltaStatusUnchanged {
				continue
			}
			row := entry.After
			if entry.Status == lock.DeltaStatusRemoved {
				row = entry.Before
			}
			if !update.selected[row.EntityID()] || !request.Update.includes(row.EntityID()) {
				return lock.File{}, fmt.Errorf("manifest changed outside the update selection; run daem lock")
			}
		}
		for _, entry := range delta.OrderEntries() {
			if entry.Status != lock.DeltaStatusUnchanged {
				return lock.File{}, fmt.Errorf("extension order changed; run daem lock")
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return lock.File{}, err
	}

	options.Events.Emit(Event{
		Kind:  EventSnapshotValidated,
		Stage: EventStageSnapshot,
		Count: file.Locked.Len(),
	})

	return file, nil
}

type managedHooks struct {
	recipes  []desiredhook.Hook
	assets   []hookasset.HookAsset
	topology topologyhook.Model
}

func lowerManagedHooks(env desired.Environment) (managedHooks, error) {
	recipes, err := env.ManagedHooks()
	if err != nil {
		return managedHooks{}, err
	}
	assets := env.ManagedHookAssets()
	graph, err := topologyhook.Lower(assets, recipes)
	if err != nil {
		return managedHooks{}, err
	}
	return managedHooks{recipes: recipes, assets: assets, topology: graph}, nil
}

// Derive every relation from active recipes, regardless of whether the
// concrete source rows were just resolved or retained from an earlier lock.
func assembleSnapshot(environment desired.Environment, hooks managedHooks, lockedSubjects, lockedHookAssets []lock.LockedSubjectContract,
	inactive []lock.InactiveSkill, listings []lock.SkillListing, options Options,
) (lock.File, error) {
	lockedHookAssetPaths, err := refine.HookAssetPathProjections(hooks.assets, hooks.topology, lockedHookAssets)
	if err != nil {
		return lock.File{}, err
	}
	lockedHooks, err := refine.HookContributions(
		hooks.recipes,
		hooks.topology,
		options.HookContributionEncoder,
	)
	if err != nil {
		return lock.File{}, err
	}

	lockedMCPSubjects, err := refine.ManagedMCPSubjects(environment, options.MCPContributionEncoder)
	if err != nil {
		emitSnapshotValidationFailed(options.Events, err)
		return lock.File{}, err
	}
	extensions := environment.ManagedExtensions()
	lockedExtensionSubjects, err := refine.Extensions(extensions)
	if err != nil {
		emitSnapshotValidationFailed(options.Events, err)
		return lock.File{}, err
	}
	lockedExtensionOrder, err := refine.ExtensionOrderConstraints(
		extensions,
		options.ExtensionOrderIdentity,
	)
	if err != nil {
		emitSnapshotValidationFailed(options.Events, err)
		return lock.File{}, err
	}
	lockedSubjects = append(lockedSubjects, lockedHookAssets...)
	lockedSubjects = append(lockedSubjects, lockedHookAssetPaths...)
	lockedSubjects = append(lockedSubjects, lockedHooks...)
	lockedSubjects = append(lockedSubjects, lockedMCPSubjects...)
	lockedSubjects = append(lockedSubjects, lockedExtensionSubjects...)
	lockedSection, err := lock.NewLockedSection(lockedSubjects, lockedExtensionOrder, inactive...)
	if err != nil {
		emitSnapshotValidationFailed(options.Events, err)
		return lock.File{}, err
	}

	file, err := lock.NewDiscoveryFile(lockedSection, listings, environment.Unmanaged())
	if err != nil {
		emitSnapshotValidationFailed(options.Events, err)
		return lock.File{}, err
	}
	if err := lock.Validate(file); err != nil {
		emitSnapshotValidationFailed(options.Events, err)
		return lock.File{}, err
	}
	return file, nil
}

func emitSnapshotValidationFailed(events EventSink, err error) {
	events.Emit(Event{
		Kind:  EventSnapshotValidationFailed,
		Stage: EventStageSnapshot,
		Err:   err,
	})
}
