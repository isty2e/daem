package piorder_test

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	observepipackage "github.com/isty2e/daem/internal/assurance/observe/pipackage"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/observe/relation/piorder"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/target"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

func TestLoadedPiOrderMatchesLiveObservationAndKeepsContextThroughVerification(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			root := t.TempDir()
			commandRoot, home := filepath.Join(root, "project"), filepath.Join(root, "captured-home")
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			settingsBase := filepath.Join(commandRoot, ".pi")
			if scope == target.ScopeGlobal {
				settingsBase = filepath.Join(root, "agent")
			}
			storedA, err := filepath.Rel(settingsBase, filepath.Join(commandRoot, "packages", "a"))
			if err != nil {
				t.Fatal(err)
			}
			storedB, err := filepath.Rel(settingsBase, filepath.Join(home, "b"))
			if err != nil {
				t.Fatal(err)
			}
			content := []byte(`{"packages":[ {"source":` + strconv.Quote(storedB) + `,"opaque":{"enabled":true}}, "npm:foreign@1", ` + strconv.Quote(storedA) + ` ],"theme":"day"}`)
			loaded, liveInput := loadedOrderFixture(t, scope, settingsBase, commandRoot, home,
				[]orderSpec{{id: "a", source: "./packages/a"}, {id: "b", source: "~/b"}}, aggregate.ExistingDocument(content))
			writeSettingsBytes(t, filepath.Join(settingsBase, "settings.json"), content)
			live, err := readFixtureOrder(liveInput)
			if err != nil {
				t.Fatal(err)
			}
			observation, err := piorder.ReconstructOrder(loaded)
			if err != nil {
				t.Fatal(err)
			}
			if !observation.SelectedSequence().SameMutation(live.SelectedSequence()) || !observation.OriginalDocument().Equal(live.OriginalDocument()) || observation.SettingsPath() != live.SettingsPath() {
				t.Fatal("loaded observation disagrees with the live settings")
			}
			want := completedOrder(t, observation)
			for _, liveHome := range []string{filepath.Join(root, "changed-home"), ""} {
				t.Setenv("HOME", liveHome)
				t.Setenv("USERPROFILE", liveHome)
				rebuilt, err := piorder.ReconstructOrder(loaded)
				if err != nil {
					t.Fatalf("reconstruction used ambient home: %v", err)
				}
				if !completedOrder(t, rebuilt).Equal(want) {
					t.Fatal("reconstruction used ambient home")
				}
			}
			loaded.Relations[0] = observerelation.CorrelationKey{}
			if !observation.SameSelection(live) {
				t.Fatal("caller relation-slice mutation changed immutable observation")
			}
		})
	}
}

func TestLoadedPiOrderPreservesDocumentAndPackagePresenceWithoutReadingAFile(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	for _, test := range []struct {
		name     string
		document aggregate.Document
	}{
		{"absent document", aggregate.AbsentDocument()},
		{"absent array", aggregate.ExistingDocument([]byte(`{"theme":"day"}`))},
		{"empty array", aggregate.ExistingDocument([]byte(`{"packages":[],"theme":"day"}`))},
	} {
		t.Run(test.name, func(t *testing.T) {
			input, _ := loadedOrderFixture(t, target.ScopeProject, filepath.Join(root, "never-created", ".pi"), root, home,
				[]orderSpec{{id: "a", source: "npm:a@1"}, {id: "b", source: "npm:b@1"}}, test.document)
			t.Setenv("HOME", "")
			t.Setenv("USERPROFILE", "")
			observation, err := piorder.ReconstructOrder(input)
			if err != nil {
				t.Fatal(err)
			}
			if !completedOrder(t, observation).Equal(test.document) {
				t.Fatal("ordering changed document or package array presence")
			}
		})
	}
}

