package execute

import (
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/outputtest"
)

func TestPrepareOrdinaryEffectsChecksPlannerRefusalsBeforePlacementSupport(t *testing.T) {
	path := func(name string, mode realization.PathProjectionMode, blocked bool) reconcile.ManagedPathDecision {
		t.Helper()
		input := reconcile.ManagedPathDecisionInput{
			Subject: testManagedPathEffectSubject(t, name, "skill.project.agents"),
			Scope:   target.ScopeProject, ConsumerTargets: []target.Target{target.TargetCodex},
			Destination: outputtest.Parse(t, ".agents/skills/"+name),
			ContentKind: realization.PathProjectionDirectory, PermissionPolicy: realization.PathPermissionsNone,
			PlacementMode: mode, DesiredHash: artifact.HashFileContent([]byte(name)),
			Kind: reconcile.ManagedPathCreate, Reason: reconcile.ReasonMissingOutput,
		}
		if blocked {
			input.Kind, input.Reason, input.Detail = reconcile.ManagedPathBlocked, reconcile.ReasonMissingLock, "missing source"
		}
		decision, err := reconcile.NewManagedPathDecision(input)
		if err != nil {
			t.Fatal(err)
		}
		return decision
	}
	copyPath := path("a", realization.PathProjectionCopy, false)
	link := path("b", realization.PathProjectionSymlink, false)
	blocked := path("c", realization.PathProjectionCopy, true)
	for _, tc := range []struct {
		paths   []reconcile.ManagedPathDecision
		refusal string
	}{
		{[]reconcile.ManagedPathDecision{copyPath}, ""},
		{[]reconcile.ManagedPathDecision{copyPath, link}, "symlink"},
		{[]reconcile.ManagedPathDecision{link, blocked}, "missing_lock: missing source"},
	} {
		result, err := reconcile.NewResult(reconcile.ResultInput{Context: reconcile.ContextApply, ManagedPaths: tc.paths})
		if err != nil {
			t.Fatal(err)
		}
		effects, _, err := PrepareOrdinaryEffects(result)
		if tc.refusal == "" {
			if err != nil || len(effects) != 1 || effects[0].Destination() != copyPath.Destination() {
				t.Fatal("expected a single supported copy", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.refusal) || len(effects) != 0 {
			t.Fatalf("expected %q and no partial effects, got %v and %d effects", tc.refusal, err, len(effects))
		}
	}
}
