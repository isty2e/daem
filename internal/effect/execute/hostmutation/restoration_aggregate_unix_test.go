//go:build darwin || linux

package hostmutation

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/realization/aggregate"
	hookcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	commandhook "github.com/isty2e/daem/internal/realization/aggregate/hook"
	"github.com/isty2e/daem/internal/target"
)

func TestAggregateRecoveryRejectsNewlyAppearedEmptyDocument(t *testing.T) {
	root := t.TempDir()
	destinationPath := filepath.Join(root, ".codex", "hooks.json")
	if err := os.Mkdir(filepath.Dir(destinationPath), 0o700); err != nil {
		t.Fatal(err)
	}
	fixture := newRestorationTestOperation(t, root, storagecommit.Adapter{})
	placement, ok := aggregate.HookPlacementFor(target.TargetCodex, target.ScopeProject)
	if !ok {
		t.Fatal("Codex project Hook placement is missing")
	}
	canonical, err := hookcodec.CanonicalHookContribution(commandhook.ContributionInput{
		Event: "Stop", Type: "command", Command: "echo guard",
	})
	if err != nil {
		t.Fatal(err)
	}
	contribution, err := placement.Contribution(canonical)
	if err != nil {
		t.Fatal(err)
	}
	contract := contribution.Contract()
	action := RestorationAction{
		Kind: recovery.ActionKindRestoreDelete, Scope: target.ScopeProject,
		Destination: ".codex/hooks.json", ContentPath: aggregate.HooksContentPath, AggregateContract: &contract,
	}
	restoration, err := fixture.operation.StageRestoration(t.Context(), fixture.original, fixture.control, fixture.sources, []RestorationAction{action}, testAggregateCodecs())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restoration.Cleanup(context.Background()) })
	budget := beginRestorationExecutionForTest(t, fixture)
	writeRestorationTestFile(t, destinationPath, nil)
	if err := restoration.Execute(t.Context(), budget, nil, nil, applyprogram.VisibilityGate{}); err == nil || !strings.Contains(err.Error(), "changed between recovery actions") {
		t.Fatalf("aggregate restoration = %v, want appeared-document rejection", err)
	}
	content, readErr := os.ReadFile(destinationPath)
	if readErr != nil || len(content) != 0 {
		t.Fatalf("unmanaged empty aggregate = %q, %v; want preserved empty file", content, readErr)
	}
}
