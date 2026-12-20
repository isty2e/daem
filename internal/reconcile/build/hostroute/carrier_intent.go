package hostroute

import (
	"fmt"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile"
	reconciliation "github.com/isty2e/daem/internal/reconcile"
)

// CarrierIntents holds desired relations separately from the evidence to act.
type CarrierIntents struct {
	records []carrierRelationRecord
}

// BindCarrierDeclarations captures the proof for each exact request. The lock
// cannot introduce another request or substitute an older version of one.
func BindCarrierDeclarations(locked lock.File, expected []lock.LockedSubjectContract) (CarrierDeclarations, error) {
	var declarations CarrierDeclarations
	for _, contract := range expected {
		record, ok, err := newCarrierRelationRecord(contract)
		if err != nil {
			return CarrierDeclarations{}, err
		}
		if !ok {
			return CarrierDeclarations{}, fmt.Errorf("extension %q has no carrier relation", contract.EntityID())
		}
		current, present := locked.Locked.Subject(contract.SubjectID())
		switch {
		case !present:
			record.lockBlock = reconciliation.ReasonCarrierLockMissing
		case !current.Equal(contract):
			record.lockBlock = reconciliation.ReasonCarrierLockStale
		}
		declarations.records = append(declarations.records, record)
	}
	return declarations, nil
}

type CarrierDeclarations struct {
	records []carrierRelationRecord
}

// NewCarrierIntents uses the ordinary intent basis of each profile. A missing
// or stale proof blocks the declaration, not its display.
func NewCarrierIntents(locked []lock.LockedSubjectContract, declarations CarrierDeclarations) (CarrierIntents, error) {
	var intents CarrierIntents
	for _, contract := range locked {
		record, ok, err := newCarrierRelationRecord(contract)
		if err != nil {
			return CarrierIntents{}, err
		}
		if ok && record.identity.Planning().Intent == profile.LockedIntent {
			intents.records = append(intents.records, record)
		}
	}
	for _, record := range declarations.records {
		if record.identity.Planning().Intent != profile.DeclaredIntent {
			return CarrierIntents{}, fmt.Errorf("expected a declaration-driven carrier relation")
		}
		intents.records = append(intents.records, record)
	}
	return intents, nil
}

// Adoption requires a current proof even for normally lock-driven carriers.
func (declarations CarrierDeclarations) Adoption() (CarrierIntents, error) {
	for _, record := range declarations.records {
		if record.lockBlock != reconciliation.ReasonNone {
			return CarrierIntents{}, fmt.Errorf("extension %q requires a current lock; run daem lock", record.contract.EntityID())
		}
	}
	return CarrierIntents{records: declarations.records}, nil
}

func newCarrierRelationRecord(contract lock.LockedSubjectContract) (carrierRelationRecord, bool, error) {
	identity, ok, err := durablecarrier.ManagedCarrierIdentityFromLockedRecord(contract)
	if err != nil || !ok {
		return carrierRelationRecord{}, false, err
	}
	realization, _ := contract.Realization()
	relation, _ := realization.DelegatedRelation()
	return carrierRelationRecord{contract: contract, relation: relation, identity: identity}, true, nil
}

func (intents CarrierIntents) selected(targets reconciliation.SelectedTargets) []carrierRelationRecord {
	var records []carrierRelationRecord
	for _, record := range intents.records {
		if targets.Contains(record.relation.Target()) {
			records = append(records, record)
		}
	}
	return records
}

// ObservableContracts returns the intended relations with usable lock proofs.
// Retained claims are separate observation inputs.
func (intents CarrierIntents) ObservableContracts() []lock.LockedSubjectContract {
	var contracts []lock.LockedSubjectContract
	for _, record := range intents.records {
		if record.lockBlock == reconciliation.ReasonNone {
			contracts = append(contracts, record.contract)
		}
	}
	return contracts
}
