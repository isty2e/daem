package apply

import (
	"context"
	"fmt"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/observe"
	relationhost "github.com/isty2e/daem/internal/assurance/observe/relation/host"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	"github.com/isty2e/daem/internal/effect/fileset"
	"github.com/isty2e/daem/internal/effect/mutation"
	hostsurfacecatalog "github.com/isty2e/daem/internal/hostsurface/catalog"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/target"
)

const delegateRouteFamilyPrefix = "delegate-runner."

type applyAuthorityEvidence struct {
	domains          []mutation.Domain
	routeReadDomains []mutation.Domain

	// This capture binds the Registry view; effect guards re-observe plan requests.
	documentWrites        mutation.PhysicalAuthoritySet
	documentWriteRequests []mutation.PhysicalAuthorityRequest
	metadataRequests      []mutation.PhysicalAuthorityRequest
	documentView          ownership.DocumentRegistryView
	// Declaration revisions are owned by PreparedWrite's bounded witness.
	firstEffectRevisions []mutation.RevisionRequest
	facts                []operationplan.Fact
	authorityFingerprint mutation.OperationFingerprint
}

func buildApplyAuthorityEvidence(ctx context.Context, planned commandPlan) (applyAuthorityEvidence, error) {
	projectRoot, err := projectRootFingerprint(planned)
	if err != nil {
		return applyAuthorityEvidence{}, err
	}
	barrierFingerprint, err := planned.barrier.IdentityFingerprint()
	if err != nil {
		return applyAuthorityEvidence{}, err
	}
	result := planned.result
	declarations := planned.context.handoff.declarations(result.ManifestPath, result.LockfilePath)
	builder := operationplan.NewBuilder(operationplan.RevisionsFirstEffect, declarations, 0)
	physicalOccupancies := make(physicalOccupancyIndex)
	nativeActors := make(map[aggregate.DocumentAddress]aggregate.DocumentAddress)
	retainedRoutes := make(map[aggregate.DocumentAddress]mutation.PhysicalAuthorityRequest)
	if planned.nativePlan != nil {
		for _, group := range planned.assessment.NativeApproval {
			for _, alias := range group.Aliases {
				nativeActors[alias] = group.Aliases[0]
			}
		}
		for _, document := range planned.assessment.NativeUnavailable {
			aliases := document.Addresses()
			for _, alias := range aliases {
				nativeActors[alias] = aliases[0]
				request, ok := document.AuthorityRequest(alias)
				if !ok {
					return applyAuthorityEvidence{}, fmt.Errorf("missing physical route for a retained document")
				}
				retainedRoutes[alias] = request
			}
		}
	}
	registryAccess := mutation.AccessShared
	requiresRegistry := planned.nativePlan != nil
	for _, path := range declarations {
		if err := builder.AddLogicalPair(path, mutation.AccessShared, mutation.AccessShared); err != nil {
			return applyAuthorityEvidence{}, err
		}
	}
	stateReferentAccess := mutation.AccessShared
	if planned.pathRelease != nil || planned.nativePlan != nil && planned.nativePlan.opaque {
		stateReferentAccess = mutation.AccessExclusive
	}
	if err := builder.AddLogicalPair(planned.assessment.StatePath, mutation.AccessExclusive, stateReferentAccess); err != nil {
		return applyAuthorityEvidence{}, err
	}
	for _, path := range []struct {
		value  string
		access mutation.AccessMode
	}{
		{value: planned.context.Paths.RecoveryDir, access: mutation.AccessExclusive},
		{value: planned.context.Paths.StateDir, access: mutation.AccessShared},
	} {
		for _, effect := range []mutation.PathEffect{
			mutation.PathEffectDirectoryEntry,
			mutation.PathEffectReferent,
		} {
			if err := builder.AddFingerprintOnly(
				operationplan.FactRecoveryBarrier,
				path.value,
				path.access,
				effect,
				"",
			); err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
	}
	builder.AddDomains(planned.barrier.Domains())
	for _, revision := range planned.barrier.RevisionRequests() {
		builder.AddRevision(revision)
	}
	metadataTransactionPath, err := fileset.FileSetAuthorityPath(planned.context.Paths.StateDir)
	if err != nil {
		return applyAuthorityEvidence{}, err
	}
	if release := planned.pathRelease; release != nil {
		if err := builder.AddLogicalPair(metadataTransactionPath, mutation.AccessExclusive, mutation.AccessExclusive); err != nil {
			return applyAuthorityEvidence{}, err
		}
		if err := builder.AddDocumentWritePair(release.statePath, "metadata", "project"); err != nil {
			return applyAuthorityEvidence{}, err
		}
		if _, selected := release.record.Outputs(); selected {
			requiresRegistry, registryAccess = true, mutation.AccessExclusive
		}
	} else if err := builder.AddLogical(metadataTransactionPath, mutation.AccessExclusive, mutation.PathEffectDirectoryEntry); err != nil {
		return applyAuthorityEvidence{}, err
	}
	if planned.nativePlan != nil {
		registryAccess = mutation.AccessExclusive
	}
	for _, decision := range planned.assessment.Reconciliation.MutatingManagedPaths() {
		if !decision.InvolvesScope(target.ScopeGlobal) {
			continue
		}
		requiresRegistry, registryAccess = true, mutation.AccessExclusive
		break
	}
	localSources, err := planned.context.localSourcePaths()
	if err != nil {
		return applyAuthorityEvidence{}, err
	}
	for _, path := range localSources {
		if err := builder.AddLogicalPair(path, mutation.AccessShared, mutation.AccessShared); err != nil {
			return applyAuthorityEvidence{}, err
		}
	}
	addOpaqueNamespaces := func(key desiredextension.CarrierKey, operation lock.OperationKind) error {
		profile, err := relationhost.NativeSettingsProfileFor(key, operation)
		if err != nil {
			return err
		}
		paths, err := profile.ExclusionPaths(planned.context.Paths)
		if err != nil {
			return err
		}
		for _, path := range paths {
			if err := builder.AddDocumentWritePair(path.Path(), string(path.Target()), string(path.Scope())); err != nil {
				return err
			}
		}
		return nil
	}
	for _, action := range planned.assessment.ReservationReconciliation().Relations() {
		if action.InvokesHostRoute() {
			if err := addOpaqueNamespaces(action.CarrierIdentity().Carrier().Key(), lock.OperationInstall); err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
	}
	for _, action := range planned.assessment.Reconciliation.CarrierAbsences() {
		if action.InvokesHostRoute() {
			if err := addOpaqueNamespaces(action.Claim().Identity().Carrier().Key(), lock.OperationRemove); err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
	}
	for _, authority := range relationAuthorityPathFacts(
		planned.assessment.Reconciliation.CarrierAbsences(),
		planned.assessment.RelationObservations.AuthorityPaths(),
	) {
		if err := builder.AddPhysicalPair(
			authority.path,
			authority.access,
			string(authority.target),
			string(authority.scope),
		); err != nil {
			return applyAuthorityEvidence{}, err
		}
	}
	for _, constraint := range planned.context.Lockfile.Locked.OrderConstraints() {
		selectedTarget, _, admitted := hostsurfacecatalog.Product().ExtensionOrderCapabilityForClass(
			constraint.ClassID(),
		)
		if !admitted || !planned.assessment.SelectedTargets.Contains(selectedTarget) {
			continue
		}
		authorities, err := relationhost.OrderAuthorityPaths(relationhost.OrderInput{
			Paths:      planned.context.Paths,
			Lockfile:   planned.context.Lockfile,
			Constraint: constraint,
		})
		if err != nil {
			return applyAuthorityEvidence{}, fmt.Errorf(
				"derive extension order authority for class %q: %w",
				constraint.ClassID(),
				err,
			)
		}
		for _, authority := range authorities {
			if err := builder.AddPhysicalPair(
				authority.Path(),
				mutation.AccessExclusive,
				string(authority.Target()),
				string(authority.Scope()),
			); err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
	}

	addResolvedPath := func(
		path string,
		scope target.Scope,
		destination output.Destination,
		consumers []target.Target,
		kind physicalOccupancyKind,
		aggregateTarget target.Target,
		write bool,
	) error {
		occupancy := physicalOccupancy{
			scope: scope, destination: destination, kind: kind, target: aggregateTarget,
		}
		if kind == physicalOccupancyAggregate {
			address, err := aggregate.NewDocumentAddress(aggregateTarget, scope, destination)
			if err != nil {
				return err
			}
			if actor, native := nativeActors[address]; native {
				occupancy.scope = actor.Scope()
				occupancy.destination = actor.AggregateRoot()
				occupancy.target = actor.Target()
			}
		}
		if err := physicalOccupancies.register(path, occupancy); err != nil {
			return err
		}
		if len(consumers) == 0 && kind == physicalOccupancyWholePath {
			return builder.AddPathOnlyPair(path, string(scope), write, true)
		}
		for _, consumer := range consumers {
			if kind == physicalOccupancyWholePath {
				if err := builder.AddInstalledPathPair(path, string(consumer), string(scope), write); err != nil {
					return err
				}
				continue
			}
			if write {
				if err := builder.AddDocumentWritePair(path, string(consumer), string(scope)); err != nil {
					return err
				}
				continue
			}
			if err := builder.AddPhysicalPair(
				path,
				mutation.AccessExclusive,
				string(consumer),
				string(scope),
			); err != nil {
				return err
			}
		}
		return nil
	}

	addManagedPath := func(scope target.Scope, destination output.Destination, consumers []target.Target, kind physicalOccupancyKind, aggregateTarget target.Target, write bool) error {
		if err := observeProjectDestinationAuthorityFor(ctx, planned, scope, destination); err != nil {
			return err
		}
		path, err := projectDestinationAuthorityPathFor(planned, scope, destination)
		if err != nil {
			return err
		}
		return addResolvedPath(path, scope, destination, consumers, kind, aggregateTarget, write)
	}

	addNativeDocument := func(document aggregate.DocumentAddress, write bool) error {
		if request, ok := retainedRoutes[document]; ok {
			if write {
				return fmt.Errorf("unavailable document cannot supply a writer")
			}
			actor := nativeActors[document]
			if err := physicalOccupancies.register(request.Path, physicalOccupancy{
				scope: actor.Scope(), destination: actor.AggregateRoot(), kind: physicalOccupancyAggregate, target: actor.Target(),
			}); err != nil {
				return err
			}
			return builder.AddLocationPair(request.Path, request.Target, request.Scope)
		}
		request, err := nativeAuthorityRequestFor(planned, document)
		if err != nil {
			return err
		}
		return addResolvedPath(request.Path, document.Scope(), document.AggregateRoot(), []target.Target{document.Target()}, physicalOccupancyAggregate, document.Target(), write)
	}

	var projectEffect bool
	var nonWriters []ownership.Placement
	addWholePath := func(scope target.Scope, destination output.Destination, consumers []target.Target, native, write bool) error {
		if !native {
			projectEffect = projectEffect || scope == target.ScopeProject
			if !write {
				check, ok := planned.assessment.Settings.Physical.Facts.CheckFor(observe.PathUnit(destination))
				if !ok {
					return fmt.Errorf("no approved ownership check for %q", destination)
				}
				nonWriters = append(nonWriters, check.Placement)
			}
			return addManagedPath(scope, destination, consumers, physicalOccupancyWholePath, "", write)
		}
		if len(consumers) != 1 {
			return fmt.Errorf("native whole authority requires one consumer")
		}
		document, err := aggregate.NewDocumentAddress(consumers[0], scope, destination)
		if err != nil {
			return err
		}
		return addNativeDocument(document, write)
	}

	for _, decision := range planned.assessment.Reconciliation.ManagedPaths() {
		if !decision.MutatesState() {
			// A new handler can reuse a managed file without changing its row.
			if script, ok := decision.Script(); !ok || decision.Kind() != reconcile.ManagedPathNoOp || len(script.Accepted) == 0 {
				continue
			}
		}
		consumers := decision.PhysicalTargets(false)
		previous, hasPrevious := decision.PreviousState()
		native := aggregate.IsAgentConfigDocumentSubject(decision.Subject())
		write := decision.MutatesState() && decision.Kind() != reconcile.ManagedPathHandoff && decision.Kind() != reconcile.ManagedPathRetireAbsent
		if err := addWholePath(decision.Scope(), decision.Destination(), consumers, native, write); err != nil {
			return applyAuthorityEvidence{}, err
		}
		if hasPrevious && (previous.Scope() != decision.Scope() || previous.Destination() != decision.Destination()) {
			if err := addWholePath(previous.Scope(), previous.Destination(), decision.PhysicalTargets(true), native, write && !decision.RetiresAbsentPrevious() && !previous.RetainsInstallation()); err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
	}
	for _, decision := range planned.assessment.Reconciliation.Aggregates() {
		document := decision.DocumentAddress()
		_, native := nativeActors[document]
		_, nativeCodec := aggregate.AgentConfigSyntaxForCodec(decision.CodecContractID())
		if native && !nativeCodec {
			path, err := destinationResolver(planned.context.Paths).Resolve(document.AggregateRoot(), planned.context.physicalBudget)
			if err != nil {
				return applyAuthorityEvidence{}, err
			}
			if err := builder.AddPhysicalPair(path, mutation.AccessShared, string(document.Target()), string(document.Scope())); err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
		if !decision.MutatesHost() && !decision.MutatesState() {
			continue
		}
		projectEffect = projectEffect || document.Scope() == target.ScopeProject
		if native || nativeCodec {
			if err := addNativeDocument(document, true); err != nil {
				return applyAuthorityEvidence{}, err
			}
		} else if err := addManagedPath(document.Scope(), document.AggregateRoot(), []target.Target{document.Target()}, physicalOccupancyAggregate, document.Target(), true); err != nil {
			return applyAuthorityEvidence{}, err
		}
		for _, precondition := range decision.OperationPreconditions() {
			document := precondition.DocumentAddress()
			if err := addManagedPath(
				document.Scope(),
				document.AggregateRoot(),
				[]target.Target{document.Target()},
				physicalOccupancyAggregate,
				document.Target(),
				false,
			); err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
	}
	if planned.nativePlan != nil {
		for _, document := range planned.nativePlan.stateDocuments {
			if err := addNativeDocument(document, false); err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
	}
	var metadataRequests []mutation.PhysicalAuthorityRequest
	if planned.nativePlan != nil && planned.nativePlan.opaque {
		for _, group := range planned.assessment.NativeApproval {
			for _, document := range group.Aliases {
				if err := addNativeDocument(document, false); err != nil {
					return applyAuthorityEvidence{}, err
				}
				request, err := nativeAuthorityRequestFor(planned, document)
				if err != nil {
					return applyAuthorityEvidence{}, err
				}
				metadataRequests = append(metadataRequests, request)
			}
		}
	}
	carrierRegistryAdded := false
	if planned.pathRelease != nil {
		if _, selected := planned.pathRelease.record.Carriers(); selected {
			if err := builder.AddLogicalPair(planned.context.Paths.CarrierClaimRegistryPath, mutation.AccessExclusive, mutation.AccessExclusive); err != nil {
				return applyAuthorityEvidence{}, err
			}
			carrierRegistryAdded = true
		}
	}
	for _, action := range planned.assessment.Reconciliation.Relations() {
		if action.CarrierIdentity().ClaimStore() == durablecarrier.ClaimStoreGlobalRegistry && !carrierRegistryAdded {
			if err := builder.AddLogicalPair(
				planned.context.Paths.CarrierClaimRegistryPath,
				mutation.AccessExclusive,
				mutation.AccessExclusive,
			); err != nil {
				return applyAuthorityEvidence{}, err
			}
			carrierRegistryAdded = true
		}
		if action.InvokesHostRoute() {
			if err := builder.AddRoute(
				string(action.Target()),
				string(action.Scope()),
				action.RouteRequest().RouteID(),
				mutation.RouteContainmentUnknown,
			); err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
	}
	for _, action := range planned.assessment.Reconciliation.CarrierAbsences() {
		if action.Claim().Identity().ClaimStore() == durablecarrier.ClaimStoreGlobalRegistry && action.RetiresClaim() && !carrierRegistryAdded {
			if err := builder.AddLogicalPair(
				planned.context.Paths.CarrierClaimRegistryPath,
				mutation.AccessExclusive,
				mutation.AccessExclusive,
			); err != nil {
				return applyAuthorityEvidence{}, err
			}
			carrierRegistryAdded = true
		}
		if request, present := action.HostRouteRequest(); present {
			if err := builder.AddRoute(
				string(action.Target()),
				string(action.Scope()),
				request.RouteID(),
				mutation.RouteContainmentUnknown,
			); err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
	}
	for _, action := range result.Reconciliation.Delegates() {
		if action.SchedulesAttempt() {
			family := delegateRouteFamilyPrefix + string(action.Plan().Runner().Kind())
			if err := builder.AddRoute(
				string(action.Target()),
				string(action.Scope()),
				family,
				mutation.RouteContainmentUnknown,
			); err != nil {
				return applyAuthorityEvidence{}, err
			}
		}
	}

	requests := builder.Compile().DocumentWriteRequests()
	var routeReadDomains []mutation.Domain
	if planned.nativePlan != nil {
		routeReadDomains, err = planned.nativePlan.admission.ReadDomains(ctx, planned.context.physicalBudget)
		if err != nil {
			return applyAuthorityEvidence{}, err
		}
		builder.AddDomains(routeReadDomains)
	}
	physical, err := mutation.NewPhysicalAuthoritySet(requests...)
	if err != nil {
		return applyAuthorityEvidence{}, err
	}
	scope, err := recoverygate.DocumentScope(physical)
	if err != nil {
		return applyAuthorityEvidence{}, err
	}
	if len(nonWriters) != 0 {
		scope, err = scope.Including(nonWriters...)
		if err != nil {
			return applyAuthorityEvidence{}, err
		}
		requiresRegistry = true
	}
	view, err := ownership.EmptyRegistry().Documents(scope)
	if err != nil {
		return applyAuthorityEvidence{}, err
	}
	if requiresRegistry || len(requests) != 0 {
		if planned.nativePlan != nil {
			view, err = planned.assessment.ApprovalRegistry.Documents(scope)
		} else {
			view, err = planned.context.PersistenceEpoch.ObserveDocuments(ctx, planned.context.Paths, scope)
			if err == nil && projectEffect {
				observed, err := planned.assessment.ApprovalRegistry.Documents(scope)
				if err != nil {
					return applyAuthorityEvidence{}, err
				}
				if !observed.Equal(view) {
					return applyAuthorityEvidence{}, fmt.Errorf("project output ownership changed during planning")
				}
			}
		}
		if err != nil {
			return applyAuthorityEvidence{}, err
		}
		if err := view.RequireProtectionClear(); err != nil {
			return applyAuthorityEvidence{}, err
		}
		identity, err := view.Fingerprint()
		if err != nil {
			return applyAuthorityEvidence{}, err
		}
		if err := builder.AddOwnershipRegistry(planned.context.Paths.OwnershipRegistryPath, registryAccess, identity); err != nil {
			return applyAuthorityEvidence{}, err
		}
	} else if planned.stateAdmission().NeedsRegistryRead() {
		if err := builder.AddMissingStateRegistryRead(planned.context.Paths.OwnershipRegistryPath); err != nil {
			return applyAuthorityEvidence{}, err
		}
	}
	plan := builder.Compile()
	if len(planned.preserved) != 0 {
		if err := requireReleaseDisjoint(planned, physical, plan.Facts()); err != nil {
			return applyAuthorityEvidence{}, err
		}
	}
	domains, err := recoverygate.LowerDomainSteps(plan.DomainSteps())
	if err != nil {
		return applyAuthorityEvidence{}, err
	}
	var root *operationplan.RootIdentity
	if projectRoot != nil {
		root = &operationplan.RootIdentity{
			PhysicalRoot:         projectRoot.PhysicalRoot,
			AuthorityFingerprint: projectRoot.AuthorityFingerprint,
		}
	}
	fingerprint, err := operationplan.ApplyAuthorityFingerprint(plan, root, barrierFingerprint)
	if err != nil {
		return applyAuthorityEvidence{}, err
	}
	return applyAuthorityEvidence{
		domains:               domains,
		routeReadDomains:      routeReadDomains,
		documentWrites:        physical,
		documentWriteRequests: requests,
		metadataRequests:      metadataRequests,
		documentView:          view,
		firstEffectRevisions:  plan.Revisions(),
		facts:                 plan.Facts(),
		authorityFingerprint:  fingerprint,
	}, nil
}

func (approved applyAuthorityEvidence) coversRemainder(current applyAuthorityEvidence) (bool, error) {
	if operationplan.FactsCover(approved.facts, current.facts) {
		return true, nil
	}
	if !approved.documentView.CoversProjection(current.documentView) {
		return false, nil
	}
	before, err := approved.documentView.Fingerprint()
	if err != nil {
		return false, err
	}
	after, err := current.documentView.Fingerprint()
	if err != nil {
		return false, err
	}
	return operationplan.FactsCoverProjectedRegistryView(approved.facts, current.facts, before, after), nil
}
