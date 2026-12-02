package record

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
)

func TestInventoryDecodesPayloadsForChangedMembersAndSelectedFiles(t *testing.T) {
	root := t.TempDir()
	provenance := testRecoveryManifestRootProvenance()
	before, after := []byte("local edit"), []byte("locked")
	stateBefore, stateAfter := Fingerprint([]byte("before state")), Fingerprint([]byte("after state"))
	members := []string{"SKILL.md", "guide.md"}

	skill := Skill{wire: skillWire{
		Version: 26, Operation: skillOperation, ID: testOperationID, Before: stateBefore, After: stateAfter,
		Placements: []SkillPlacement{{
			Scope: target.ScopeProject, Destination: "skills/tool", HostPath: filepath.Join(root, "skills", "tool"),
			RootPath: root, RootObject: provenance.ObjectFingerprint, RootMount: provenance.MountFingerprint,
			Installed: members, Desired: members,
			Effects: []SkillMemberEffect{{
				Path:   "guide.md",
				Before: SkillMemberState{Kind: SkillFile, Mode: 0o600, Size: int64(len(before)), Digest: Fingerprint(before)},
				After:  SkillMemberState{Kind: SkillFile, Mode: 0o600, Size: int64(len(after)), Digest: Fingerprint(after)},
			}},
		}},
	}}
	file := SelectedFile{wire: selectedFileWire{
		Version: 27, Operation: selectedFileOperation, ID: testOperationID, Before: stateBefore, After: stateAfter,
		Placements: []SelectedFilePlacement{{
			SubjectKey: "instructions:project", Projection: "instructions.project.agents", Consumers: []target.Target{target.TargetCodex},
			Scope: target.ScopeProject, Destination: "AGENTS.md", HostPath: filepath.Join(root, "AGENTS.md"),
			RootPath: root, RootObject: provenance.ObjectFingerprint, RootMount: provenance.MountFingerprint,
			ParentObject: provenance.ObjectFingerprint, ParentMount: provenance.MountFingerprint,
			InstalledBaseline: artifact.HashFileContent(before), DesiredSource: artifact.HashFileContent(after),
			DesiredInstalled: artifact.InstalledFileHash(after), Permissions: realization.PathPermissionsExecutableClass,
			After: SelectedFileImage{Present: true, Mode: 0o600, Size: int64(len(after)), Digest: Fingerprint(after)},
		}},
	}}

	for _, tc := range []struct {
		name   string
		record SelectedPayloadRecord
		want   []SelectedPayload
	}{
		{"one changed skill member", skill, []SelectedPayload{
			{Name: "0-0-before", Size: int64(len(before)), Digest: Fingerprint(before)},
			{Name: "0-0-after", Size: int64(len(after)), Digest: Fingerprint(after)},
		}},
		{"missing selected file", file, []SelectedPayload{
			{Name: "0-after", Size: int64(len(after)), Digest: Fingerprint(after)},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := tc.record.Encode()
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := DecodeOrdinaryOrSelectedSnapshot(t.Context(), privateJournalSnapshotForTest(t, data), FileName, testStateCodec())
			if err != nil {
				t.Fatal(err)
			}
			record, ok := loaded.SelectedPayloadRecord()
			if !ok {
				t.Fatal("selected payloads not available on the decoded journal")
			}
			if got := record.Payloads(); !slices.Equal(got, tc.want) {
				t.Fatalf("images = %v, want %v", got, tc.want)
			}
		})
	}
}
