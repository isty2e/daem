package hostroute

import (
	"fmt"

	lock "github.com/isty2e/daem/internal/realization/lock"
	reconciliation "github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

// CarrierIntents separates the current Codex declaration from the lock proof
// needed to act on it. Other carrier families retain their lock-based planning.
type CarrierIntents struct {
	records []carrierRelationRecord
}

// NewCarrierIntents uses normalized Codex declarations, not old lock rows, as
// desired work. A declaration with missing or stale lock evidence stays visible
// but cannot admit a route.
func NewCarrierIntents(locked lock.File, codex []lock.LockedSubjectContract) (CarrierIntents, error) {
	var intents CarrierIntents
	for _, contract := range locked.Locked.Subjects() {
		record, ok, err := newCarrierRelationRecord(contract)
		if err != nil {
			return CarrierIntents{}, err
		}
		if !ok {
			continue
		}
		if record.relation.Target() != target.TargetCodex {
			intents.records = append(intents.records, record)
		}
	}
	for _, expected := range codex {
		record, ok, err := newCarrierRelationRecord(expected)
		if err != nil {
			return CarrierIntents{}, err
		}
		if !ok || record.relation.Target() != target.TargetCodex {
			return CarrierIntents{}, fmt.Errorf("Codex carrier intent requires a normalized Codex relation")
		}
		contract, present := locked.Locked.Subject(expected.SubjectID())
		switch {
		case !present:
			record.lockBlock = reconciliation.ReasonCarrierLockMissing
		case !contract.Equal(expected):
			record.lockBlock = reconciliation.ReasonCarrierLockStale
		}
		intents.records = append(intents.records, record)
	}
	return intents, nil
}

func NewAdoptionIntents(locked lock.File, expected []lock.LockedSubjectContract) (CarrierIntents, error) {
	var intents CarrierIntents
	for _, contract := range expected {
		current, present := locked.Locked.Subject(contract.SubjectID())
		if !present || !current.Equal(contract) {
			return CarrierIntents{}, fmt.Errorf("extension %q requires a current lock; run daem lock", contract.EntityID())
		}
		record, ok, err := newCarrierRelationRecord(current)
		if err != nil {
			return CarrierIntents{}, err
		}
		if !ok {
			return CarrierIntents{}, fmt.Errorf("extension %q has no carrier relation", contract.EntityID())
		}
		intents.records = append(intents.records, record)
	}
	return intents, nil
}

func newCarrierRelationRecord(contract lock.LockedSubjectContract) (carrierRelationRecord, bool, error) {
	_, ok, err := lock.DelegatedRelationCarrier(contract)
	if err != nil || !ok {
		return carrierRelationRecord{}, false, err
	}
	realization, _ := contract.Realization()
	relation, _ := realization.DelegatedRelation()
	return carrierRelationRecord{contract: contract, relation: relation}, true, nil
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

// ObservableContracts returns the current declarations with usable lock proofs.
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
