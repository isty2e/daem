package setting

import (
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
)

// CarrierWrite identifies an actual command or direct removal. A retained
// claim or an already-satisfied relation does not imply a host write.
type CarrierWrite struct {
	Identity  durablecarrier.ManagedCarrierIdentity
	Operation lock.OperationKind
	Actuation lock.ActuationKind
}

// CarrierWrites includes possible installs after a handoff, but only the
// removals scheduled in the current phase.
func CarrierWrites(reserved []reconcile.RelationAction, removals []carrierabsence.Action) []CarrierWrite {
	var writes []CarrierWrite
	for _, action := range reserved {
		if action.InvokesHostRoute() {
			writes = append(writes, CarrierWrite{action.CarrierIdentity(), lock.OperationInstall, lock.ActuationDelegatedHostRoute})
		}
	}
	for _, removal := range removals {
		identity := removal.Claim().Identity()
		switch {
		case removal.InvokesHostRoute():
			writes = append(writes, CarrierWrite{identity, lock.OperationRemove, lock.ActuationDelegatedHostRoute})
		case removal.MutatesDirectProjection():
			writes = append(writes, CarrierWrite{identity, lock.OperationRemove, lock.ActuationDirectProjection})
		}
	}
	return writes
}
