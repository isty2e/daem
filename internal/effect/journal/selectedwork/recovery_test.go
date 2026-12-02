package selectedwork

import (
	"fmt"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"

	"github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/workmeasure"
)

type stagedImages struct {
	content  []byte
	payloads []record.SelectedPayload
}

func (s stagedImages) Encode() ([]byte, error)            { return s.content, nil }
func (s stagedImages) Payloads() []record.SelectedPayload { return s.payloads }

func TestRecoveryAdmissionProjectsRealActiveRetirementReservation(t *testing.T) {
	value := stagedImages{content: make([]byte, 1024), payloads: make([]record.SelectedPayload, 24)}
	for i := range value.payloads {
		value.payloads[i].Size = 16 << 10
	}
	limits, err := JournalTree(int64(len(value.content)), value.payloads)
	if err != nil {
		t.Fatal(err)
	}
	actual, _ := workmeasure.NewArtifactWork(limits.MaximumEntries(), limits.MaximumBytes())
	root, id := "/project/recovery", "20261202T000000.000000000Z-apply"
	measured := physicalwork.NewCaptureBudget(nil)
	if err := measured.AdmitRetirementDirectoryObservation(actual); err != nil {
		t.Fatal(err)
	}
	if err := measured.ReserveImmutableActiveRetirementTree(actual, int64(len(value.content)), 2*components(root)); err != nil {
		t.Fatal(err)
	}
	minimumBytes := physicalwork.MaximumPhysicalBytes - measured.RemainingBytes()
	if minimumBytes <= actual.Bytes() {
		t.Fatal("test must distinguish staging capacity and live retirement reserve")
	}
	for _, low := range []bool{false, true} {
		credit := 2 * minimumBytes
		if low {
			credit = minimumBytes - 1
		}
		budget := physicalwork.NewCaptureBudget(nil)
		if err := budget.AdmitPhysicalWork(0, 0, budget.RemainingBytes()-credit); err != nil {
			t.Fatal(err)
		}
		if err := reserve(root, id, value, 0, budget, false); (err != nil) != low {
			t.Fatalf("credit=%d retirement minimum=%d refusal=%v", credit, minimumBytes, err)
		}
	}
}

func TestSkillRecoveryAdmissionLargeFlatRecordWithoutPhysicalPayloads(t *testing.T) {
	const fileCount = 4000
	const id = "20261202T000000.000000000Z-apply"
	for _, test := range []struct {
		bytes  int64
		reject bool
	}{{150 << 10, false}, {210 << 10, true}} {
		t.Run(fmt.Sprint(test.bytes), func(t *testing.T) {
			var names []string
			var effects []record.SkillMemberEffect
			for i := range fileCount {
				name := fmt.Sprintf("member-%04d", i)
				names = append(names, name)
				before := record.SkillMemberState{Kind: record.SkillFile, Mode: 0o600, Size: test.bytes, Digest: record.Fingerprint([]byte("before"))}
				after := before
				after.Digest = record.Fingerprint([]byte("after"))
				effects = append(effects, record.SkillMemberEffect{Path: name, Before: before, After: after})
			}
			members, err := artifact.NewTreeMembers(names)
			if err != nil {
				t.Fatal(err)
			}
			entityID, err := entity.New(entity.KindSkill, "flat")
			if err != nil {
				t.Fatal(err)
			}
			subject, err := topologyprojection.Subject(entityID, "skill.project.agents")
			if err != nil {
				t.Fatal(err)
			}
			logical, err := output.Parse(".agents/skills/flat")
			if err != nil {
				t.Fatal(err)
			}
			state, err := durable.NewManagedPathState(subject, []target.Target{target.TargetCodex}, target.ScopeProject, logical, artifact.InstalledFileHash([]byte("fixture")), realization.PathProjectionDirectory, realization.PathPermissionsNone, 0)
			if err != nil {
				t.Fatal(err)
			}
			state, err = state.WithTreeMembers(members)
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{state}})
			if err != nil {
				t.Fatal(err)
			}
			p := record.SkillPlacement{Scope: target.ScopeProject, Destination: logical.String(), HostPath: "/project/.agents/skills/flat", RootPath: "/project", RootObject: record.Fingerprint([]byte("root")), RootMount: record.Fingerprint([]byte("mount")), Installed: names, Desired: names, Effects: effects}
			value, err := record.NewSkill(id, snapshot, snapshot, []record.SkillPlacement{p}, statefile.Codec{})
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := value.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := JournalTree(int64(len(encoded)), value.Payloads()); err != nil {
				t.Fatalf("both trees must fit staging: %v", err)
			}
			if err := ReserveInvocation("/project/state/recovery", id, value, 2*fileCount+2, physicalwork.NewCaptureBudget(nil)); (err != nil) != test.reject {
				t.Fatalf("admission error=%v, want refusal=%v", err, test.reject)
			}
		})
	}
}
