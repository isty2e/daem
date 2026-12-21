package piorder_test

import (
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/observe/relation/piorder"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/target"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

func TestOrderSelectionComparisonSeparatesIntentFromObservedContent(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	input, _ := loadedOrderFixture(t, target.ScopeProject, filepath.Join(root, ".pi"), root, home,
		[]orderSpec{{id: "a", source: "npm:a"}, {id: "b", source: "npm:b"}},
		aggregate.ExistingDocument([]byte(`{"packages":["npm:b","npm:a"],"theme":"day"}`)))
	before, err := piorder.ReconstructOrder(input)
	if err != nil {
		t.Fatal(err)
	}
	input.Document = aggregate.ExistingDocument([]byte(`{"packages":["npm:a","npm:foreign","npm:b"],"theme":"night"}`))
	fresh, err := piorder.ReconstructOrder(input)
	if err != nil || !before.SameSelection(fresh) {
		t.Fatal("actual post-command membership or candidate changed locked order intent", err)
	}
	if before.SameSelection(piorder.OrderObservation{}) {
		t.Fatal("an invalid observation became order intent")
	}
	otherCommand := input
	otherCommand.CommandContext, err = extensiontopology.NewLocalSourceContext(t.TempDir(), home)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := piorder.ReconstructOrder(otherCommand); err != nil || before.SameSelection(changed) {
		t.Fatal("different command roots became the same intent", err)
	}
	input.SettingsContext, err = extensiontopology.NewLocalSourceContext(input.SettingsContext.BaseRoot(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	otherContext, err := piorder.ReconstructOrder(input)
	if err != nil || before.SameSelection(otherContext) {
		t.Fatal("changed settings interpretation became the same order intent", err)
	}
	otherInput, _ := loadedOrderFixture(t, target.ScopeProject, filepath.Join(root, ".pi"), root, home,
		[]orderSpec{{id: "b", source: "npm:b"}, {id: "a", source: "npm:a"}}, input.Document)
	otherOrder, err := piorder.ReconstructOrder(otherInput)
	if err != nil || before.SameSelection(otherOrder) {
		t.Fatal("changed locked precedence became the same order intent", err)
	}
}

func TestOrderIntentIncludesTheSuppliedProjectionContract(t *testing.T) {
	root := t.TempDir()
	input, _ := loadedOrderFixture(t, target.ScopeProject, filepath.Join(root, ".pi"), root, root,
		[]orderSpec{{id: "a", source: "npm:a"}, {id: "b", source: "npm:b"}},
		aggregate.ExistingDocument([]byte(`{"packages":["npm:b","npm:a"]}`)))
	original, err := piorder.ReconstructOrder(input)
	if err != nil {
		t.Fatal(err)
	}
	projection := input.Capability.NativeSequences()[0]
	alternate, err := profile.NewNativeSequenceProjection(projection.SequenceID(), projection.Destination(), configuration.JSONC, projection.ArrayPath())
	if err != nil {
		t.Fatal(err)
	}
	input.Capability, err = profile.NewExtensionOrderCapability(profile.ExtensionOrderCapabilityInput{
		Carrier: input.Capability.Carrier(), Scope: input.Scope, ClassID: input.Capability.ClassID(),
		MemberIdentityContract: input.Capability.MemberIdentityContract(), SequenceMembership: input.Capability.SequenceMembership(),
		NativeSequences: []profile.NativeSequenceProjection{alternate}, RuntimeMeaning: input.Capability.RuntimeMeaning(),
	})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := piorder.ReconstructOrder(input)
	if err != nil {
		t.Fatal(err)
	}
	if original.SameSelection(changed) || changed.SameSelection(original) {
		t.Fatal("different grammar contracts became the same replayable intent")
	}
}
