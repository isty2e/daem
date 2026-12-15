package apply

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/execute"
	executehostroute "github.com/isty2e/daem/internal/effect/execute/hostroute"
	"github.com/isty2e/daem/internal/effect/execute/nativeoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	payloadbuild "github.com/isty2e/daem/internal/effect/payload/build"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/operationplan"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// The remaining assessment already uses projected State and ownership. Drop
// only the release's own authority, never its preservation obligations.
func prepareReleasedRemainder(ctx context.Context, current commandPlan, providers []reconcile.RelationAction, adapter executehostroute.RemovalAdapter) (applyAuthorityEvidence, error) {
	if err := preflightReleaseWork(ctx, current, providers); err != nil {
		return applyAuthorityEvidence{}, err
	}
	for _, action := range current.assessment.Reconciliation.CarrierAbsences() {
		if action.InvokesHostRoute() {
			_, err := executehostroute.BuildRemovalCommand(executehostroute.RemovalBuildInput{
				Action: action, WorkDir: current.context.Paths.ManifestRoot, Adapter: adapter,
			})
			if err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
	}
	current.pathRelease = nil
	return buildApplyAuthorityEvidence(ctx, current)
}

// Measure the payloads while the release can still be refused. Neither
// their views nor destination capabilities survive the new observation.
func preflightReleaseWork(ctx context.Context, current commandPlan, providers []reconcile.RelationAction) (resultErr error) {
	input, err := applyEffectInput(current, providers)
	if err != nil {
		return err
	}
	effects := input.ManagedPathEffects
	build := payloadbuild.PayloadSet
	if current.nativePlan != nil {
		effects = current.nativePlan.state.ManagedPathEffects()
		build = payloadbuild.NativeDocumentPayloadSet
	}
	if subjects := managedPathPayloadSubjects(effects); len(subjects) > 0 {
		input.Payloads, err = build(ctx, payloadbuild.Input{
			Paths: current.context.Paths, Environment: current.context.RuntimeEnvironment,
			Lockfile: current.context.Lockfile, Selection: current.context.Selection, ManagedPathPayloadSubjects: subjects,
		})
		if err != nil {
			return err
		}
		defer func() { resultErr = errors.Join(resultErr, input.Payloads.Cleanup()) }()
	}
	if current.nativePlan != nil {
		native, err := nativeApplyInputFor(current)
		if err != nil {
			return err
		}
		native.Payloads = input.Payloads
		return nativeoperation.PreflightNativeApply(ctx, native)
	}
	input.StatefileCodec, err = current.context.PersistenceEpoch.PhysicalStateCodec(statefile.DefaultPhysicalCodec())
	if err != nil {
		return err
	}
	input.ManagedPathEvidence = current.assessment.ManagedPathEvidence
	input.Resolver = destinationResolver(current.context.Paths).Resolve
	input.Filesystem = storagecommit.Adapter{}
	input.ProjectRoot = current.projectRoot
	return execute.PreflightApply(ctx, input)
}

// The State row disappears at settlement. Retain the selected entry, not
// the live file or its referent, until the last continuation is qualified.
type preservedReleasePath struct {
	release reconcile.PathRelease
	entry   mutation.DirectoryEntryAuthorityObservation
	bound   pathauthority.Exact
}

func (path preservedReleasePath) equal(other preservedReleasePath) bool {
	if path.release.Subject() != other.release.Subject() || path.release.Destination() != other.release.Destination() {
		return false
	}
	if !path.bound.IsZero() {
		return path.bound.Equal(other.bound)
	}
	return path.entry.Equal(other.entry)
}

func (path preservedReleasePath) sameEntry(entry mutation.DirectoryEntryAuthorityObservation) bool {
	if !path.bound.IsZero() {
		return entry.MatchesRetainedExact(path.bound)
	}
	return path.entry.Equal(entry)
}

func (path preservedReleasePath) overlaps(entry mutation.DirectoryEntryAuthorityObservation) bool {
	if !path.bound.IsZero() {
		return entry.MayOverlapExact(path.bound)
	}
	return path.entry.MayOverlap(entry)
}

// A native release protects the recorded document, even if the current
// profile now selects a different root. A binding is not a lookup path.
func preserveReleasePath(loaded commandContext, plan *readiness.PathRelease, release reconcile.PathRelease) (preservedReleasePath, error) {
	if _, _, native := topologyprojection.AgentConfigKeyIdentity(release.Subject()); !native && !aggregate.IsAgentConfigDocumentSubject(release.Subject()) {
		return observeReleasePath(loaded, release)
	}
	if plan.Outputs != nil {
		for _, document := range plan.Outputs.Documents() {
			if binding, ok := document.BindingBefore().Get(); ok && binding.Destination() == release.Destination() {
				return preservedReleasePath{release: release, bound: binding.PathAuthority()}, nil
			}
		}
	}
	return preservedReleasePath{}, fmt.Errorf("release lacks a native binding for %q", release.Destination())
}

func observeReleasePath(loaded commandContext, release reconcile.PathRelease) (preservedReleasePath, error) {
	path, err := destinationResolver(loaded.Paths).Resolve(release.Destination(), loaded.physicalBudget)
	if err != nil {
		return preservedReleasePath{}, err
	}
	entry, err := mutation.ObserveDirectoryEntryAuthorityBounded(path, physicalwork.MaximumPhysicalPathDepth, loaded.physicalBudget)
	return preservedReleasePath{release: release, entry: entry}, err
}

// Include record-only adoptions: they can reclaim a preserved installation
// without writing any bytes. A remaining writer may also follow an alias.
func requireReleaseDisjoint(planned commandPlan, writes mutation.PhysicalAuthoritySet, facts []operationplan.Fact) error {
	entries, err := writes.Namespaces()
	if err != nil {
		return err
	}
	for _, fact := range facts {
		if fact.Kind() != operationplan.FactPhysical || fact.Access() != mutation.AccessExclusive || fact.Effect() != mutation.PathEffectDirectoryEntry {
			continue
		}
		entry, err := mutation.ObserveDirectoryEntryAuthorityBounded(fact.Path(), physicalwork.MaximumPhysicalPathDepth, planned.context.physicalBudget)
		if err != nil {
			return err
		}
		entries = append(entries, entry)
	}
	for _, kept := range planned.preserved {
		if kept.bound.IsZero() {
			current, err := observeReleasePath(planned.context, kept.release)
			if err != nil {
				return err
			}
			if !kept.equal(current) {
				return fmt.Errorf("destination %q selected for release has changed", kept.release.Destination())
			}
		}
		siblingEdit := kept.allowsSiblingEdit(planned)
		for _, entry := range entries {
			if kept.overlaps(entry) && !(siblingEdit && kept.sameEntry(entry)) {
				return fmt.Errorf("apply work overlaps destination %q selected for release", kept.release.Destination())
			}
		}
	}
	return nil
}

// Only a structured edit of this same document may share the entry.
// A whole-document replacement or an overlapping adoption is not a sibling.
func (path preservedReleasePath) allowsSiblingEdit(plan commandPlan) bool {
	setting, present := path.release.Setting()
	if !present {
		return false
	}
	sharesDocument := func(document aggregate.DocumentAddress) bool {
		if document == setting.Document() {
			return true
		}
		for _, group := range plan.assessment.NativeApproval {
			if path.sameEntry(group.Authority) && slices.Contains(group.Aliases, document) {
				return true
			}
		}
		return false
	}
	sibling := false
	for _, decision := range plan.assessment.Reconciliation.MutatingDecisions() {
		if whole, ok := decision.ManagedPath(); ok {
			if whole.Destination() == path.release.Destination() {
				return false
			}
			continue
		}
		part, ok := decision.Aggregate()
		if !ok || !sharesDocument(part.Contract().Address().Document()) {
			continue
		}
		if setting.Footprint().Overlaps(part.Footprint()) {
			_, hook := aggregate.HookPlacementForCodec(part.Contract().CodecContractID())
			if !hook || setting != part.Contract().Address() || part.Subject() == path.release.Subject() || part.Reason() == reconcile.ReasonManagedExisting {
				return false
			}
		}
		sibling = true
	}
	return sibling
}

type releasedRemainder struct {
	providers []reconcile.RelationAction
	forward   applyStateDirEffectPlan
}

func requalifyReleasedRemainder(ctx context.Context, input applyRequalificationInput, reserved applyStateDirEffectPlan) (requalifiedApplyPlan, releasedRemainder, error) {
	return requalifyApplyPlan(ctx, input, requalificationAfterPathRelease, func(_ context.Context, fresh *commandPlan) (releasedRemainder, error) {
		if fresh.assessment.Reconciliation.HasErrors() {
			return releasedRemainder{}, staleApplyError(input.guard.planWasDisclosed, nil)
		}
		if err := rejectUnsupportedCommandPlan(*fresh); err != nil {
			return releasedRemainder{}, err
		}
		if err := rejectLocalSourceMutationOverlap(*fresh); err != nil {
			return releasedRemainder{}, err
		}
		providers, err := providerInstallActions(fresh.assessment.ReservationMCPProviders())
		if err != nil {
			return releasedRemainder{}, err
		}
		remaining, err := stateDirEffectPlanFor(*fresh, providers)
		if err != nil {
			return releasedRemainder{}, err
		}

		before, after := reserved.schedule, remaining.schedule
		narrowed := len(fresh.result.DeferredOutputs) > len(input.current.result.DeferredOutputs)
		if !reserved.demand.Covers(remaining.demand) ||
			!before.handoff.equal(after.handoff) ||
			!slices.EqualFunc(before.continuation.finalRoutePlan.routes, after.continuation.finalRoutePlan.routes, applyRouteScheduleFactsEqual) ||
			!narrowed && (!before.full.Equal(after.full) || !before.continuation.equal(after.continuation)) {
			return releasedRemainder{}, staleApplyError(input.guard.planWasDisclosed, fmt.Errorf("reserved apply schedule changed after management release"))
		}
		return releasedRemainder{providers: providers, forward: remaining}, nil
	})
}

func (input applyRequalificationInput) requireReleasedRemainder(ctx context.Context, fresh commandPlan, authority applyAuthorityEvidence) error {
	prior := input.current
	if !prior.context.PersistenceEpoch.MissingState().Equal(fresh.context.PersistenceEpoch.MissingState()) {
		return fmt.Errorf("released State disappeared")
	}
	if outputs, selected := prior.pathRelease.record.Outputs(); selected {
		store, err := ownershipstore.New(fresh.context.Paths.OwnershipRegistryPath)
		if err != nil {
			return err
		}
		registry, err := store.Load(ctx)
		if err != nil {
			return err
		}
		if _, changed, err := outputs.Selected.ApplyAfterCommit(registry); err != nil {
			return err
		} else if changed {
			return fmt.Errorf("released global ownership is present again")
		}
	}
	prior.pathRelease = nil
	deferred := fresh.result.DeferredOutputs[len(prior.result.DeferredOutputs):]
	if len(deferred) == 0 {
		before, err := applyOperationFingerprint(prior, input.operationContext)
		if err != nil {
			return err
		}
		after, err := applyOperationFingerprint(fresh, input.operationContext)
		if err != nil {
			return err
		}
		if !before.Equal(after) || !input.currentAuthority.authorityFingerprint.Equal(authority.authorityFingerprint) ||
			!slices.Equal(input.currentAuthority.routeReadDomains, authority.routeReadDomains) {
			return fmt.Errorf("approved apply operation or authority changed after management release")
		}
	}
	return requireUnchangedApplyRemainder(prior, fresh, input.currentAuthority, authority, deferred)
}
