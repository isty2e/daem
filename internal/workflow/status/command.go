package status

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/isty2e/daem/internal/assurance/durable"
	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	mcpobserve "github.com/isty2e/daem/internal/assurance/observe/mcp"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/diagnose"
	"github.com/isty2e/daem/internal/findings"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate/codec"
	hookcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	lock "github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/supply/artifact"
	sourceresolution "github.com/isty2e/daem/internal/supply/source/resolution"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/workflow/nativeconfig"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

type CommandInput struct {
	ShowDiff             bool
	ManifestPath         string
	LockfilePath         string
	TargetValues         []string
	RelationObservations *relationobserve.Batch
}

type CommandResult struct {
	Comparisons             map[Endpoint]Comparison
	ClaudeHookSettings      durable.ClaudeHookSettings
	PermissionProtection    ownershipobserve.ProtectionObservation
	ManifestPath            string
	LockfilePath            string
	LockfileExplicit        bool
	StatefilePath           string
	LockfileMissing         bool
	Reconciliation          reconcile.Result
	PathReleases            []reconcile.PathRelease
	ScriptChanges           []reconcile.HookAssetChange
	CarrierReleases         []durablecarrier.ManagedCarrierIdentity
	PathExclusions          []desired.ManagementUnit
	AgentConfigDeclarations []entity.ID // nil until a complete assessment is available
	Diagnostics             []findings.Diagnostic
	LockOnly                []readiness.UnsupportedProjection
	MCPProjections          []mcpobserve.LockedProjectionObservation
	HostRouteAttempts       []durableattempt.HostRouteAttempt
}

// CheckClean evaluates the status --check predicate for this observation.
// It does not certify runtime readiness or permission to apply.
func (result CommandResult) CheckClean() bool {
	return result.PermissionProtection.KnownClear() && !result.LockfileMissing &&
		len(result.PathReleases) == 0 &&
		len(result.CarrierReleases) == 0 &&
		len(result.Reconciliation.PendingManagedPaths()) == 0 &&
		len(result.Reconciliation.PendingAggregates()) == 0 &&
		len(result.Reconciliation.NativeNarrowings()) == 0 &&
		len(result.Reconciliation.ConversionMoves()) == 0 &&
		result.Reconciliation.RelationsCheckClean() &&
		!result.Reconciliation.HasNonExactRelationOrders() &&
		!result.Reconciliation.HasBlockedCarrierAdoptions() &&
		!result.Reconciliation.HasBlockedCarrierAbsences()
}

