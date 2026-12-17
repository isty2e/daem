package clipresent_test

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	clipresent "github.com/isty2e/daem/internal/cli/present"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func scriptComparison(t *testing.T) []reconcile.HookAssetChange {
	t.Helper()
	id := func(kind entity.Kind, name string) topology.SubjectID {
		t.Helper()
		value, err := entity.New(kind, name)
		if err != nil {
			t.Fatal(err)
		}
		subject, err := topologyprojection.Subject(value, "test")
		if err != nil {
			t.Fatal(err)
		}
		return subject
	}
	asset := id(entity.KindHookAsset, "guard")
	destination, err := output.Parse(".daem/hook-assets/guard/v1/asset")
	if err != nil {
		t.Fatal(err)
	}
	codex, claude := target.TargetCodex, target.TargetClaudeCode
	old := &reconcile.ScriptSnapshot{CandidateTargets: []target.Target{claude}, ReferencingTargets: []target.Target{codex}}
	retained := &reconcile.ScriptSnapshot{RetainInstallation: true, ReferencingTargets: []target.Target{codex}}
	confirmed := &reconcile.HookRelationship{Reference: reconcile.HookYes}
	return []reconcile.HookAssetChange{
		{
			Asset: asset, Scope: target.ScopeProject, Destination: destination,
			Before: retained, After: &reconcile.ScriptSnapshot{RetainInstallation: true, SubstitutionTargets: []target.Target{codex}, ReferencingTargets: []target.Target{codex}},
			FileWork: &reconcile.ScriptFileWork{Kind: reconcile.ScriptRepair, RequestTargets: []target.Target{codex}, KeepIfDeferred: true},
			Hooks: []reconcile.HookChange{{
				Hook: id(entity.KindHook, "stay"), Target: codex, Before: confirmed,
				After: &reconcile.HookRelationship{Substitution: reconcile.HookYes, Reference: reconcile.HookYes}, AcceptsRequest: true,
			}},
		},
		{
			Release: true, Asset: asset, Scope: target.ScopeProject, Destination: destination, Before: old, After: retained,
			Hooks: []reconcile.HookChange{
				{Hook: id(entity.KindHook, "stay"), Target: codex, Before: confirmed, After: confirmed},
				{Hook: id(entity.KindHook, "leave"), Target: claude, Before: &reconcile.HookRelationship{Reference: reconcile.HookUnknown}},
			},
		},
	}
}

func TestHookAssetUsesJSONComparesPhasesWithoutCountingActions(t *testing.T) {
	changes := scriptComparison(t)
	var preview, failed bytes.Buffer
	if err := clipresent.PrintPlanJSON(&preview, clipresent.PlanJSONInput{Command: "apply", Mode: "dry-run", ScriptChanges: changes}); err != nil {
		t.Fatal(err)
	}
	failure := applyworkflow.ClassifyFailure(errors.New("stop"), applyworkflow.CommandResult{})
	if err := clipresent.PrintApplyResultJSON(&failed, clipresent.ApplyResultJSONInput{ScriptChanges: changes, Failure: &failure}); err != nil {
		t.Fatal(err)
	}
	plan := clijson.DecodePlan(t, preview.Bytes())
	result := clijson.DecodeApplyResult(t, failed.Bytes())
	if plan.SchemaVersion != 27 || result.SchemaVersion != 33 || !result.HasErrors || plan.ActionCount != 0 || result.ActionCount != 0 ||
		len(plan.HookAssetUses) != 2 || !reflect.DeepEqual(plan.HookAssetUses, result.HookAssetUses) {
		t.Fatalf("preview: %s\nresult: %s", &preview, &failed)
	}
	release, repair := plan.HookAssetUses[0], plan.HookAssetUses[1]
	if release.Phase != "release" || release.ResourceID != "hook_asset/guard" || release.Scope != "project" || release.Destination != changes[1].Destination.String() ||
		release.FileWork != nil || release.WithdrawTargets == nil || release.After == nil || !release.After.RetainInstallation || !reflect.DeepEqual(release.After, repair.Before) {
		t.Fatalf("release comparison: %s", &preview)
	}
	yes, no := true, false
	reference := &clijson.HookRelationship{Substitution: &no, Reference: &yes}
	wantHooks := []clijson.HookChange{
		{ResourceID: "hook/leave", Target: "claude-code", Before: &clijson.HookRelationship{Substitution: &no}},
		{ResourceID: "hook/stay", Target: "codex", Before: reference, After: reference},
	}
	if !reflect.DeepEqual(release.Hooks, wantHooks) {
		t.Fatalf("released and continuing hooks: %s", &preview)
	}
	wantWork := &clijson.ScriptFileWork{Kind: "repair", Dependency: "independent", RequestTargets: []string{"codex"}, KeepIfDeferred: true}
	wantHooks = []clijson.HookChange{{
		ResourceID: "hook/stay", Target: "codex", Before: reference,
		After: &clijson.HookRelationship{Substitution: &yes, Reference: &yes}, AcceptsRequest: true,
	}}
	if repair.Phase != "reconcile" || !reflect.DeepEqual(repair.FileWork, wantWork) || !reflect.DeepEqual(repair.Hooks, wantHooks) {
		t.Fatalf("repair comparison: %s", &preview)
	}
	for _, field := range []string{`"file_work": null`, `"after": null`, `"reference": null`, `"accepts_request": false`, `"legacy_targets": []`, `"prepared_targets": []`, `"candidate_targets": []`, `"substitution_targets": []`} {
		if !strings.Contains(preview.String(), field) {
			t.Errorf("missing %s in %s", field, &preview)
		}
	}
}