func TestLoadedPiOrderRejectsAmbientIncompleteAndUnboundedInput(t *testing.T) {
	root := t.TempDir()
	input, _ := loadedOrderFixture(t, target.ScopeProject, filepath.Join(root, ".pi"), root, root,
		[]orderSpec{{id: "a", source: "npm:a@1"}, {id: "b", source: "npm:b@1"}}, aggregate.ExistingDocument([]byte(`{"packages":["npm:b@1","npm:a@1"]}`)))
	badContext := input
	badContext.SettingsContext = extensiontopology.LocalSourceContext{}
	badCommand := input
	badCommand.CommandContext = extensiontopology.LocalSourceContext{}
	liveRelation := input
	liveRelation.Relations = []observerelation.CorrelationKey{{}}
	wrongScope := input
	wrongScope.Scope = target.ScopeGlobal
	missingCapability := input
	missingCapability.Capability = profile.ExtensionOrderCapability{}
	for _, bad := range []piorder.LoadedOrderInput{badContext, badCommand, liveRelation, wrongScope, missingCapability} {
		if observation, err := piorder.ReconstructOrder(bad); err == nil || observation.SelectedSequence().Projection().Validate() == nil {
			t.Fatal("incomplete or ambient input returned a valid observation")
		}
	}
	for _, content := range []string{
		`{"packages":["npm:a@1","npm:a@2"]}`, `{"packages":[],"packages":[]}`, `[]`,
		`{"packages":["npm:a@1",]}`, `{"packages":[]}//comment`,
		`{"deep":` + strings.Repeat("[", 33) + "0" + strings.Repeat("]", 33) + "}",
		`{"packages":[],"padding":"` + strings.Repeat("x", piorder.MaximumSettingsBytes) + `"}`,
	} {
		bad := input
		bad.Document = aggregate.ExistingDocument([]byte(content))
		if observation, err := piorder.ReconstructOrder(bad); err == nil || observation.SelectedSequence().Projection().Validate() == nil {
			t.Fatal("invalid or oversized loaded settings returned a valid observation")
		}
	}
	observation, err := piorder.ReconstructOrder(input)
	if err != nil {
		t.Fatal(err)
	}
	oversized := []byte(`{"packages":["npm:a@1","npm:b@1"],"padding":"` + strings.Repeat("x", piorder.MaximumSettingsBytes) + `"}`)
	if err := observation.VerifySelectedExpected(observation.SelectedSequence(), aggregate.ExistingDocument(oversized)); err == nil {
		t.Fatal("post-observation bypassed the existing settings byte bound")
	}
}

func TestLoadedPiOrderRefusesOtherCarrierAndIncompleteMembership(t *testing.T) {
	root := t.TempDir()
	input, _ := loadedOrderFixture(t, target.ScopeProject, filepath.Join(root, ".pi"), root, root,
		[]orderSpec{{id: "a", source: "npm:a"}}, aggregate.ExistingDocument([]byte(`{"packages":["npm:a"]}`)))
	for _, test := range []struct {
		carrier    desiredextension.Carrier
		membership profile.SequenceMembershipContract
	}{
		{desiredextension.CarrierOpenCodePlugin, profile.CompleteClassMembership},
		{desiredextension.CarrierPiPackage, profile.LoadedClassSubset},
	} {
		capability, err := profile.NewExtensionOrderCapability(profile.ExtensionOrderCapabilityInput{
			Carrier: test.carrier, Scope: input.Scope, ClassID: input.Capability.ClassID(),
			MemberIdentityContract: input.Capability.MemberIdentityContract(), SequenceMembership: test.membership,
			NativeSequences: input.Capability.NativeSequences(), RuntimeMeaning: input.Capability.RuntimeMeaning(),
		})
		if err != nil {
			t.Fatal(err)
		}
		bad := input
		bad.Capability = capability
		if observation, err := piorder.ReconstructOrder(bad); err == nil || observation.SelectedSequence().Projection().Validate() == nil {
			t.Fatal("another semantic contract became a Pi loaded observation")
		}
	}
}

func loadedOrderFixture(t *testing.T, scope target.Scope, settingsBase, commandRoot, home string, specs []orderSpec, document aggregate.Document) (piorder.LoadedOrderInput, settingsOrderFixture) {
	t.Helper()
	live := mustOrderInput(t, observepipackage.SettingsInput{
		Scope: scope, ConfigRoot: settingsBase, ProjectRoot: filepath.Dir(settingsBase), WorkDir: commandRoot,
	}, commandRoot, scope, specs)
	settingsContext, err := extensiontopology.NewLocalSourceContext(settingsBase, home)
	if err != nil {
		t.Fatal(err)
	}
	commandContext, err := extensiontopology.NewLocalSourceContext(commandRoot, home)
	if err != nil {
		t.Fatal(err)
	}
	loaded := live.LoadedOrderInput
	loaded.CommandContext = commandContext
	loaded.SettingsContext = settingsContext
	loaded.Document = document
	return loaded, live
}
