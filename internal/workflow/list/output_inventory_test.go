package listworkflow

import (
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
)

func TestCanonicalOutputInventoryEntriesDeduplicatesOnlyEquivalentRows(t *testing.T) {
	entry := outputInventoryTestEntry(t, "review")

	entries, err := canonicalOutputInventoryEntries(
		"unmanaged",
		[]OutputInventoryEntry{entry, entry},
	)
	if err != nil {
		t.Fatalf("canonicalOutputInventoryEntries returned error: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %#v, want one equivalent row", entries)
	}

	conflicting := entry
	conflicting.detail = "different evidence"
	if _, err := canonicalOutputInventoryEntries(
		"unmanaged",
		[]OutputInventoryEntry{entry, conflicting},
	); err == nil {
		t.Fatal("conflicting duplicate inventory rows were accepted")
	}
}

func TestOutputInventoryReturnsDefensiveCopies(t *testing.T) {
	entry := outputInventoryTestEntry(t, "review")
	inventory := OutputInventory{managed: []OutputInventoryEntry{entry}}

	first := inventory.Managed()
	first[0].targets[0] = target.TargetClaudeCode
	first[0].detail = "mutated"

	second := inventory.Managed()
	if len(second) != 1 || second[0].Targets()[0] != target.TargetCodex ||
		second[0].Detail() != entry.detail {
		t.Fatalf("inventory changed through returned copy: %#v", second)
	}
	targets := second[0].Targets()
	targets[0] = target.TargetClaudeCode
	if second[0].Targets()[0] != target.TargetCodex {
		t.Fatal("entry targets changed through returned copy")
	}
}

func TestOutputInventoryEntrySelectsRecordedScriptWithoutAssigningCandidates(t *testing.T) {
	id, err := entity.New(entity.KindHookAsset, "guard")
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyhook.AssetSubjectID(id, target.ScopeProject)
	if err != nil {
		t.Fatal(err)
	}
	entry := OutputInventoryEntry{entityID: id, subject: subject, scope: target.ScopeProject, path: ".daem/hook-assets/guard/v1/asset", script: &reconcile.ScriptSnapshot{}}
	all, err := targetselection.ForAvailableTargets(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	codex, err := targetselection.ForAvailableTargets([]target.Target{target.TargetCodex}, []string{"codex"})
	if err != nil {
		t.Fatal(err)
	}
	if !entry.selected(all) || entry.selected(codex) || entry.validate() != nil {
		t.Fatalf("targetless script must be visible only without a filter: %+v", entry)
	}
	skill := outputInventoryTestEntry(t, "review")
	skill.targets = nil
	if skill.validate() == nil || skill.selected(all) {
		t.Fatal("an ordinary path was accepted without a target")
	}
	entry.script.CandidateTargets = []target.Target{target.TargetCodex}
	if !entry.selected(codex) || len(entry.Targets()) != 0 {
		t.Fatal("candidate-only match was hidden or counted as a target")
	}
	entry.script.LegacyTargets = []target.Target{target.TargetClaudeCode}
	entry.script.ReferencingTargets = []target.Target{target.TargetClaudeCode}
	entry.targets = entry.script.Targets()
	if !entry.selected(codex) || !slices.Equal(entry.Targets(), []target.Target{target.TargetClaudeCode}) {
		t.Fatalf("selection shortened or expanded the recorded union: %v", entry.Targets())
	}
	copy, ok := entry.RecordedScript()
	if !ok {
		t.Fatal("missing script evidence")
	}
	copy.CandidateTargets[0] = target.TargetClaudeCode
	copy.ReferencingTargets[0] = target.TargetCodex
	if entry.script.CandidateTargets[0] != target.TargetCodex || entry.script.ReferencingTargets[0] != target.TargetClaudeCode {
		t.Fatal("entry changed through returned snapshot")
	}
	conflict := entry
	conflict.script = &reconcile.ScriptSnapshot{PreparedTargets: entry.Targets()}
	if _, err := canonicalOutputInventoryEntries("managed", []OutputInventoryEntry{entry, conflict}); err == nil {
		t.Fatal("equal target unions concealed different roles")
	}
}

func outputInventoryTestEntry(t *testing.T, name string) OutputInventoryEntry {
	t.Helper()
	entityID, err := entity.New(entity.KindSkill, name)
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topology.NewSubjectID(topology.SubjectProjection, "skill", name)
	if err != nil {
		t.Fatal(err)
	}
	return OutputInventoryEntry{
		entityID: entityID,
		subject:  subject,
		targets:  []target.Target{target.TargetCodex},
		scope:    target.ScopeProject,
		path:     ".agents/skills/" + name,
		hash:     "sha256:live",
		reason:   reconcile.ReasonUnmanagedOutputExists,
		detail:   "destination exists but is not recorded as managed",
	}
}
