package piorder

import (
	"fmt"

	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	"github.com/isty2e/daem/internal/realization/profile"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/topology"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

type orderSelection struct {
	commandContext  extensiontopology.LocalSourceContext
	settingsContext extensiontopology.LocalSourceContext
	constraint      hostrelation.RelationOrderConstraint
	capability      profile.ExtensionOrderCapability
	relations       []observerelation.CorrelationKey // In constraint member order.
	bySource        map[string]int                   // Exact settings spelling to member index.
}

func newOrderSelection(input LoadedOrderInput) (orderSelection, error) {
	scope, constraint, relations, capability := input.Scope, input.Constraint, input.Relations, input.Capability
	if err := constraint.Validate(); err != nil {
		return orderSelection{}, fmt.Errorf("Pi package order constraint: %w", err)
	}
	if err := capability.Validate(); err != nil {
		return orderSelection{}, err
	}
	if capability.Carrier() != desiredextension.CarrierPiPackage || capability.Scope() != scope ||
		capability.SequenceMembership() != profile.CompleteClassMembership {
		return orderSelection{}, fmt.Errorf("Pi package order requires its scoped complete-membership capability")
	}
	if constraint.ClassID() != capability.ClassID() ||
		constraint.MemberIdentityContract() != capability.MemberIdentityContract() ||
		constraint.RuntimeMeaning() != capability.RuntimeMeaning() {
		return orderSelection{}, fmt.Errorf(
			"Pi package order constraint does not match the %s profile capability",
			scope,
		)
	}
	if len(capability.PhysicalSequenceIDs()) != 1 {
		return orderSelection{}, fmt.Errorf("Pi %s package order requires one physical sequence", scope)
	}

	bySubject := make(map[topology.SubjectID]observerelation.CorrelationKey, len(relations))
	for index, relation := range relations {
		if err := relation.Validate(); err != nil {
			return orderSelection{}, fmt.Errorf("Pi order relation[%d]: %w", index, err)
		}
		subject := relation.Subject()
		if _, duplicate := bySubject[subject]; duplicate {
			return orderSelection{}, fmt.Errorf(
				"Pi package order relation subject %q appears more than once",
				subject,
			)
		}
		bySubject[subject] = relation
	}

	selection := orderSelection{
		commandContext: input.CommandContext, settingsContext: input.SettingsContext,
		constraint: constraint, capability: capability,
		relations: make([]observerelation.CorrelationKey, 0, constraint.MemberCount()),
		bySource:  make(map[string]int, len(relations)),
	}
	for index, member := range constraint.Members() {
		relation, present := bySubject[member.Subject()]
		if !present {
			return orderSelection{}, fmt.Errorf(
				"Pi package order member[%d] subject %q has no exact relation",
				index,
				member.Subject(),
			)
		}
		stored, loadIdentity, err := selection.settingsIdentity(relation)
		if err != nil {
			return orderSelection{}, fmt.Errorf(
				"derive Pi package order member[%d] identity: %w",
				index,
				err,
			)
		}
		if loadIdentity != member.HostLoadIdentity() {
			return orderSelection{}, fmt.Errorf(
				"Pi package order member[%d] host load identity %q does not match relation identity %q",
				index,
				member.HostLoadIdentity(),
				loadIdentity,
			)
		}
		if previous, duplicate := selection.bySource[stored]; duplicate {
			return orderSelection{}, fmt.Errorf("Pi package order subjects %q and %q map to exact stored source %q", selection.relations[previous].Subject(), relation.Subject(), stored)
		}
		selection.bySource[stored] = index
		selection.relations = append(selection.relations, relation)
		delete(bySubject, member.Subject())
	}
	if len(bySubject) != 0 {
		return orderSelection{}, fmt.Errorf("Pi package order contains relations outside its constraint")
	}
	return selection, nil
}

func normalizedOrderRows(
	selection orderSelection,
	inventory settingsImage,
) ([]observerelation.ObservedRelationRow, error) {
	rows := make([]observerelation.ObservedRelationRow, 0, len(inventory.sources))
	for index, source := range inventory.sources {
		identity, err := HostLoadIdentityForContext(source, selection.capability.Scope(), selection.settingsContext)
		if err != nil {
			return nil, fmt.Errorf("parse Pi settings package source[%d]: %w", index, err)
		}
		loadIdentity, err := hostrelation.NewHostLoadIdentity(identity)
		if err != nil {
			return nil, fmt.Errorf(
				"normalize Pi package order row[%d] identity: %w",
				index,
				err,
			)
		}
		member, exact := selection.bySource[source]
		var row observerelation.ObservedRelationRow
		if exact {
			row, err = observerelation.NewCorrelatedObservedRelationRow(loadIdentity, selection.relations[member].Subject())
		} else {
			row, err = observerelation.NewObservedRelationRow(loadIdentity)
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func newObservedOrderSequence(
	selection orderSelection,
	rows []observerelation.ObservedRelationRow,
	revisionValue string,
) (observerelation.ObservedRelationSequence, error) {
	sequenceIDs := selection.capability.PhysicalSequenceIDs()
	authority, err := observerelation.NewSequenceAuthority(
		"pi:" + string(selection.capability.Scope()) + ":settings.packages",
	)
	if err != nil {
		return observerelation.ObservedRelationSequence{}, err
	}
	revision, err := observerelation.NewSequenceRevision(revisionValue)
	if err != nil {
		return observerelation.ObservedRelationSequence{}, err
	}
	return observerelation.NewObservedRelationSequence(
		selection.capability.ClassID(),
		sequenceIDs[0],
		authority,
		revision,
		rows,
	)
}
