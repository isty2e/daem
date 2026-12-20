package apply

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

func TestOrdinaryApplyRefusesNativeWorkBeforeEffects(t *testing.T) {
	for _, fragment := range []string{`{}`, `{"a":2}`} {
		input := nativeActionPreparationInput(t, configdocument.JSON, `{"a":1}`, `{"a":1}`, fragment, agentconfig.OwnershipKeys)
		action, err := readiness.BuildNativeNarrowingAction(t.Context(), input)
		if err != nil {
			t.Fatal(err)
		}
		result, err := reconcile.NewResult(reconcile.ResultInput{Context: reconcile.ContextApply, NativeNarrowings: []reconcile.NativeNarrowingAction{action}})
		if err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		paths := daempaths.Paths{StateDir: root, StatefilePath: filepath.Join(root, "state.json"), RecoveryDir: filepath.Join(root, "recovery")}
		assessment := readiness.Assessment{Reconciliation: result, StatePath: paths.StatefilePath}
		current := commandPlan{assessment: assessment}

		if _, err := stateDirEffectPlanFor(current); !errors.Is(err, effectpreparation.ErrNativeOperationRequired) {
			t.Fatal("native work became an ordinary zero-count schedule", err)
		}
		if _, err := applyOperationFingerprint(current, reconcile.ContextApply); !errors.Is(err, effectpreparation.ErrNativeOperationRequired) {
			t.Fatal("ordinary fingerprinting accepted an incomplete native projection", err)
		}
		_, err = runWithOptions(t.Context(), paths, desired.Environment{}, lock.File{}, targetselection.Selection{}, assessment, runOptions{})
		if !errors.Is(err, effectpreparation.ErrNativeOperationRequired) {
			t.Fatal("native-only Result reached the ordinary no-effects execution path", err)
		}
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Fatal("ordinary refusal left files behind", err)
		}
	}
}
