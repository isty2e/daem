package clipresent

import (
	"os"

	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func planJSONAggregateAction(decision reconcile.AggregateSubjectDecision) (planJSONAction, error) {
	contentPath, keyPath, err := aggregateJSONAddress(decision.Subject(), decision.Contract().Address())
	if err != nil {
		return planJSONAction{}, err
	}
	resourceID, resourceValue := planJSONEntityResource(decision.Subject())
	row := planJSONAction{
		Kind: aggregatePublicKind(decision), Reason: string(decision.Reason()),
		Subject: planJSONSubjectFor(decision.Subject()), Target: string(decision.Target()),
		Scope: string(decision.Scope()), Destination: decision.Destination().String(),
		ContentPath: contentPath, KeyPath: keyPath, Detail: decision.Detail(), ResourceID: resourceID, Resource: resourceValue,
	}
	if decision.Reason() != reconcile.ReasonMissingLock {
		document := decision.Contract().Address().Document()
		row.Projection = &planJSONProjection{
			Target: string(document.Target()), Scope: string(document.Scope()),
			ConfigPath: document.AggregateRoot().String(), ContentPath: contentPath, KeyPath: keyPath,
		}
	}
	if previous, present := decision.PreviousContribution(); present {
		previousPath, previousKey, err := aggregateJSONAddress(decision.Subject(), previous.Address())
		if err != nil {
			return planJSONAction{}, err
		}
		row.PreviousState = &planJSONPreviousState{
			Subject: planJSONSubjectFor(decision.Subject()), Target: string(previous.Target()),
			Scope: string(previous.Scope()), Destination: previous.AggregateRoot().String(),
			ContentPath: previousPath, KeyPath: previousKey, ContentHash: string(artifact.HashFileContent([]byte(previous.CanonicalContribution()))),
		}
	}
	return row, nil
}

func pathUseRows(uses []reconcile.PathUse) []planJSONPathUse {
	var rows []planJSONPathUse
	for _, use := range uses {
		rows = append(rows, planJSONPathUse{
			Target: string(use.Target), Selected: use.Selected, Requested: use.Requested,
			Recorded: use.Recorded, Exclusion: string(use.Exclusion),
		})
	}
	return rows
}

func planJSONManagedPathAction(decision reconcile.ManagedPathDecision) planJSONAction {
	resourceID, resourceValue := planJSONEntityResource(decision.Subject())
	row := planJSONAction{
		Kind: managedPathPublicKind(decision), Reason: string(decision.Reason()),
		Subject: planJSONSubjectFor(decision.Subject()), Targets: targetStrings(decision.ConsumerTargets()),
		Scope: string(decision.Scope()), Destination: decision.Destination().String(),
		PlacementMode: string(decision.PlacementMode()), ContentKind: string(decision.ContentKind()),
		PermissionPolicy: string(decision.PermissionPolicy()),
		planJSONPathParticipation: planJSONPathParticipation{
			Uses:                     pathUseRows(decision.Uses()),
			PreviousUses:             pathUseRows(decision.PreviousUses()),
			RequiresExplicitAdoption: decision.RequiresExplicitAdoption(),
		},
		RemovesAdditionalEntries: decision.RemovesAdditionalEntries(),
		DesiredHash:              string(decision.DesiredHash()), LiveHash: string(decision.LiveHash()), Detail: decision.Detail(),
		ResourceID: resourceID, Resource: resourceValue,
	}
	for _, source := range decision.MoveSources() {
		row.MoveSources = append(row.MoveSources, planJSONSubjectFor(source))
	}
	if decision.ContentKind() == realization.PathProjectionFile && decision.PermissionPolicy() != realization.PathPermissionsNone &&
		decision.Kind() != reconcile.ManagedPathRetireAbsent && decision.Kind() != reconcile.ManagedPathHandoff {
		row.DesiredFileMode = fileModeJSONPointer(decision.DesiredFileMode())
	}
	if decision.ContentKind() == realization.PathProjectionFile && decision.LiveHash() != "" {
		row.LiveFileMode = fileModeJSONPointer(decision.LiveFileMode())
	}
	if safety, ok := managedPathSafetyState(decision); ok {
		row.Safety = safety
	}
	if previous, present := decision.PreviousState(); present {
		previousResourceID, previousResource := planJSONEntityResource(previous.Subject())
		row.PreviousState = &planJSONPreviousState{
			Subject: planJSONSubjectFor(previous.Subject()), Targets: targetStrings(previous.ConsumerTargets()),
			Scope: string(previous.Scope()), Destination: previous.Destination().String(),
			ContentHash: string(previous.ContentHash()), ContentKind: string(previous.ContentKind()),
			PermissionPolicy: string(previous.PermissionPolicy()),
			ResourceID:       previousResourceID, Resource: previousResource,
		}
		if previous.PermissionPolicy() == realization.PathPermissionsExact {
			row.PreviousState.FileMode = fileModeJSONPointer(previous.FileMode())
		}
	}
	return row
}

func fileModeJSONPointer(fileMode os.FileMode) *uint32 {
	value := uint32(fileMode.Perm())
	return &value
}

func planJSONEntityResource(subject topology.SubjectID) (string, *planJSONResource) {
	entityID, ok := topologyprojection.EntityID(subject)
	if !ok {
		entityID, _, ok = topologyprojection.AgentConfigKeyIdentity(subject)
	}
	if !ok {
		return "", nil
	}
	value := &planJSONResource{Kind: ResourceKindName(entityID.Kind()), Name: entityID.Name()}
	return ResourceReference(entityID.Kind(), entityID.Name()), value
}

func targetStrings(values []target.Target) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, string(value))
	}
	return result
}
