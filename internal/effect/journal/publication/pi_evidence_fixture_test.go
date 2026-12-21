package publication

import (
	"encoding/json"
	"path/filepath"
	"testing"

	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/observe/relation/piorder"
	"github.com/isty2e/daem/internal/assurance/observe/relation/selecteddoc"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	hostsurfacecatalog "github.com/isty2e/daem/internal/hostsurface/catalog"
	"github.com/isty2e/daem/internal/realization/aggregate"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

func selectedPiDocument(t *testing.T, observation piorder.OrderObservation) selecteddoc.SelectedDocumentEdit {
	t.Helper()
	edit, err := selecteddoc.NewPiDocumentEdit(observation)
	if err != nil {
		t.Fatal(err)
	}
	return edit
}

func piEvidenceFixture(t *testing.T, scope target.Scope) (piorder.LoadedOrderInput, piorder.OrderObservation, aggregate.Document) {
	t.Helper()
	root := t.TempDir()
	command, home := filepath.Join(root, "command"), filepath.Join(root, "home")
	settingsBase := filepath.Join(command, ".pi")
	if scope == target.ScopeGlobal {
		settingsBase = filepath.Join(root, "agent")
	}
	commandContext, err := extensiontopology.NewLocalSourceContext(command, home)
	if err != nil {
		t.Fatal(err)
	}
	settingsContext, err := extensiontopology.NewLocalSourceContext(settingsBase, home)
	if err != nil {
		t.Fatal(err)
	}
	var relations []observerelation.CorrelationKey
	var members []hostrelation.RelationOrderMember
	for index, source := range []string{"./a", "~/b"} {
		name := []string{"a", "b"}[index]
		subject, err := topology.NewSubjectID(topology.SubjectHostRelation, "pi.package-carrier", name)
		if err != nil {
			t.Fatal(err)
		}
		sourceKey, err := hostrelation.NewSubjectKey(source)
		if err != nil {
			t.Fatal(err)
		}
		managed, err := hostrelation.NewManagedInstanceKey("host-relation:v1:" + name)
		if err != nil {
			t.Fatal(err)
		}
		expected, err := hostrelation.NewExpectedRelation(sourceKey, managed)
		if err != nil {
			t.Fatal(err)
		}
		key, err := observerelation.NewCorrelationKey(subject, expected)
		if err != nil {
			t.Fatal(err)
		}
		relations = append(relations, key)
		identity, err := piorder.HostLoadIdentityForContext(source, scope, commandContext)
		if err != nil {
			t.Fatal(err)
		}
		loadIdentity, err := hostrelation.NewHostLoadIdentity(identity)
		if err != nil {
			t.Fatal(err)
		}
		member, err := hostrelation.NewRelationOrderMember(subject, loadIdentity)
		if err != nil {
			t.Fatal(err)
		}
		members = append(members, member)
	}
	capability, found := hostsurfacecatalog.Product().ExtensionOrderCapability(target.TargetPi, scope, desiredextension.CarrierPiPackage)
	if !found {
		t.Fatal("Pi order fixture capability is unavailable")
	}
	constraint, err := hostrelation.NewRelationOrderConstraint(capability.ClassID(), capability.MemberIdentityContract(), capability.RuntimeMeaning(), members)
	if err != nil {
		t.Fatal(err)
	}
	storedA, err := filepath.Rel(settingsBase, filepath.Join(command, "a"))
	if err != nil {
		t.Fatal(err)
	}
	storedB, err := filepath.Rel(settingsBase, filepath.Join(home, "b"))
	if err != nil {
		t.Fatal(err)
	}
	quotedA, err := json.Marshal(storedA)
	if err != nil {
		t.Fatal(err)
	}
	quotedB, err := json.Marshal(storedB)
	if err != nil {
		t.Fatal(err)
	}
	input := piorder.LoadedOrderInput{
		Scope: scope, Capability: capability, CommandContext: commandContext, SettingsContext: settingsContext, Constraint: constraint, Relations: relations,
		Document: aggregate.ExistingDocument([]byte(`{"packages":[{"source":` + string(quotedB) + `,"opaque":{"User-Key":null}},"npm:foreign@1",` + string(quotedA) + `],"theme":"day"}`)),
	}
	observation, err := piorder.ReconstructOrder(input)
	if err != nil {
		t.Fatal(err)
	}
	if !observation.SelectedSequence().Changed() {
		t.Fatal("fixture did not establish real fixed-slot order work")
	}
	want := aggregate.ExistingDocument([]byte(`{"packages":[` + string(quotedA) + `,"npm:foreign@1",{"source":` + string(quotedB) + `,"opaque":{"User-Key":null}}],"theme":"day"}`))
	return input, observation, want
}
