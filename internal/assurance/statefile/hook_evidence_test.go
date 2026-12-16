package statefile

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	hookcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	commandhook "github.com/isty2e/daem/internal/realization/aggregate/hook"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
)

func TestScriptWorkAndInputHistory(t *testing.T) {
	tools := []target.Target{target.TargetCodex}
	placement, err := profile.HookAssetPlacementFor(target.ScopeProject, tools)
	if err != nil {
		t.Fatal(err)
	}
	digest := artifact.HashFileContent([]byte("script"))
	destination, err := placement.Destination("guard", digest)
	if err != nil {
		t.Fatal(err)
	}
	other, err := placement.Destination("aux", digest)
	if err != nil {
		t.Fatal(err)
	}
	subject := testV9ProjectionSubject(t, entity.KindHookAsset, "guard", placement.ID())
	original, err := durable.NewManagedPathState(subject, tools, target.ScopeProject, destination, digest, realization.PathProjectionFile, realization.PathPermissionsExact, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	command := "run --scripts=/proj/" + destination.String() + ",/proj/" + other.String() + " /proj/" + destination.String()
	possible := profile.PossibleHookInputs(command, target.ScopeProject)
	if len(possible) != 2 || possible[1].Subject != subject {
		t.Fatalf("possible: %v", possible)
	}
	code, err := hookcodec.CanonicalHookContribution(commandhook.ContributionInput{Event: "Stop", Type: "command", Command: command})
	if err != nil {
		t.Fatal(err)
	}
	hook, _ := aggregate.HookPlacementFor(target.TargetClaudeCode, target.ScopeProject)
	contribution, err := hook.Contribution(code)
	if err != nil {
		t.Fatal(err)
	}
	old, err := durable.NewManagedAggregateState(testV9ProjectionSubject(t, entity.KindHook, "check", string(hook.ID())), contribution)
	if err != nil {
		t.Fatal(err)
	}
	base := testV9Snapshot(t)
	current, err := original.WithHookAssetWork(nil, tools)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := original.WithHookAssetWork(tools, nil)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := original.WithHookAssetWork(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	partial, err := old.HookInputs().Settle(possible, possible[1:], true)
	if err != nil || partial.Complete() {
		t.Fatalf("partially known: %v, %v", partial, err)
	}
	complete, err := partial.Settle(possible, possible[:1], true)
	if err != nil || !complete.Complete() {
		t.Fatalf("completed: %v, %v", complete, err)
	}
	literal, err := complete.Settle(possible, nil, false)
	if err != nil || !literal.Complete() || literal.Contains(possible[1]) {
		t.Fatalf("literal: %v, %v", literal, err)
	}
	for _, tc := range []struct {
		name     string
		path     durable.ManagedPathState
		inputs   durable.HookInputs
		identity []target.Target
	}{
		{"older with partial proof", original, partial, tools},
		{"legacy plus verified input", current, partial, []target.Target{target.TargetClaudeCode}},
		{"separate preparation", prepared, complete, []target.Target{target.TargetClaudeCode}},
		{"no remaining targets", empty, literal, nil},
		{"path alone", empty, durable.HookInputs{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row, err := old.WithHookInputs(tc.inputs)
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := base.WithManagedProjections(append(base.ManagedPaths(), tc.path), append(base.ManagedAggregates(), row))
			if err != nil {
				t.Fatal(err)
			}
			requireVersionedStateImages(t, snapshot, "22", "23", "20", "21")
			if got := snapshot.PathIdentityTargets(tc.path); !slices.Equal(got, tc.identity) {
				t.Fatalf("journal identity %v, want %v", got, tc.identity)
			}
		})
	}
	row, _ := old.WithHookInputs(partial)
	fresh, err := base.WithManagedProjections([]durable.ManagedPathState{empty}, []durable.ManagedAggregateState{row})
	if err != nil {
		t.Fatal(err)
	}
	without, err := fresh.WithManagedPaths(nil)
	if err != nil {
		t.Fatal(err)
	}
	requireVersionedStateImages(t, without, "22", "23", "20", "21")
	for _, edit := range []func(map[string]any, map[string]any){
		func(p, h map[string]any) { p["consumer_targets"] = nil },
		func(p, h map[string]any) { p["prepared_targets"] = nil },
		func(p, h map[string]any) { delete(p, "legacy_targets") },
		func(p, h map[string]any) { p["prepared_targets"] = tools; p["legacy_targets"] = tools },
		func(p, h map[string]any) { p["legacy_targets"] = []string{"codex", "codex"} },
		func(p, h map[string]any) { p["legacy_targets"] = []string{"opencode"} },
		func(p, h map[string]any) { h["substitutions"] = nil },
		func(p, h map[string]any) { h["substitutions"] = []string{} },
		func(p, h map[string]any) { delete(h, "complete") },
		func(p, h map[string]any) {
			h["substitutions"].([]any)[0].(map[string]any)["destination"] = other.String()
		},
		func(p, h map[string]any) { s := h["substitutions"].([]any); h["substitutions"] = append(s, s...) },
	} {
		wire, err := Marshal(fresh)
		if err != nil {
			t.Fatal(err)
		}
		var state map[string]any
		if err := json.Unmarshal(wire, &state); err != nil {
			t.Fatal(err)
		}
		p := state["managed_paths"].([]any)[0].(map[string]any)
		h := state["managed_aggregate_contributions"].([]any)[0].(map[string]any)["hook_asset_evidence"].(map[string]any)
		edit(p, h)
		bad, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Decode(bad); err == nil {
			t.Fatalf("accepted invalid evidence %v %v", p, h)
		}
	}
}
