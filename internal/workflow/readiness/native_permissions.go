package readiness

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type NativeClaimRefusalKind = configuration.NativeClaimRefusalKind

const (
	NativeClaimProjectGlobal = configuration.NativeClaimProjectGlobal
	NativeClaimPhysicalRole  = configuration.NativeClaimPhysicalRole
	NativeClaimScopeTransfer = configuration.NativeClaimScopeTransfer
)

type NativeClaimRefusal = setting.NativeClaimRefusal

type nativeClaimNamespace interface {
	Addresses() []aggregate.DocumentAddress
	GlobalLocations() []output.RootReference
	PhysicalRoles() []configuration.DocumentSpec
	RequireCompletePhysicalRules() error
}

func nativeClaimNamespaces(documents *journalpublication.NativeDocumentObservationBatch) map[aggregate.DocumentAddress]nativeClaimNamespace {
	result := make(map[aggregate.DocumentAddress]nativeClaimNamespace)
	index := func(namespace nativeClaimNamespace) {
		for _, address := range namespace.Addresses() {
			result[address] = namespace
		}
	}
	for _, namespace := range documents.Evidence().Namespaces() {
		index(namespace)
	}
	for _, unavailable := range documents.Evidence().UnavailableDocuments() {
		index(unavailable)
	}
	return result
}

func requireNativeSourcePermissions(sources []lockobserve.NativeSourceObservation, documents *journalpublication.NativeDocumentObservationBatch, before durable.Snapshot) error {
	byAddress := nativeClaimNamespaces(documents)
	history := recordedNativeFootprints(before)
	for _, source := range sources {
		if err := requireNativeProjectionPermissions(source.SourceContract(), source.Projections(), byAddress, history); err != nil {
			return err
		}
	}
	return nil
}

func requireNativeProjectionPermissions(source lock.LockedSubjectContract, projections []lock.LockedSubjectContract, byAddress map[aggregate.DocumentAddress]nativeClaimNamespace, history map[aggregate.DocumentAddress][]setting.ClaimUnit) error {
	if len(projections) == 0 {
		return nil
	}
	config, err := configurationRequest(source, projections)
	if err != nil {
		return err
	}
	return config.checkPermissions(byAddress, history, nil)
}

func checkPhysicalRules(namespace nativeClaimNamespace, address aggregate.DocumentAddress, blocks setting.Placements) error {
	if err := namespace.RequireCompletePhysicalRules(); err != nil {
		if blocks == nil {
			return err
		}
		reason := journalnamespace.InspectionFailure(err)
		if reason == "" {
			return err
		}
		blocks.RefuseDocument(address, reason)
	}
	return nil
}

func (config nativeConfiguration) checkPermissions(byAddress map[aggregate.DocumentAddress]nativeClaimNamespace, history map[aggregate.DocumentAddress][]setting.ClaimUnit, blocks setting.Placements) error {
	request := config.request
	if !request.Whole && len(config.values) == 0 {
		return nil
	}
	address := request.Document
	namespace, present := byAddress[address]
	if !present {
		return fmt.Errorf("native claim requires its observed document namespace")
	}
	if err := checkPhysicalRules(namespace, address, blocks); err != nil {
		return err
	}
	rules := setting.ClaimRules{Address: address, Global: namespace.GlobalLocations(), Roles: namespace.PhysicalRoles()}
	for _, alias := range namespace.Addresses() {
		rules.Previous = append(rules.Previous, history[alias]...)
	}
	id, _ := topologyprojection.EntityID(request.File)
	check := func(subject topology.SubjectID, footprint output.Footprint) error {
		refusal := rules.CheckNative(id.String(), request.Grammar, footprint)
		if refusal == nil {
			return nil
		}
		if blocks == nil {
			return refusal
		}
		blocks.RefuseClaim(setting.ClaimUnit{Subject: subject, Document: address, Footprint: footprint}, rules.Previous, refusal)
		return nil
	}
	if request.Whole {
		return check(request.File, output.WholePathFootprint())
	}
	for _, value := range config.values {
		if err := check(value.SubjectID(), value.Contribution().Footprint()); err != nil {
			return err
		}
	}
	return nil
}

func reportNativeRefusal(blocks setting.Placements, subject topology.SubjectID, refusal *NativeClaimRefusal) error {
	if blocks == nil {
		return refusal
	}
	blocks.Refuse(subject, refusal.Address(), setting.Finding{Reason: reconcile.ReasonDestinationConflict, Detail: refusal.Error()})
	return nil
}

func recordedNativeFootprints(before durable.Snapshot) map[aggregate.DocumentAddress][]setting.ClaimUnit {
	result := make(map[aggregate.DocumentAddress][]setting.ClaimUnit)
	for _, state := range before.ManagedAggregates() {
		previous := state.Contribution().Address()
		result[previous.Document()] = append(result[previous.Document()], setting.ClaimUnit{Subject: state.Subject(), Document: previous.Document(), Footprint: previous.Footprint()})
	}
	for _, state := range before.ManagedPaths() {
		for _, consumer := range state.ConsumerTargets() {
			address, err := aggregate.NewDocumentAddress(consumer, state.Scope(), state.Destination())
			if err == nil {
				result[address] = append(result[address], setting.ClaimUnit{Subject: state.Subject(), Document: address, Footprint: output.WholePathFootprint()})
			}
		}
	}
	return result
}

func requireNativeAggregatePermissions(desired []aggregate.SubjectContribution, documents *journalpublication.NativeDocumentObservationBatch) error {
	return checkAggregatePermissions(desired, nativeClaimNamespaces(documents), nil)
}

func checkAggregatePermissions(desired []aggregate.SubjectContribution, byAddress map[aggregate.DocumentAddress]nativeClaimNamespace, blocks setting.Placements) error {
	for _, item := range desired {
		address := item.Contribution().Address().Document()
		namespace, native := byAddress[address]
		if !native {
			continue
		}
		if err := checkPhysicalRules(namespace, address, blocks); err != nil {
			return err
		}
		rules := setting.ClaimRules{Address: address, Global: namespace.GlobalLocations()}
		if refusal := rules.CheckScope(item.SubjectID().String()); refusal != nil {
			if err := reportNativeRefusal(blocks, item.SubjectID(), refusal); err != nil {
				return err
			}
		}
	}
	return nil
}

func (sources nativeAssessmentSources) checkPlacements(desired []aggregate.SubjectContribution, before durable.Snapshot, inspect bool, blocks setting.Placements) error {
	if !inspect {
		return requireNativeAggregatePermissions(desired, sources.input.Documents)
	}
	for _, denied := range sources.input.Documents.Evidence().UnavailableDocuments() {
		switch denied.Reason() {
		case observe.DocumentProtectionUnknown, observe.DocumentLocationProtected, observe.DocumentOutsideAuthority:
			for _, address := range denied.Addresses() {
				blocks.RefuseDocument(address, denied.Reason())
			}
		}
	}
	namespaces := nativeClaimNamespaces(sources.input.Documents)
	history := recordedNativeFootprints(before)
	for _, config := range sources.configurations {
		if sources.input.Documents.Evidence().Unlocated(config.request.Document) {
			continue
		}
		if err := config.checkPermissions(namespaces, history, blocks); err != nil {
			return err
		}
	}
	return checkAggregatePermissions(desired, namespaces, blocks)
}
