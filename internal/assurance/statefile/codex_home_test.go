package statefile

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/effectpostcondition"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/outputtest"
	"github.com/isty2e/daem/test/testkit/carrierfixture"
)

func TestStatePreservesLocatedAndLegacyCodexOperations(t *testing.T) {
	root := t.TempDir()
	statePath := filepath.Join(root, "state.json")
	owner, err := stateauthority.New(pathtest.Exact(statePath), filepath.Join(root, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	homePath := filepath.Join(root, "custom-home")
	home, err := pathauthority.NewReference(pathtest.Exact(homePath), homePath)
	if err != nil {
		t.Fatal(err)
	}
	self, err := pathauthority.NewReference(owner.StatefileAuthority(), statePath)
	if err != nil {
		t.Fatal(err)
	}

	pending := func(name string) durablecarrier.PendingCarrierInstall {
		record := carrierfixture.CodexRecord(t, name)
		identity, admitted, err := durablecarrier.ManagedCarrierIdentityFromLockedRecord(record)
		if err != nil || !admitted {
			t.Fatalf("Codex fixture was not admitted: %v", err)
		}
		request, err := lock.DelegatedOperationRequest(record, lock.OperationInstall)
		if err != nil {
			t.Fatal(err)
		}
		install, err := durablecarrier.NewPendingCarrierInstall(owner, identity, request)
		if err != nil {
			t.Fatal(err)
		}
		return install
	}
	legacy := pending("legacy")
	install, err := pending("install").WithCodexHome(home)
	if err != nil {
		t.Fatal(err)
	}
	remove := pending("remove")
	claim, err := durablecarrier.NewManagedCarrierClaim(owner, remove.Identity(), remove.InstallRequest(), durablecarrier.ClaimProvenanceInstalledObserved)
	if err != nil {
		t.Fatal(err)
	}
	claim, err = claim.WithCodexHome(home)
	if err != nil {
		t.Fatal(err)
	}
	removeRequest, err := lock.DelegatedOperationRequest(carrierfixture.CodexRecord(t, "remove"), lock.OperationRemove)
	if err != nil {
		t.Fatal(err)
	}
	requirements, err := effectpostcondition.NewSet([]effectpostcondition.Requirement{effectpostcondition.CarrierArtifactsAbsent})
	if err != nil {
		t.Fatal(err)
	}
	baselines, err := durablecarrier.NewEffectBaselineSet(nil)
	if err != nil {
		t.Fatal(err)
	}
	removal, err := durablecarrier.NewPendingCarrierRemoval(claim, removeRequest, requirements, baselines)
	if err != nil {
		t.Fatal(err)
	}
	hashes, err := artifact.NewDirectoryEvidenceBuilder().Hashes()
	if err != nil {
		t.Fatal(err)
	}
	subject := testV9ProjectionSubject(t, entity.KindSkill, "audit", "skill.project.agents")
	row, err := durable.NewManagedPathState(subject, []target.Target{target.TargetCodex}, target.ScopeProject, outputtest.Parse(t, ".agents/skills/audit"), hashes.Installed, realization.PathProjectionDirectory, realization.PathPermissionsNone, 0)
	if err != nil {
		t.Fatal(err)
	}
	members, err := artifact.NewTreeMembers([]string{})
	if err != nil {
		t.Fatal(err)
	}
	row, err = row.WithTreeMembers(members)
	if err != nil {
		t.Fatal(err)
	}
	facts, err := durable.NewSnapshot(durable.SnapshotInput{
		OrdinaryCodexHome:      home,
		ManagedPaths:           []durable.ManagedPathState{row, ordinaryCodexInstructionState(t)},
		PendingCarrierInstalls: []durablecarrier.PendingCarrierInstall{legacy, install},
		PendingCarrierRemovals: []durablecarrier.PendingCarrierRemoval{removal},
	})
	if err != nil {
		t.Fatal(err)
	}

	plain, err := Marshal(facts)
	if err != nil {
		t.Fatal(err)
	}
	image, err := NewStateImage(facts, self)
	if err != nil {
		t.Fatal(err)
	}
	located, err := MarshalImage(image)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		content []byte
		self    pathauthority.Reference
		version string
		older   string
	}{
		{"plain", plain, pathauthority.Reference{}, "18", "16"},
		{"located", located, self, "19", "17"},
	} {
		t.Run(test.name, func(t *testing.T) {
			decoded, reference, err := DecodePersisted(t.Context(), test.content)
			if err != nil || !decoded.Equal(facts) || !reference.Equal(test.self) {
				t.Fatalf("state round trip lost a home, legacy operation, or self reference: %v", err)
			}

			var fields map[string]json.RawMessage
			if err := json.Unmarshal(test.content, &fields); err != nil {
				t.Fatal(err)
			}
			if string(fields["version"]) != test.version {
				t.Fatalf("version=%s want %s", fields["version"], test.version)
			}
			fields["version"] = json.RawMessage(test.older)
			older, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := DecodePersisted(t.Context(), older); err == nil {
				t.Fatal("older state envelope admitted a Codex home fact")
			}

			transferred, err := owner.WithStatefile(pathtest.Exact(filepath.Join(root, "moved.json")))
			if err != nil {
				t.Fatal(err)
			}
			moved, err := decoded.TransferAuthority(owner, transferred)
			if err != nil {
				t.Fatal(err)
			}
			if !moved.PendingCarrierInstalls()[0].CodexHome().Equal(home) ||
				!moved.OrdinaryCodexHome().Equal(home) ||
				!moved.PendingCarrierInstalls()[1].CodexHome().IsZero() ||
				!moved.PendingCarrierRemovals()[0].Claim().CodexHome().Equal(home) {
				t.Fatal("state authority transfer changed the original Codex home facts")
			}
		})
	}
}

func TestStateOrdinaryCodexPlacementIsVersionedAndRetiresWithItsOutputs(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "codex")
	home, err := pathauthority.NewReference(pathtest.Exact(directory), directory)
	if err != nil {
		t.Fatal(err)
	}
	row := ordinaryCodexInstructionState(t)
	legacy, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{row}})
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := legacy.WithOrdinaryCodexHome(legacy, home)
	if err != nil {
		t.Fatal(err)
	}

	data, err := Marshal(recorded)
	if err != nil {
		t.Fatal(err)
	}
	decoded, _, err := DecodePersisted(t.Context(), data)
	if err != nil || !decoded.Equal(recorded) {
		t.Fatalf("round trip lost ordinary Codex placement: %v", err)
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["version"]) != "18" {
		t.Fatalf("ordinary Codex home selects v18, got %s", fields["version"])
	}
	fields["version"] = json.RawMessage("14")
	invalid, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecodePersisted(t.Context(), invalid); err == nil {
		t.Fatal("made a physical home binding readable as an older record")
	}

	removed, err := decoded.WithManagedPaths(nil)
	if err != nil || !removed.OrdinaryCodexHome().IsZero() {
		t.Fatalf("last retirement retained the home: %v", err)
	}
}

func ordinaryCodexInstructionState(t *testing.T) durable.ManagedPathState {
	t.Helper()
	subject := testV9ProjectionSubject(t, entity.KindInstructions, "guide", "instructions.global.codex")
	hashes, err := artifact.NewDirectoryEvidenceBuilder().Hashes()
	if err != nil {
		t.Fatal(err)
	}
	row, err := durable.NewManagedPathState(subject, []target.Target{target.TargetCodex}, target.ScopeGlobal, outputtest.Parse(t, "~/.codex/AGENTS.md"), hashes.Installed, realization.PathProjectionFile, realization.PathPermissionsExecutableClass, 0)
	if err != nil {
		t.Fatal(err)
	}
	return row
}
