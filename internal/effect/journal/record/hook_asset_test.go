package record

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	hookcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	commandhook "github.com/isty2e/daem/internal/realization/aggregate/hook"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func scriptImage(t *testing.T, path durable.ManagedPathState, substituted bool) durable.Snapshot {
	t.Helper()
	command := "run /proj/" + path.Destination().String()
	possible := profile.PossibleHookInputs(command, path.Scope())
	var accepted []realization.HookAssetAddress
	if substituted {
		accepted = possible
	}
	inputs, err := (durable.HookInputs{}).Settle(possible, accepted, false)
	if err != nil {
		t.Fatal(err)
	}
	code, err := hookcodec.CanonicalHookContribution(commandhook.ContributionInput{Event: "Stop", Type: "command", Command: command})
	if err != nil {
		t.Fatal(err)
	}
	placement, _ := aggregate.HookPlacementFor(target.TargetClaudeCode, path.Scope())
	contribution, err := placement.Contribution(code)
	if err != nil {
		t.Fatal(err)
	}
	id, err := entity.New(entity.KindHook, "check")
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.Subject(id, string(placement.ID()))
	if err != nil {
		t.Fatal(err)
	}
	row, err := durable.NewManagedAggregateState(subject, contribution)
	if err != nil {
		t.Fatal(err)
	}
	row, err = row.WithHookInputs(inputs)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := durable.EmptySnapshot().WithManagedProjections([]durable.ManagedPathState{path}, []durable.ManagedAggregateState{row})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

// Exercise real capture for a missing script (creation or repair), or the
// inverse physical transition for a retirement. The caller supplies State.
func captureScript(t *testing.T, before, after durable.Snapshot, hosts []target.Target) (OrdinaryEvidence, []EntrySelection) {
	t.Helper()
	input, _ := ordinaryRecordDraftInput(t)
	entry := exactManagedPathModeRecoveryJournal().Entries[0]
	var previous *durable.ManagedPathState
	if paths := before.ManagedPaths(); len(paths) != 0 {
		previous = &paths[0]
	}
	var mutation ManagedPathMutation
	var err error
	if paths := after.ManagedPaths(); len(paths) != 0 {
		path := paths[0]
		mutation, err = NewManagedPathCreateMutation(path.Subject(), []target.Target{target.TargetCodex}, path.Scope(), path.Destination(), path.ContentHash(), path.ContentKind(), path.FileMode(), previous)
		entry.Before = recoveryBeforePathDTO{}
	} else {
		mutation, err = NewManagedPathRemoveMutation(*previous, previous.ContentHash())
		entry.ExpectedAfter = recoveryExpectedPathDTO{}
	}
	if err != nil {
		t.Fatal(err)
	}
	mutation, err = mutation.WithHookHosts(hosts)
	if err != nil {
		t.Fatal(err)
	}
	mutations := []ManagedPathMutation{mutation}
	selections, err := EntrySelections(mutations, nil)
	if err != nil {
		t.Fatal(err)
	}
	evidence := testManagedPathEvidence(t, mutation.Subject(), mutation.Destination(), entry.Before.Existed, mutation.LiveHash())
	normalized, err := NormalizeCaptureMutations(mutations, nil, []observe.ManagedPathEvidence{evidence})
	if err != nil {
		t.Fatal(err)
	}
	entry.RemovalTransition = testRemovalTransition(entry)
	demands, err := removalDemandSetFromEntries([]recoveryEntry{entry})
	if err != nil {
		t.Fatal(err)
	}
	intents, err := canonicalRecoveryRemovalIntents(testRemovalIntents([]recoveryEntry{entry}))
	if err != nil {
		t.Fatal(err)
	}
	draft, err := NewOrdinaryDraft(input.operationID, input.createdAt, before, after, input.manifest, normalized, demands)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := draft.BeginEntry(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := draft.SupplyBefore(entry.Before.canonical()); err != nil {
		t.Fatal(err)
	}
	if err := draft.SupplyGlobalBinding(nil); err != nil {
		t.Fatal(err)
	}
	return closeOrdinaryRecordDraft(t, draft, intents...), selections
}

func reloadScript(t *testing.T, material OrdinaryEvidence) recoveryJournal {
	t.Helper()
	before, after, err := EncodeSnapshots(material.before, material.after, testStateCodec())
	if err != nil {
		t.Fatal(err)
	}
	wire, err := material.EncodeOrdinary(before, after)
	if err != nil {
		t.Fatal(err)
	}
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "journal.json")
	if err := os.WriteFile(path, wire, 0o600); err != nil {
		t.Fatal(err)
	}
	journal, err := loadRecoveryJournal(t.Context(), journalTestFilesystem(), path, testStateCodec())
	if err != nil {
		t.Fatal(err)
	}
	if !journal.StatefileBefore.Equal(material.before) || !journal.StatefileAfter.Equal(material.after) {
		t.Fatal("script evidence changed across ordinary recovery")
	}
	return journal
}

func TestScriptJournalBindsEachImageSeparatelyFromRollbackHosts(t *testing.T) {
	old := exactManagedPathModeRecoveryJournal().StatefileBefore
	original := old.ManagedPaths()[0]
	converted, err := original.WithHookAssetWork(nil, original.ConsumerTargets())
	if err != nil {
		t.Fatal(err)
	}
	current := scriptImage(t, converted, true)
	empty, err := original.WithHookAssetWork(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	literal := scriptImage(t, empty, false)
	withoutPath, err := current.WithManagedPaths(nil)
	if err != nil {
		t.Fatal(err)
	}
	hosts := []target.Target{target.TargetClaudeCode, target.TargetCodex}
	for _, tc := range []struct {
		name           string
		before, after  durable.Snapshot
		prior, targets []string
		physical       []target.Target
	}{
		{"older Codex to Claude substitution", old, current, []string{"codex"}, []string{"claude-code"}, hosts},
		{"known literal to substitution", literal, current, []string{}, []string{"claude-code"}, hosts},
		{"repair beside literal", literal, literal, nil, nil, hosts},
		{"new row beside retained input", withoutPath, current, nil, []string{"claude-code"}, hosts},
		{"retirement with last new fact", current, durable.EmptySnapshot(), []string{"claude-code"}, nil, hosts},
		{"path only retirement", statefileFor(empty), durable.EmptySnapshot(), nil, nil, []target.Target{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			material, selected := captureScript(t, tc.before, tc.after, tc.physical)
			journal := reloadScript(t, material)
			for _, entry := range []recoveryEntry{material.entries[0], journal.Entries[0]} {
				if !slices.Equal(entry.Targets, tc.targets) || entry.StateExpectedAfter.Managed != (len(tc.after.ManagedPaths()) != 0) || entry.StateBefore.Managed != (len(tc.before.ManagedPaths()) != 0) {
					t.Fatalf("incorrect image membership or projected targets: %+v", entry)
				}
				if (entry.StateBeforeIdentity == nil) != (tc.prior == nil) || tc.prior != nil && !slices.Equal(entry.StateBeforeIdentity.Targets, tc.prior) {
					t.Fatalf("before identity = %+v, want %v", entry.StateBeforeIdentity, tc.prior)
				}
				if entry.HookHostTargets == nil || !slices.Equal(entry.HookHostTargets, tc.physical) {
					t.Fatalf("lost host footprint: %#v", entry.HookHostTargets)
				}
				if _, err := selectedRecoveryEntryIndexes([]recoveryEntry{entry}, selected); err != nil {
					t.Fatal(err)
				}
			}
			if !journal.Entries[0].StateExpectedAfter.Managed {
				borrowed := journal.Entries[0]
				borrowed.Targets = []string{"claude-code"}
				if err := validateRecoveryEntries([]recoveryEntry{borrowed}); err == nil {
					t.Fatal("unmanaged after-image borrowed a nonempty identity")
				}
			}
			basis, err := journal.PlanningBasis(testOperationDir, "fingerprint", &selected)
			if err != nil {
				t.Fatal(err)
			}
			view := basis.PlanningEntries()[0]
			physical, err := view.PhysicalTargets()
			if err != nil || physical == nil || !slices.Equal(physical, tc.physical) {
				t.Fatal("recorded host targets", physical, err)
			}
			consumers, err := view.ConsumerTargets()
			if err != nil || !slices.Equal(targetStrings(consumers), tc.targets) {
				t.Fatal("recorded image targets", consumers, err)
			}
			selection, err := recovery.NewSelection(basis.Authority(), basis.SelectedIndexes())
			if err != nil {
				t.Fatal(err)
			}
			entry := journal.Entries[0]
			want := entry.ExpectedAfter
			observed := recovery.PathEvidence{Path: entry.Path, Exists: want.Existed, Kind: want.Kind, ContentHash: want.ContentHash, PathMode: want.PathMode}
			backup := recovery.BackupEvidence{BackupPath: entry.Before.BackupPath, Exists: true, Kind: entry.Before.Kind, ContentHash: entry.Before.ContentHash}
			var backups []recovery.BackupEvidence
			if entry.Before.Existed {
				backups = append(backups, backup)
			}
			plan, err := recovery.Classify(basis.Authority(), selection, tc.before, []recovery.PathEvidence{observed}, backups, ownership.EmptyRegistry())
			if err != nil || plan.Blocked() {
				t.Fatal("replay", plan.Actions(), err)
			}
			if !tc.before.Equal(tc.after) && plan.Classification() != recovery.ClassificationNeedsRollback {
				t.Fatal("wrong recovery phase", plan.Classification())
			}
			action := plan.Clone().GuardedActions()[0]
			if got := action.PhysicalTargets(); got == nil || !slices.Equal(got, tc.physical) || !slices.Equal(targetStrings(action.ConsumerTargets), tc.targets) {
				t.Fatalf("action hosts = %#v, image = %v", got, action.ConsumerTargets)
			}
		})
	}
}

func TestScriptJournalRejectsChangedIdentityAndHostEvidence(t *testing.T) {
	old := exactManagedPathModeRecoveryJournal().StatefileBefore
	original := old.ManagedPaths()[0]
	converted, err := original.WithHookAssetWork(nil, original.ConsumerTargets())
	if err != nil {
		t.Fatal(err)
	}
	hosts := []target.Target{target.TargetCodex, target.TargetClaudeCode, target.TargetCodex}
	material, selected := captureScript(t, old, scriptImage(t, converted, true), hosts)
	hosts[0] = target.TargetPi
	journal := reloadScript(t, material)
	entry := journal.Entries[0]
	if !slices.Equal(entry.HookHostTargets, []target.Target{target.TargetClaudeCode, target.TargetCodex}) {
		t.Fatal("footprint not canonical or caller-owned", entry.HookHostTargets)
	}
	for _, change := range []func(*recoveryEntry){
		func(e *recoveryEntry) { e.HookHostTargets = nil },
		func(e *recoveryEntry) { e.HookHostTargets = hookHostTargets{target.TargetClaudeCode} },
		func(e *recoveryEntry) { e.HookHostTargets = hookHostTargets{target.TargetCodex} },
		func(e *recoveryEntry) {
			e.HookHostTargets = hookHostTargets{target.TargetCodex, target.TargetClaudeCode}
		},
		func(e *recoveryEntry) {
			e.HookHostTargets = hookHostTargets{target.TargetClaudeCode, target.TargetCodex, target.TargetCodex}
		},
		func(e *recoveryEntry) {
			e.HookHostTargets = hookHostTargets{target.TargetClaudeCode, target.TargetCodex, target.TargetPi}
		},
		func(e *recoveryEntry) { e.Targets = []string{"codex"} },
		func(e *recoveryEntry) { e.Targets = nil },
		func(e *recoveryEntry) { e.StateBeforeIdentity = nil },
		func(e *recoveryEntry) { e.StateBefore.Managed = false },
		func(e *recoveryEntry) { e.StateIndependent = true },
	} {
		bad := journal
		bad.Entries = []recoveryEntry{entry}
		change(&bad.Entries[0])
		if err := validateRecoveryJournal(bad, testStateCodec()); err == nil {
			t.Fatalf("accepted changed evidence %+v", bad.Entries[0])
		}
	}
	for value, replacement := range map[string]string{
		`"targets":["codex"]`:                         `"targets":null`,
		`"targets":["claude-code"]`:                   `"targets":null`,
		`"hook_host_targets":["claude-code","codex"]`: `"hook_host_targets":null`,
	} {
		wire := nativeRecordJSON(t, entry)
		null := bytes.Replace(wire, []byte(value), []byte(replacement), 1)
		var changed recoveryEntry
		if err := json.Unmarshal(null, &changed); err == nil {
			bad := journal
			bad.Entries = []recoveryEntry{changed}
			if err := validateRecoveryJournal(bad, testStateCodec()); err == nil {
				t.Fatal("null erased required evidence", value)
			}
		}
	}
	entry.HookHostTargets = hookHostTargets{}
	if _, err := selectedRecoveryEntryIndexes([]recoveryEntry{entry}, selected); err == nil {
		t.Fatal("selection ignored changed script footprint")
	}
	wire := nativeRecordJSON(t, entry)
	if !bytes.Contains(wire, []byte(`"hook_host_targets":[]`)) || json.Unmarshal(bytes.Replace(wire, []byte(`"hook_host_targets":[]`), []byte(`"hook_host_targets":null`), 1), &entry) == nil {
		t.Fatal("empty host set is missing or null was accepted")
	}
}

func TestScriptJournalPreservesHistoricalProtectionAndOtherPlacements(t *testing.T) {
	old := exactManagedPathModeRecoveryJournal()
	wire, err := marshalRecoveryJournal(old, testStateCodec())
	if err != nil || bytes.Contains(wire, []byte("hook_host_targets")) {
		t.Fatal("historical journal changed shape", err)
	}
	fixture := nativeJournalFixture(t)
	fixture.record.Entries = old.Entries
	nativeWire, err := marshalNativeJournalRecord(t.Context(), fixture.record, old.StatefileBefore, old.StatefileAfter, fixture.codec)
	if err != nil || bytes.Contains(nativeWire, []byte("hook_host_targets")) {
		t.Fatal("legacy native entry did not preserve historical protection", err)
	}
	entry := old.Entries[0]
	want := []target.Target{target.TargetCodex}
	view, err := recordedPathEntryView(entry).PhysicalTargets()
	if err != nil || !slices.Equal(view, want) {
		t.Fatal("historical view", view, err)
	}
	action, err := recoveryActionFromEntryForTest(entry)
	if err != nil || !slices.Equal(action.PhysicalTargets(), want) {
		t.Fatal("historical action", action.PhysicalTargets(), err)
	}
	entry.Targets = nil
	if err := validateRecoveryEntries([]recoveryEntry{entry}); err == nil {
		t.Fatal("historical entry accepted without consumers")
	}
	other := defaultRecoveryEntry()
	other.HookHostTargets = hookHostTargets{}
	if err := validateRecoveryEntries([]recoveryEntry{other}); err == nil {
		t.Fatal("non-script entry accepted hook hosts")
	}
	path := old.StatefileBefore.ManagedPaths()[0]
	if _, err := NewManagedPathCreateMutation(path.Subject(), nil, path.Scope(), beforeStatefile().ManagedPaths()[0].Destination(), path.ContentHash(), path.ContentKind(), path.FileMode(), nil); err == nil {
		t.Fatal("consumerless mutation accepted outside script placement")
	}
	unbound, err := NewManagedPathCreateMutation(path.Subject(), nil, path.Scope(), path.Destination(), path.ContentHash(), path.ContentKind(), path.FileMode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EntrySelections([]ManagedPathMutation{unbound}, nil); err == nil {
		t.Fatal("new script entry omitted its footprint")
	}
	if _, err := unbound.WithHookHosts([]target.Target{target.TargetPi}); err == nil {
		t.Fatal("unsupported script host accepted")
	}
}

func TestScriptJournalNativeReplayAndHostTampering(t *testing.T) {
	old := exactManagedPathModeRecoveryJournal().StatefileBefore
	path, err := old.ManagedPaths()[0].WithHookAssetWork(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	confirmed := scriptImage(t, path, true)
	hosts := []target.Target{target.TargetClaudeCode, target.TargetCodex}
	for _, tc := range []struct {
		name          string
		before, after durable.Snapshot
		physical      []target.Target
	}{
		{"old to new", old, confirmed, hosts},
		{"new to older encoding", statefileFor(path), durable.EmptySnapshot(), []target.Target{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := nativeJournalFixture(t)
			fixture.codec = testStateCodec()
			join := func(image, native durable.Snapshot) durable.Snapshot {
				combined, err := image.WithManagedProjections(image.ManagedPaths(), append(image.ManagedAggregates(), native.ManagedAggregates()...))
				if err != nil {
					t.Fatal(err)
				}
				return combined
			}
			fixture.before, fixture.after = join(tc.before, fixture.before), join(tc.after, fixture.after)
			material, selected := captureScript(t, fixture.before, fixture.after, tc.physical)
			fixture.record.OperationID, fixture.record.CreatedAt, fixture.record.ManifestRootProvenance = material.operationID, material.createdAt, material.manifest
			journal, err := native17RecordFixture(t, fixture).reconstruct(t.Context(), fixture.codec)
			if err != nil {
				t.Fatal(err)
			}
			journal, err = journal.WithOrdinaryEvidence(material)
			if err != nil {
				t.Fatal(err)
			}
			content, err := journal.Encode(t.Context(), fixture.codec)
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := decodeNativeJournalRecord(t.Context(), content, fixture.codec)
			if err != nil || !loaded.Before().Equal(fixture.before) || !loaded.After().Equal(fixture.after) {
				t.Fatal("native script evidence changed", err)
			}
			for _, record := range []Native{journal, loaded} {
				if _, err := selectedRecoveryEntryIndexes(record.record.Entries, selected); err != nil {
					t.Fatal(err)
				}
				views, err := record.RecordedEntries()
				if err != nil {
					t.Fatal(err)
				}
				got, err := views[0].PhysicalTargets()
				if err != nil || got == nil || !slices.Equal(got, tc.physical) {
					t.Fatal("native host footprint", got, err)
				}
				entries, err := record.OrdinaryEntries(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				entry := record.record.Entries[0]
				before := entry.Before
				observed := recovery.PathEvidence{Path: entry.Path, Exists: before.Existed, Kind: before.Kind, ContentHash: before.ContentHash, PathMode: before.PathMode}
				assessment, err := recovery.AssessEntries(entries, []recovery.PathEvidence{observed}, nil)
				if err != nil || !assessment.MatchesBefore() || !slices.Equal(assessment.Actions()[0].PhysicalTargets(), tc.physical) {
					t.Fatal("native action footprint", err)
				}
			}
			var wire native17JournalRecord
			if err := json.Unmarshal(content, &wire); err != nil {
				t.Fatal(err)
			}
			wire.Entries[0].HookHostTargets = nil
			if _, err := decodeNativeJournalRecord(t.Context(), nativeRecordJSON(t, wire), fixture.codec); err == nil {
				t.Fatal("native recovery accepted stripped script authority")
			}
		})
	}
}

func TestScriptJournalWithdrawalNeedsOnlyState(t *testing.T) {
	input, _ := ordinaryRecordDraftInput(t)
	original := exactManagedPathModeRecoveryJournal().StatefileBefore.ManagedPaths()[0]
	retained, err := original.RetainInstallation()
	if err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []bool{false, true} {
		work := func(targets ...target.Target) durable.Snapshot {
			var prepared, older []target.Target
			if legacy {
				older = targets
			} else {
				prepared = targets
			}
			path, err := retained.WithHookAssetWork(prepared, older)
			if err != nil {
				t.Fatal(err)
			}
			return statefileFor(path)
		}
		before, after := work(target.TargetClaudeCode, target.TargetCodex), work(target.TargetClaudeCode)
		draft, err := NewOrdinaryDraft(input.operationID, input.createdAt, before, after, input.manifest, nil, input.removalDemands)
		if err != nil {
			t.Fatal(err)
		}
		journal := reloadScript(t, closeOrdinaryRecordDraft(t, draft))
		if len(journal.Entries) != 0 || len(journal.RemovalIntents) != 0 {
			t.Fatal("State-only withdrawal invented a physical effect")
		}
	}
}
