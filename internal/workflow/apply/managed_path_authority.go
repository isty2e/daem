package apply

import (
	"os"

	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

type managedPathFingerprintFacts struct {
	Kind                     reconcile.ManagedPathDecisionKind
	Subject                  topology.SubjectID `json:"-"`
	Placement                string
	Consumers                []string
	Uses, PreviousUses       []reconcile.PathUse
	MoveSources              []string
	RequiresExplicitAdoption bool
	Scope                    string
	Destination              string
	DesiredHash              string
	LiveHash                 string
	ContentKind              realization.PathProjectionContentKind
	PlacementMode            realization.PathProjectionMode
	Reason                   reconcile.ActionReason
	Detail                   string
	Previous                 *managedPathPreviousFingerprintFacts
	RetiresAbsentPrevious    bool        `json:",omitempty"`
	ScriptTakeoverMode       os.FileMode `json:",omitempty"`
}

type managedPathPreviousFingerprintFacts struct {
	ObservedTreeHash   string `json:",omitempty"`
	RetainInstallation bool   `json:",omitempty"`
	Subject            string
	Consumers          []string
	Scope              string
	Destination        string
	ContentHash        string
	ContentKind        realization.PathProjectionContentKind
}

func managedPathFingerprintRows(decisions []reconcile.ManagedPathDecision) []managedPathFingerprintFacts {
	rows := make([]managedPathFingerprintFacts, 0, len(decisions))
	for _, decision := range decisions {
		row := managedPathFingerprintFacts{
			Kind: decision.Kind(), Subject: decision.Subject(), Consumers: targetValues(decision.ConsumerTargets()),
			Placement: decision.Subject().String(), Uses: decision.Uses(), PreviousUses: decision.PreviousUses(),
			RequiresExplicitAdoption: decision.RequiresExplicitAdoption(),
			Scope:                    string(decision.Scope()), Destination: decision.Destination().String(),
			DesiredHash: string(decision.DesiredHash()), LiveHash: string(decision.LiveHash()),
			ContentKind: decision.ContentKind(), PlacementMode: decision.PlacementMode(),
			Reason: decision.Reason(), Detail: decision.Detail(),
			RetiresAbsentPrevious: decision.RetiresAbsentPrevious(),
		}
		if script, ok := decision.Script(); ok && script.FileWork != nil && script.FileWork.Kind == reconcile.ScriptAdopt {
			row.ScriptTakeoverMode = decision.LiveFileMode()
		}
		for _, source := range decision.MoveSources() {
			row.MoveSources = append(row.MoveSources, source.String())
		}
		if previous, present := decision.PreviousState(); present {
			row.Previous = &managedPathPreviousFingerprintFacts{
				RetainInstallation: previous.RetainsInstallation(),
				Subject:            previous.Subject().String(), Consumers: targetValues(previous.ConsumerTargets()),
				Scope: string(previous.Scope()), Destination: previous.Destination().String(),
				ContentHash: string(previous.ContentHash()), ContentKind: previous.ContentKind(),
			}
			if decision.PreviousLiveHash() != previous.ContentHash() {
				row.Previous.ObservedTreeHash = string(decision.PreviousLiveHash())
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func targetValues(values []target.Target) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, string(value))
	}
	return result
}