func Run(ctx context.Context, input CommandInput) (_ CommandResult, returnErr error) {
	var cache sourceresolution.ObservationCache
	defer func() {
		if err := cache.Close(); err != nil {
			returnErr = errors.Join(returnErr, err)
		}
	}()

	loaded, result, err := loadCommandInputs(ctx, input, &cache)
	if err != nil {
		return result, err
	}
	budget, err := loaded.PersistenceEpoch.PhysicalBudget()
	if err != nil {
		return result, err
	}

	var readbacks *liveobserve.Readbacks
	if input.ShowDiff {
		members := artifact.NewMemberDigests(16 << 20)
		readbacks = &liveobserve.Readbacks{MemberDigests: members}
		loaded.SourceEpoch.MemberDigests = members
	}
	resolver := liveobserve.DestinationResolver(destinationResolver(loaded.Paths).ForBudget(budget).Resolve)
	assessmentInput := readiness.Input{
		Context:                 reconcile.ContextInspect,
		Paths:                   loaded.Paths,
		Resolver:                resolver,
		Readbacks:               readbacks,
		Environment:             loaded.RuntimeEnvironment,
		Lockfile:                loaded.Lockfile,
		Selection:               loaded.Selection,
		SourceEpoch:             &loaded.SourceEpoch,
		PersistenceEpoch:        &loaded.PersistenceEpoch,
		RelationObservations:    input.RelationObservations,
		Codecs:                  aggregatecodec.Catalog(),
		HookContributionEncoder: hookcodec.CanonicalHookContribution,
		MCPContributionEncoder:  mcpcodec.CanonicalMCPBindingContribution,
	}
	for _, unit := range loaded.RuntimeEnvironment.Unmanaged().Units() {
		if realization.HasDirectPathUses(unit.Resource()) && loaded.Selection.Includes(unit.Target()) {
			result.PathExclusions = append(result.PathExclusions, unit)
		}
	}
	release, err := readiness.PlanPathRelease(ctx, assessmentInput)
	if err != nil {
		return result, err
	}
	if release != nil {
		result.PathReleases = release.Retiring
		result.ScriptChanges = release.ScriptChanges
		result.CarrierReleases = release.Carriers
		assessmentInput = release.RemainingInput(assessmentInput)
	}

	operation, err := nativeconfig.AssessRetained(ctx, assessmentInput)
	if err != nil {
		if readiness.IsRelationReconciliationError(err) {
			return result, fmt.Errorf("inspect carrier relation status: %w", err)
		}
		return result, err
	}
	assessment := operation.Assessment()
	result.Reconciliation = assessment.Reconciliation
	result.ScriptChanges = append(result.ScriptChanges, assessment.ScriptChanges(false)...)
	if input.ShowDiff {
		result.Comparisons, err = comparisons(ctx, assessment.Inspection, readbacks, resolver)
	}
	if err = errors.Join(err, operation.Close()); err != nil {
		return result, err
	}
	result.AgentConfigDeclarations = loaded.RuntimeEnvironment.AgentConfigIDs()
	result.Diagnostics = append(
		loaded.Diagnostics,
		diagnose.RetainedSkillDiscoveryDiagnostics(
			ctx,
			loaded.Paths,
			loaded.RuntimeEnvironment.Skills(),
			loaded.Selection,
			assessment.Reconciliation,
		)...,
	)
	if err := ctx.Err(); err != nil {
		return result, err
	}
	result.Diagnostics = append(result.Diagnostics, diagnose.ConversionDiagnostics(result.Reconciliation)...)
	result.LockOnly = readiness.SelectedUnsupportedProjections(
		loaded.RuntimeEnvironment,
		loaded.Selection,
	)
	result.MCPProjections = assessment.MCPProjections
	result.HostRouteAttempts = assessment.CurrentState.HostRouteAttempts()

	return result, nil
}

type commandInputs struct {
	Paths              daempaths.Paths
	RuntimeEnvironment desired.Environment
	Lockfile           lock.File
	Selection          targetselection.Selection
	SourceEpoch        lockobserve.SourceEpoch
	PersistenceEpoch   readiness.PersistenceEpoch
	Diagnostics        []findings.Diagnostic
}

