// Package journalfixture prepares capture inputs shared by journal and recovery tests.
package journalfixture

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired/entity"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/mutation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/outputtest"
)

// PathCapture normalizes one managed path mutation with its observed baseline.
func PathCapture(t *testing.T, kind journalrecord.CaptureKind, scope target.Scope, destination output.Destination, liveHash artifact.ContentHash, contentKind realization.PathProjectionContentKind) journalrecord.CaptureMutation {
	t.Helper()
	subject := SkillSubject(t, "capture")
	consumers := []target.Target{target.TargetCodex}
	exists := kind != journalrecord.CaptureCreate
	mode, permissions := os.FileMode(0), realization.PathPermissionsNone
	if contentKind == realization.PathProjectionFile {
		mode, permissions = 0o600, realization.PathPermissionsExact
	}
	var mutation journalrecord.ManagedPathMutation
	var err error
	if !exists {
		mutation, err = journalrecord.NewManagedPathCreateMutation(subject, consumers, scope, destination, artifact.HashFileContent([]byte("capture expected")), contentKind, mode, nil)
	} else {
		previous, previousErr := durable.NewManagedPathState(subject, consumers, scope, destination, liveHash, contentKind, permissions, mode)
		if previousErr != nil {
			t.Fatal(previousErr)
		}
		switch kind {
		case journalrecord.CaptureReplace:
			mutation, err = journalrecord.NewManagedPathReplaceMutation(subject, consumers, scope, destination, liveHash, liveHash, contentKind, mode, previous)
		case journalrecord.CaptureRecord:
			mutation, err = journalrecord.NewManagedPathRecordMutation(subject, consumers, scope, destination, liveHash, liveHash, contentKind, mode, &previous)
		default:
			t.Fatalf("unsupported capture fixture kind %q", kind)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	evidence := PathEvidence(t, subject, destination, exists, liveHash)
	values, err := journalrecord.NormalizeCaptureMutations([]journalrecord.ManagedPathMutation{mutation}, nil, []observe.ManagedPathEvidence{evidence})
	if err != nil || len(values) != 1 {
		t.Fatal("normalize managed capture fixture", err)
	}
	return values[0]
}

// SkillSubject identifies a skill installed in the project agents directory.
func SkillSubject(t *testing.T, name string) topology.SubjectID {
	t.Helper()
	id, err := entity.New(entity.KindSkill, name)
	if err != nil {
		t.Fatalf("entity.New returned error: %v", err)
	}
	subject, err := topologyprojection.Subject(id, "skill.project.agents")
	if err != nil {
		t.Fatalf("projection.Subject returned error: %v", err)
	}
	return subject
}

// PathEvidence records a path observation without permission bits.
func PathEvidence(
	t *testing.T,
	subject topology.SubjectID,
	destination output.Destination,
	exists bool,
	contentHash artifact.ContentHash,
) observe.ManagedPathEvidence {
	t.Helper()
	evidence, err := observe.NewManagedPathEvidence(subject, destination, exists, contentHash, 0)
	if err != nil {
		t.Fatalf("NewManagedPathEvidence returned error: %v", err)
	}
	return evidence
}

// GlobalEntry captures a global directory creation with its ownership claim.
func GlobalEntry(t *testing.T, destination output.Destination, path string, binding *journalrecord.GlobalBinding) journalrecord.PathEntry {
	t.Helper()
	provenance, err := rootedpath.NewAuthorityProvenance(t.TempDir(), string(artifact.HashFileContent([]byte("global manifest"))), string(artifact.HashFileContent([]byte("global mount"))))
	if err != nil {
		t.Fatal(err)
	}
	value := PathCapture(t, journalrecord.CaptureCreate, target.ScopeGlobal, destination, "", realization.PathProjectionDirectory)
	demands, err := recovery.NewRemovalDemandSet(nil)
	if err != nil {
		t.Fatal(err)
	}
	state, err := durable.NewManagedPathState(value.Subject(), value.ConsumerTargets(), value.Scope(), value.Destination(), value.DesiredHash(), value.ContentKind(), realization.PathPermissionsNone, 0)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := journalrecord.NewOrdinaryDraft("global-view", time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), durable.EmptySnapshot(), Snapshot(t, state), provenance, []journalrecord.CaptureMutation{value}, demands)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := draft.BeginEntry(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := draft.SupplyBefore(recovery.BeforePathState{}); err != nil {
		t.Fatal(err)
	}
	if err := draft.SupplyGlobalBinding(binding); err != nil {
		t.Fatal(err)
	}
	if err := draft.CloseEntries(); err != nil {
		t.Fatal(err)
	}
	if err := draft.SupplyRemovalIntents(nil); err != nil {
		t.Fatal(err)
	}
	observation, err := mutation.ObserveDirectoryEntryAuthority(path)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	owner, err := stateauthority.New(pathtest.Exact(filepath.Join(root, "state.json")), filepath.Join(root, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var transitions []ownershipmutation.ClaimTransition
	var intents []ownership.ProvisionalAcquireIntent
	if exact, present := observation.Exact(); present {
		address, err := ownership.NewManagedAddressFromLegacy(exact, "")
		if err != nil {
			t.Fatal(err)
		}
		transition, err := ownershipmutation.NewAcquireTransition(address, owner, "global-view")
		if err != nil {
			t.Fatal(err)
		}
		transitions = []ownershipmutation.ClaimTransition{transition}
	} else {
		provisional, present := observation.Provisional()
		if !present {
			t.Fatal("global capture has no path observation")
		}
		intent, err := ownership.NewProvisionalAcquireIntentFromLegacy(destination, "", provisional, owner, "global-view")
		if err != nil {
			t.Fatal(err)
		}
		intents = []ownership.ProvisionalAcquireIntent{intent}
	}
	if err := draft.BeginClaimCoverage(transitions, intents); err != nil {
		t.Fatal(err)
	}
	if _, present, err := draft.NextClaimAuthority(t.Context()); err != nil {
		t.Fatal(err)
	} else if present {
		if err := draft.BindClaimAuthority(observation); err != nil {
			t.Fatal(err)
		}
		if _, present, err := draft.NextClaimAuthority(t.Context()); err != nil || present {
			t.Fatal("global capture has another authority demand", err)
		}
	}
	evidence, err := draft.Finish()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := evidence.RecordedEntries()
	if err != nil || len(entries) != 1 {
		t.Fatal("global capture lost its entry", err)
	}
	return entries[0]
}

// Snapshot wraps one managed path in a journal state image.
func Snapshot(t *testing.T, path durable.ManagedPathState) durable.Snapshot {
	t.Helper()
	snapshot, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{path}})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

// ProjectInstruction builds the recorded file for a project instruction.
func ProjectInstruction(t *testing.T, name string, consumer target.Target, hash artifact.ContentHash) durable.ManagedPathState {
	t.Helper()
	var placement, path string
	switch consumer {
	case target.TargetCodex:
		placement, path = "instructions.project.agents", "AGENTS.md"
	case target.TargetClaudeCode:
		placement, path = "instructions.project.claude", "CLAUDE.md"
	default:
		t.Fatalf("unsupported instruction target %q", consumer)
	}
	id, err := entity.New(entity.KindInstructions, name)
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.Subject(id, placement)
	if err != nil {
		t.Fatal(err)
	}
	row, err := durable.NewManagedPathState(subject, []target.Target{consumer}, target.ScopeProject, outputtest.Parse(t, path), hash, realization.PathProjectionFile, realization.PathPermissionsExecutableClass, 0)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// ProjectRecord pairs a project instruction record with its evidence and prior state.
func ProjectRecord(
	t *testing.T,
	contentHash artifact.ContentHash,
) (journalrecord.ManagedPathMutation, observe.ManagedPathEvidence, durable.Snapshot) {
	t.Helper()
	previous := ProjectInstruction(t, "shared", target.TargetCodex, contentHash)
	mutation, err := journalrecord.NewManagedPathRecordMutation(
		previous.Subject(),
		previous.ConsumerTargets(),
		previous.Scope(),
		previous.Destination(),
		contentHash,
		contentHash,
		previous.ContentKind(),
		0o600,
		&previous,
	)
	if err != nil {
		t.Fatalf("NewManagedPathRecordMutation returned error: %v", err)
	}
	evidence, err := observe.NewManagedPathEvidence(
		previous.Subject(),
		previous.Destination(),
		true,
		contentHash,
		0o600,
	)
	if err != nil {
		t.Fatalf("NewManagedPathEvidence returned error: %v", err)
	}
	return mutation, evidence, Snapshot(t, previous)
}

// ProjectRoot captures the manifest directory for a journal operation.
func ProjectRoot(t *testing.T, root string) *rootedpath.CapturedRoot {
	t.Helper()
	captured, err := rootedpath.CaptureRoot(root)
	if err != nil {
		t.Fatalf("CaptureRoot(%q) returned error: %v", root, err)
	}
	return captured
}
