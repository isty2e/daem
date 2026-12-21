//go:build darwin || linux

package hostmutation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/effect/execute/applyprogram"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/realization/aggregate"
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/outputtest"
)

func TestRestorationOwnershipGuardReceivesIndependentActionFacts(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		name := "whole path"
		if grouped {
			name = "aggregate group"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			content := []byte("expected after\n")
			action := RestorationAction{
				Kind: recovery.ActionKindRestoreDelete, Scope: target.ScopeProject, Destination: "CLAUDE.md",
				ExpectedAfter: recovery.ExpectedPathState{
					Existed: true, Kind: recovery.PathKindFile, PathMode: recovery.NewPermissionMode(0o600),
					ContentHash: string(artifact.HashFileContent(content)),
				},
			}
			if grouped {
				contract := restorationMCPContractForTest(t, "context7")
				canonical, err := mcpcodec.CanonicalClaudeProjectMCPServerEntry(mcpcodec.ClaudeProjectMCPServerProjection{
					ServerID: "context7", Command: "npx", AdapterContract: aggregate.ClaudeProjectMCPStdioAdapterV1,
				})
				if err != nil {
					t.Fatal(err)
				}
				content = []byte(fmt.Sprintf(`{"mcpServers":{"context7":%s}}`, canonical))
				action.Destination = contract.Address().Document().AggregateRoot().String()
				action.ContentPath = string(outputtest.LegacyContentPath(t, contract.Address()))
				action.AggregateContract = &contract
				action.ExpectedAfter.PathExisted = true
				action.ExpectedAfter.ContentHash = string(artifact.HashFileContent(canonical))
			}
			path := filepath.Join(root, action.Destination)
			writeRestorationTestFile(t, path, content)
			fixture := newRestorationTestOperation(t, root, storagecommit.Adapter{})
			actions := []RestorationAction{action}
			restoration, err := fixture.operation.StageRestoration(t.Context(), fixture.original, fixture.control, fixture.sources, actions, testAggregateCodecs())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = restoration.Cleanup(context.Background()) })
			copied := *restoration
			actions[0].Destination = "../outside"
			budget := beginRestorationExecutionForTest(t, fixture)
			stop := errors.New("stop at ownership guard")
			guardCalls := 0
			guard := func(_ context.Context, observed RestorationAction, _ mutationnamespace.Destination, effects recovery.RestorationEffects) error {
				guardCalls++
				if observed.Destination != action.Destination {
					t.Fatalf("guard destination = %q, want staged %q", observed.Destination, action.Destination)
				}
				if err := effects.Validate(); err != nil || !effects.Changed() || !effects.ChangesExistence() {
					t.Fatalf("guard received an unqualified whole-document effect: %+v, %v", effects, err)
				}
				if observed.ExpectedAfter.PathMode == nil || observed.ExpectedAfter.PathMode.FileMode().Perm() != 0o600 {
					t.Fatal("ownership guard changed retained action mode")
				}
				*observed.ExpectedAfter.PathMode = *recovery.NewPermissionMode(0o644)
				if observed.AggregateContract != nil {
					*observed.AggregateContract = aggregate.ProjectionContract{}
				}
				return stop
			}
			for _, handle := range []*Restoration{restoration, &copied} {
				if err := handle.Execute(t.Context(), budget, nil, guard, applyprogram.VisibilityGate{}); !errors.Is(err, stop) {
					t.Fatalf("guarded execution = %v, want original guard refusal", err)
				}
			}
			if guardCalls != 2 {
				t.Fatalf("guard calls = %d, want two unchanged action snapshots", guardCalls)
			}
			if restoration.entries[0].attempted {
				t.Fatal("guard refusal manufactured a host attempt requiring compensation")
			}
			current, err := os.ReadFile(path)
			if err != nil || string(current) != string(content) {
				t.Fatalf("guard-refused host content = %q, %v; want unchanged input", current, err)
			}
		})
	}
}
