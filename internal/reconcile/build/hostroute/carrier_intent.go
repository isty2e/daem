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
		declarations.records = append(declarations.records, carrierDeclaration{intent: record, contract: contract})
	}
	return declarations, nil
}

type CarrierDeclarations struct {
	records []carrierDeclaration
}

type carrierDeclaration struct {
	intent   carrierRelationRecord
	contract lock.LockedSubjectContract
}

// NewCarrierIntents returns the planning facts and, separately, the contracts
// the host adapter can observe. A missing or stale proof blocks the declaration
// without hiding it or requesting an observation for it.
func NewCarrierIntents(locked []lock.LockedSubjectContract, declarations CarrierDeclarations) (CarrierIntents, []lock.LockedSubjectContract, error) {
	var intents CarrierIntents
	var observable []lock.LockedSubjectContract
	for _, contract := range locked {
		record, ok, err := newCarrierRelationRecord(contract)
		if err != nil {
			return CarrierIntents{}, nil, err
		}
		if ok && record.Identity().Planning().Intent == profile.LockedIntent {
			intents.records = append(intents.records, record)
			observable = append(observable, contract)
		}
	}
	for _, declaration := range declarations.records {
		record := declaration.intent
		if record.Identity().Planning().Intent != profile.DeclaredIntent {
			return CarrierIntents{}, nil, fmt.Errorf("expected a declaration-driven carrier relation")
		}
		intents.records = append(intents.records, record)
		if record.lockBlock == reconciliation.ReasonNone {
			observable = append(observable, declaration.contract)
		}
	}
	return intents, observable, nil
}

// Adoption requires a current proof for every requested observation, even
// for normally lock-driven carriers.
func (declarations CarrierDeclarations) Adoption() (CarrierIntents, error) {
	var intents CarrierIntents
	for _, declaration := range declarations.records {
		if declaration.intent.lockBlock != reconciliation.ReasonNone {
			return CarrierIntents{}, fmt.Errorf("extension %q requires a current lock; run daem lock", declaration.contract.EntityID())
		}
		intents.records = append(intents.records, declaration.intent)
	}
	return intents, nil
}

func newCarrierRelationRecord(contract lock.LockedSubjectContract) (carrierRelationRecord, bool, error) {
	install, ok, err := durablecarrier.BindInstall(contract)
	if err != nil || !ok {
		return carrierRelationRecord{}, false, err
	}
	observe, hasObserve := contract.OperationContract(lock.OperationObserve)
	policy, err := carrierRelationObservationPolicy(install.Operation(), observe, hasObserve)
	if err != nil {
		return carrierRelationRecord{}, false, err
	}
	return carrierRelationRecord{InstallBinding: install, observationPolicy: policy}, true, nil
}

func (intents CarrierIntents) selected(targets reconciliation.SelectedTargets) []carrierRelationRecord {
	var records []carrierRelationRecord
	for _, record := range intents.records {
		if targets.Contains(record.Identity().Target()) {
			records = append(records, record)
		}
	}
	return records
}

func carrierRelationObservationPolicy(
	install lock.OperationContract,
	observe lock.OperationContract,
	hasObserve bool,
) (reconciliation.RelationObservationPolicy, error) {
	switch {
	case hasObserve &&
		observe.Verification() == lock.VerificationHostRelation &&
		install.Verification() == lock.VerificationHostRelation:
		return reconciliation.ObservationRequireCurrent, nil
	case !hasObserve && install.Verification() == lock.VerificationInsufficient:
		return reconciliation.ObservationAttemptWhenUnsupported, nil
	default:
		return "", fmt.Errorf(
			"carrier relation install/observe contract shape is unsupported: has_observe=%t observe_verification=%q install_verification=%q",
			hasObserve,
			observe.Verification(),
			install.Verification(),
		)
	}
}
