package execute

import (
	"os"
	"testing"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/execute/executionevent"
	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

func TestAbsentRetirementRefusesReplacementAfterAction(t *testing.T) {
	fixture := newApplyEventFixture(t)
	create := fixture.createAction("retire", "retire.md", "managed\n")
	installed, err := ApplyWithOptions(t.Context(), fixture.input([]applyEventAction{create}), ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	fixture.current = installed.State
	previous := installed.State.ManagedPaths()[0]
	path := fixture.hostPath("retire.md")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	decision, err := reconcile.NewManagedPathDecision(reconcile.ManagedPathDecisionInput{
		Kind: reconcile.ManagedPathRetireAbsent, Reason: reconcile.ReasonRemovedFromManifest,
		Subject: previous.Subject(), Scope: previous.Scope(), Destination: previous.Destination(),
		ContentKind: previous.ContentKind(), PermissionPolicy: previous.PermissionPolicy(),
		Previous: &previous,
		Script:   &reconcile.ScriptDecision{Hosts: []target.Target{target.TargetCodex}},
	})
	if err != nil {
		t.Fatal(err)
	}
	input := fixture.input(nil)
	input.ManagedPathEffects, err = effectpreparation.ManagedPathEffects([]reconcile.ManagedPathDecision{decision})
	if err != nil {
		t.Fatal(err)
	}
	absent, err := observe.NewManagedPathEvidence(previous.Subject(), previous.Destination(), false, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	input.ManagedPathEvidence = []observe.ManagedPathEvidence{absent}

	replaced := false
	_, err = ApplyWithOptions(t.Context(), input, ApplyOptions{Events: func(event executionevent.Event) {
		if event.Kind == executionevent.ActionDone {
			if err := os.WriteFile(path, []byte("new local output\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			replaced = true
		}
	}})
	if !replaced || err == nil {
		t.Fatalf("replacement injected=%v, retirement error=%v; want refusal after observing absence", replaced, err)
	}
	assertHostFileContent(t, path, "new local output\n")
	state, err := statefile.Load(t.Context(), input.Paths.StatefilePath)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Equal(installed.State) {
		t.Fatal("retirement changed state despite the replacement")
	}
}
