//go:build darwin || linux

package recoverygate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/operationplan"
	daempaths "github.com/isty2e/daem/internal/paths"
)

func TestReserveForwardEffectStructureEnforcesReservedCounts(t *testing.T) {
	t.Parallel()
	authority, stateDir := newStructuralForwardTestAuthority(t)
	forward, err := authority.ReserveForwardEffectStructure(incomparableForwardStructure(t), filepath.Join(stateDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := forward.Validate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if err := forward.Validate(t.Context()); err == nil {
		t.Fatal("accepted a fourth barrier validation")
	}
	if _, err := forward.TakeDescendant(); err != nil {
		t.Fatalf("take descendant reservation: %v", err)
	}
	if _, err := forward.TakeDescendant(); err == nil {
		t.Fatal("transferred the same statefile reservation twice")
	}
}

func TestReserveForwardEffectStructureRejectsInvalidStatefileBinding(t *testing.T) {
	t.Parallel()
	authority, stateDir := newStructuralForwardTestAuthority(t)
	statefile := filepath.Join(stateDir, "state.json")
	var builder operationplan.EffectStructureBuilder
	bind := builder.Step("bind", operationplan.EffectStepBindDescendant)
	for _, test := range []struct {
		name string
		node operationplan.EffectNode
		path string
	}{
		{"missing path", bind, ""},
		{"outside StateDir", bind, filepath.Join(t.TempDir(), "state.json")},
		{"missing binding", builder.Step("publish", operationplan.EffectStepPublishDescendant), statefile},
		{"second binding", operationplan.EffectSequence(bind, builder.Step("again", operationplan.EffectStepBindDescendant)), statefile},
	} {
		structure, err := builder.Compile(test.node)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := authority.ReserveForwardEffectStructure(structure, test.path); err == nil {
			t.Errorf("accepted %s", test.name)
		}
	}
}

func incomparableForwardStructure(t *testing.T) operationplan.EffectStructure {
	t.Helper()
	var builder operationplan.EffectStructureBuilder
	barriers := operationplan.EffectSequence(
		builder.Step("barrier-1", operationplan.EffectStepValidateBarrier),
		builder.Step("barrier-2", operationplan.EffectStepValidateBarrier),
		builder.Step("barrier-3", operationplan.EffectStepValidateBarrier),
	)
	choice := builder.Choice(
		"physical-alternatives",
		barriers,
		operationplan.EffectSequence(
			builder.Step("bind", operationplan.EffectStepBindDescendant),
			builder.Step("commit", operationplan.EffectStepPublishDescendant),
		),
	)
	structure, err := builder.Compile(choice)
	if err != nil {
		t.Fatal(err)
	}
	return structure
}

func newStructuralForwardTestAuthority(t *testing.T) (EffectAuthority, string) {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, ".daem")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	authority, err := NewEffectAuthority(t.Context(), daempaths.Paths{
		DataDir:     filepath.Join(t.TempDir(), "data"),
		StateDir:    stateDir,
		RecoveryDir: filepath.Join(stateDir, "recovery"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return authority, stateDir
}