func TestHookAssetUsesJSONEmptyAndFileOnly(t *testing.T) {
	var preview, applied bytes.Buffer
	handoff := &clipresent.HandoffJSON{Resources: []string{"hook_asset/guard"}}
	if err := clipresent.PrintPlanJSON(&preview, clipresent.PlanJSONInput{Command: "adopt", Handoff: handoff}); err != nil {
		t.Fatal(err)
	}
	if err := clipresent.PrintApplyResultJSON(&applied, clipresent.ApplyResultJSONInput{Command: "adopt", Handoff: handoff}); err != nil {
		t.Fatal(err)
	}
	plan := clijson.DecodePlan(t, preview.Bytes())
	result := clijson.DecodeApplyResult(t, applied.Bytes())
	if plan.HookAssetUses == nil || result.HookAssetUses == nil || len(plan.HookAssetUses)+len(result.HookAssetUses) != 0 || result.Handoff == nil || !slices.Equal(result.Handoff.Resources, handoff.Resources) {
		t.Fatalf("empty handoff: %s, %s", &preview, &applied)
	}
	requests := []target.Target{target.TargetCodex, target.TargetClaudeCode, target.TargetCodex}
	change := scriptComparison(t)[0]
	change.Before, change.Hooks = nil, nil
	change.After = &reconcile.ScriptSnapshot{PreparedTargets: requests}
	change.FileWork = &reconcile.ScriptFileWork{Kind: reconcile.ScriptAdopt, RequestTargets: requests}
	handoff.ChangeRequired = true
	preview.Reset()
	if err := clipresent.PrintPlanJSON(&preview, clipresent.PlanJSONInput{Command: "adopt", Handoff: handoff, ScriptChanges: []reconcile.HookAssetChange{change}}); err != nil {
		t.Fatal(err)
	}
	rows := clijson.DecodePlan(t, preview.Bytes()).HookAssetUses
	if len(rows) != 1 || rows[0].Before != nil || rows[0].After == nil || rows[0].Hooks == nil || rows[0].FileWork == nil || rows[0].FileWork.KeepIfDeferred ||
		!slices.Equal(rows[0].After.PreparedTargets, []string{"claude-code", "codex"}) ||
		!slices.Equal(rows[0].FileWork.RequestTargets, rows[0].After.PreparedTargets) || requests[0] != target.TargetCodex {
		t.Fatalf("file-only rows: %+v, inputs: %v", rows, requests)
	}
}

func TestScriptFileWorkWithoutPendingAcceptance(t *testing.T) {
	change := scriptComparison(t)[0]
	change.FileWork.KeepIfDeferred = false
	change.Hooks = nil
	change.After = change.Before
	var out bytes.Buffer
	clipresent.PrintScriptResults(&out, applyworkflow.CommandResult{ScriptChanges: []reconcile.HookAssetChange{change}}, false)
	if !strings.Contains(out.String(), "File: repair (independent)") || strings.Contains(out.String(), "defer") {
		t.Fatalf("reported a deferral choice after the file work settled: %s", &out)
	}
}

func TestHookAssetUsesHumanDisclosesPossibleReferenceAndDeferral(t *testing.T) {
	changes := scriptComparison(t)
	input := clipresent.HumanPlanInput{ScriptChanges: changes}
	var status, preview, confirmation, failed bytes.Buffer
	changes[0].FileWork.KeepIfDeferred = false
	clipresent.PrintStatusPlanWithOptions(&status, input, clipresent.HumanOptions{})
	changes[0].FileWork.KeepIfDeferred = true
	clipresent.PrintDryRunPlanWithOptions(&preview, input, clipresent.HumanOptions{Verbose: true})
	clipresent.PrintApplyChangesWithOptions(&confirmation, input, clipresent.HumanOptions{})
	if strings.Contains(status.String(), "consent to defer") || !strings.Contains(confirmation.String(), "consent to defer") {
		t.Fatalf("independence confused with deferral: %s, %s", &status, &confirmation)
	}
	for _, text := range []string{status.String(), preview.String(), confirmation.String()} {
		for _, required := range []string{
			"release; planned", "reconcile; planned", "hook/leave (claude-code)", "substitution=no, reference=unknown -> unmanaged",
			"may still need this file", "must leave the file on disk", "hook/stay (codex)", "accepts request", "repair (independent)",
		} {
			if !strings.Contains(text, required) {
				t.Errorf("missing %q in %s", required, text)
			}
		}
	}
	clipresent.PrintScriptResults(&failed, applyworkflow.CommandResult{ScriptChanges: changes}, true)
	if !strings.Contains(failed.String(), "reconcile; planned; not attempted") || strings.Contains(failed.String(), "applied") {
		t.Fatalf("unattempted changes described as effects: %s", &failed)
	}
}
