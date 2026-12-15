package build

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired"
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
	hookAssets := environment.HookAssets()
	hookTopology, err := topologyhook.Lower(hookAssets, environment.Hooks())
	if err != nil {
		return lock.File{}, err
	}
	var skills []lockableSkill
	var inactive []lock.InactiveSkill
	var listings []lock.SkillListing
	var update *sourceUpdate
	if request != nil && request.Update != nil {
		update, err = request.Update.qualify(environment, *request.Previous, documents, hookTopology)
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
	lockedHookAssetPaths, err := refine.HookAssetPathProjections(environment.HookAssets(), hookTopology, lockedHookAssets)
	if err != nil {
		return lock.File{}, err
	}
	lockedHooks, err := refine.HookContributions(
		environment.Hooks(),
		hookTopology,
		options.HookContributionEncoder,
	)
	if err != nil {
		return lock.File{}, err
	}

	servers, err := environment.ManagedMCPServers()
	if err != nil {
		return lock.File{}, err
	}
	lockedMCPSubjects, err := refine.MCPSubjects(servers, environment.Extensions(), options.MCPContributionEncoder)
	if err != nil {
		emitSnapshotValidationFailed(options.Events, err)
		return lock.File{}, err
	}
	lockedExtensionSubjects, err := refine.Extensions(environment.Extensions())
	if err != nil {
		emitSnapshotValidationFailed(options.Events, err)
		return lock.File{}, err
	}
	lockedExtensionOrder, err := refine.ExtensionOrderConstraints(
		environment.Extensions(),
		options.ExtensionOrderIdentity,
	)
	if err != nil {
		emitSnapshotValidationFailed(options.Events, err)
		return lock.File{}, err
	}
	lockedSubjects := make(
		[]lock.LockedSubjectContract, 0,
		len(lockedSkills)+len(lockedInstructions)+len(lockedHookAssets)+len(lockedHookAssetPaths)+len(lockedHooks)+
			len(lockedMCPSubjects)+len(lockedExtensionSubjects),
	)
	lockedSubjects = append(lockedSubjects, lockedSkills...)
	lockedSubjects = append(lockedSubjects, lockedInstructions...)
	lockedSubjects = append(lockedSubjects, lockedHookAssets...)
	lockedSubjects = append(lockedSubjects, lockedHookAssetPaths...)
	lockedSubjects = append(lockedSubjects, lockedHooks...)
	lockedSubjects = append(lockedSubjects, lockedMCPSubjects...)
	lockedSubjects = append(lockedSubjects, lockedExtensionSubjects...)
	lockedDocuments, err := lockResolvedNativeDocuments(ctx, documents, concreteSources.documents, limits, options)
	if err != nil {
		return lock.File{}, err
	}
	lockedSubjects = append(lockedSubjects, lockedDocuments...)
	if update != nil {
		lockedSubjects = append(lockedSubjects, update.retained...)
	}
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
		Count: lockedSection.Len(),
	})

	return file, nil
}

func emitSnapshotValidationFailed(events EventSink, err error) {
	events.Emit(Event{
		Kind:  EventSnapshotValidationFailed,
		Stage: EventStageSnapshot,
		Err:   err,
	})
}
