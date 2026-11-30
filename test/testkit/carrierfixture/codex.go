package carrierfixture

import (
	"testing"

	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	lock "github.com/isty2e/daem/internal/realization/lock"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/target"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

// CodexRecord admits a real global plugin contract for persistence tests.
func CodexRecord(t *testing.T, name string) lock.LockedSubjectContract {
	t.Helper()
	input := name + "@official"
	source, err := desiredextension.NewSourceRef(desiredextension.SourceKindMarketplace, input)
	if err != nil {
		t.Fatal(err)
	}
	extension, err := desiredextension.New(desiredextension.Spec{
		Name: name, Carrier: desiredextension.CarrierCodexPlugin,
		Target: target.TargetCodex, Scope: target.ScopeGlobal, Source: source,
	})
	if err != nil {
		t.Fatal(err)
	}
	subject, err := extensiontopology.Relation(extension)
	if err != nil {
		t.Fatal(err)
	}
	key, err := hostrelation.NewSubjectKey(input)
	if err != nil {
		t.Fatal(err)
	}
	record, err := lock.NewDelegatedRelationCarrierContract(extension.ID(), extension.CarrierKey(), subject, key)
	if err != nil {
		t.Fatal(err)
	}
	return record
}