func loadCommandInputs(ctx context.Context, input CommandInput, cache *sourceresolution.ObservationCache) (commandInputs, CommandResult, error) {
	paths, err := daempaths.Resolve(input.ManifestPath)
	if err != nil {
		return commandInputs{}, CommandResult{}, err
	}
	result := CommandResult{
		ManifestPath:         paths.ManifestPath,
		LockfilePath:         selectedLockfilePath(paths, input.LockfilePath),
		LockfileExplicit:     input.LockfilePath != "",
		StatefilePath:        paths.StatefilePath,
		PermissionProtection: ownershipobserve.ObservePendingProtections(ctx, paths),
	}

	if err := refuseJournalAndFileSet(ctx, paths); err != nil {
		return commandInputs{}, result, err
	}

	environment, paths, err := declarationmanifest.LoadSelected(ctx, paths)
	if err != nil {
		return commandInputs{}, result, fmt.Errorf("invalid manifest: %w", err)
	}

	locked, lockfileMissing, err := loadStatusLockfile(ctx, result.LockfilePath)
	if err != nil {
		return commandInputs{}, result, fmt.Errorf("read lockfile: %w", err)
	}
	result.LockfileMissing = lockfileMissing
	if !lockfileMissing {
		if err := lockrefine.ValidateCurrentExtensionOrder(
			environment.ManagedExtensions(),
			locked,
			aggregatecodec.ExtensionOrderIdentityResolver(paths),
		); err != nil {
			return commandInputs{}, result, fmt.Errorf("read lockfile: %w", err)
		}
	}

	// Target selection and readiness share this command-local persistence epoch.
	persistenceEpoch, err := nativeconfig.LoadPersistenceEpoch(ctx, paths)
	if err != nil {
		return commandInputs{}, result, err
	}
	budget, err := persistenceEpoch.PhysicalBudget()
	if err != nil {
		return commandInputs{}, result, err
	}
	if err := ownershipobserve.RequireMissingStateClear(ctx, paths, persistenceEpoch.MissingState(), budget); err != nil {
		return commandInputs{}, result, err
	}
	currentState, err := persistenceEpoch.Snapshot()
	if err != nil {
		return commandInputs{}, result, err
	}
	availableTargets, err := readiness.FromManifestLockAndState(
		environment,
		locked,
		currentState,
		persistenceEpoch.OwnedGlobalCarrierClaims(),
	)
	if err != nil {
		return commandInputs{}, result, fmt.Errorf("%w: %w", targetselection.ErrInvalid, err)
	}
	selection, err := targetselection.ForAvailableTargets(availableTargets, input.TargetValues)
	if err != nil {
		return commandInputs{}, result, fmt.Errorf("%w: %w", targetselection.ErrInvalid, err)
	}

	runtimeEnvironment := environment
	if !lockfileMissing {
		generatedSkills, err := locked.Locked.SkillSetChildren(environment.Skills(), environment.SkillSets(), environment.Unmanaged())
		if err != nil {
			return commandInputs{}, result, fmt.Errorf("expand skill groups from lockfile: %w", err)
		}
		runtimeEnvironment, err = environment.WithGeneratedSkills(generatedSkills)
		if err != nil {
			return commandInputs{}, result, fmt.Errorf("build runtime desired environment: %w", err)
		}
	}
	hooks, err := environment.ManagedHooks()
	if err != nil {
		return commandInputs{}, result, err
	}
	settings, hookLocation, err := nativeconfig.SelectClaudeHookSettings(paths, currentState, hooks, selection, budget)
	if err != nil {
		return commandInputs{}, result, err
	}
	paths.ClaudeHookSettings = settings.Path()
	result.ClaudeHookSettings = settings
	sourceEpoch, err := lockobserve.ResolveSelectedSourceEpoch(
		ctx, sourceresolution.NewObservationBatch(paths, cache),
		runtimeEnvironment, locked, selection, nativeconfig.DocumentLimits(), lockobserve.SourceScope{}.ForReconciliation(nil),
	)
	if err != nil {
		return commandInputs{}, result, fmt.Errorf("resolve lock observation sources: %w", err)
	}
	managedSkills, err := runtimeEnvironment.ManagedSkills()
	if err != nil {
		return commandInputs{}, result, err
	}
	skillDiagnostics := diagnose.SkillRepairDiagnosticsFromSourceEpoch(
		ctx,
		paths,
		managedSkills,
		selection,
		sourceEpoch,
	)
	if err := ctx.Err(); err != nil {
		return commandInputs{}, result, err
	}
	piDiagnostics, err := diagnose.PiPackageSourceDiagnostics(environment.ManagedExtensions(), selection)
	if err != nil {
		return commandInputs{}, result, err
	}
	diagnostics := diagnose.HookCommandDiagnostics(hooks, selection)
	diagnostics = append(diagnostics, hookLocation...)
	diagnostics = append(diagnostics, piDiagnostics...)
	diagnostics = append(diagnostics, skillDiagnostics...)

	return commandInputs{
		Paths:              paths,
		RuntimeEnvironment: runtimeEnvironment,
		Lockfile:           locked,
		Selection:          selection,
		SourceEpoch:        sourceEpoch,
		PersistenceEpoch:   persistenceEpoch,
		Diagnostics:        diagnostics,
	}, result, nil
}

func selectedLockfilePath(paths daempaths.Paths, lockfilePath string) string {
	if lockfilePath != "" {
		return lockfilePath
	}

	return paths.LockfilePath
}

func loadStatusLockfile(ctx context.Context, path string) (lock.File, bool, error) {
	file, err := lockfile.Load(ctx, path)
	if err == nil {
		return file, false, nil
	}
	if os.IsNotExist(err) {
		return lock.File{}, true, nil
	}

	return lock.File{}, false, err
}

func refuseJournalAndFileSet(ctx context.Context, paths daempaths.Paths) error {
	return recoverygate.RequireClear(ctx, paths)
}
