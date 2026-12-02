package record

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/encoding/jsonstrict"
)

// Loaded records retain decoded family facts and native codec custody. Neither
// this value nor its projections prove publication or grant execution rights.
type Loaded struct {
	selected     *SelectedContribution
	skill        *Skill
	selectedFile *SelectedFile
	ordinary     *Ordinary
	native       *Native
	release      *NativeRelease
	nativeCodec  durable.SnapshotCodec
}

// WithTreeBaseline binds the supplied digest pair to a recorded physical
// directory. The admitted wire record and its authority fingerprint stay intact.
func (record Loaded) WithTreeBaseline(proof recovery.TreeBaseline) (Loaded, error) {
	if proof.Empty() {
		return record, nil
	}
	var entries []recoveryEntry
	if ordinary, ok := record.Ordinary(); ok {
		entries = ordinary.record.Entries
		ordinary.treeBaseline = ordinary.treeBaseline.With(proof)
		record.ordinary = &ordinary
	} else if native, ok := record.Native(); ok {
		entries = native.record.Entries
		native.treeBaseline = native.treeBaseline.With(proof)
		record.native = &native
	}
	for _, entry := range entries {
		if proof.Matches(entry.Before.Kind, entry.Before.ContentHash) || proof.Matches(entry.ExpectedAfter.Kind, entry.ExpectedAfter.ContentHash) {
			return record, nil
		}
	}
	return Loaded{}, fmt.Errorf("baseline tree does not match a recorded directory in the active journal")
}

func (record Loaded) Initialized() bool {
	if record.selectedFile != nil {
		return record.selected == nil && record.skill == nil && record.ordinary == nil && record.native == nil && record.release == nil && record.nativeCodec == nil && record.selectedFile.Validate() == nil
	}
	if record.selected != nil {
		return record.skill == nil && record.ordinary == nil && record.native == nil && record.release == nil && record.nativeCodec == nil && record.selected.Validate() == nil
	}
	if record.skill != nil {
		return record.ordinary == nil && record.native == nil && record.release == nil && record.nativeCodec == nil && record.skill.Validate() == nil
	}
	if record.ordinary != nil {
		return record.native == nil && record.release == nil && record.nativeCodec == nil && record.ordinary.Validate() == nil
	}
	if record.native != nil {
		return record.release == nil && record.nativeCodec != nil && record.native.requireNativeValue() == nil
	}
	return record.release != nil && record.nativeCodec != nil && record.release.Validate() == nil
}

// ClaudeHookPlacement reports the recorded lookup for a managed hook, never
// permission to use a path supplied by the journal.
func (record Loaded) ClaudeHookPlacement() (durable.ClaudeHookSettings, error) {
	if selected, ok := record.SelectedContribution(); ok {
		return selected.ClaudeHookPlacement()
	}
	if ordinary, ok := record.Ordinary(); ok {
		return ordinary.record.StatefileBefore.ClaudeHookPlacementForTransition(ordinary.record.StatefileAfter)
	}
	if native, ok := record.Native(); ok {
		return native.Before().ClaudeHookPlacementForTransition(native.After())
	}
	return durable.ClaudeHookSettings{}, nil
}

func (record Loaded) SelectedContribution() (SelectedContribution, bool) {
	if record.selected == nil || !record.Initialized() {
		return SelectedContribution{}, false
	}
	return *record.selected, true
}

func DecodeSelectedContributionSnapshot(ctx context.Context, snapshot mutationfs.RegularFileSnapshot, _ string, _ durable.SnapshotCodec) (Loaded, error) {
	if err := ctx.Err(); err != nil {
		return Loaded{}, err
	}
	if snapshot.Identity() == nil || snapshot.Identity().Kind() != mutationfs.EntryKindFile {
		return Loaded{}, fmt.Errorf("selected contribution journal snapshot is uninitialized")
	}
	record, err := DecodeSelectedContribution(snapshot.Content())
	if err != nil {
		return Loaded{}, err
	}
	return Loaded{selected: &record}, nil
}

func (record Loaded) Skill() (Skill, bool) {
	if record.skill == nil || !record.Initialized() {
		return Skill{}, false
	}
	return *record.skill, true
}

func (record Loaded) Ordinary() (Ordinary, bool) {
	if !record.Initialized() || record.ordinary == nil {
		return Ordinary{}, false
	}
	return *record.ordinary, true
}

func (record Loaded) Native() (Native, bool) {
	if !record.Initialized() || record.native == nil {
		return Native{}, false
	}
	return *record.native, true
}

func (record Loaded) NativeRelease() (NativeRelease, bool) {
	if !record.Initialized() || record.release == nil {
		return NativeRelease{}, false
	}
	return *record.release, true
}

// OperationID returns the decoded operation identity, or an empty string for zero.
func (record Loaded) SelectedFile() (SelectedFile, bool) {
	if !record.Initialized() || record.selectedFile == nil {
		return SelectedFile{}, false
	}
	return *record.selectedFile, true
}

func (record Loaded) SelectedPayloadRecord() (SelectedPayloadRecord, bool) {
	if value, ok := record.Skill(); ok {
		return value, true
	}
	if value, ok := record.SelectedFile(); ok {
		return value, true
	}
	return nil, false
}

func (record Loaded) OperationID() string {
	if !record.Initialized() {
		return ""
	}
	if record.selectedFile != nil {
		return record.selectedFile.OperationID()
	}
	if record.selected != nil {
		return record.selected.OperationID()
	}
	if record.skill != nil {
		return record.skill.OperationID()
	}
	if record.ordinary != nil {
		return record.ordinary.OperationID()
	}
	if record.release != nil {
		return record.release.OperationID()
	}
	return record.native.OperationID()
}

func (record Loaded) AuthorityFingerprint(ctx context.Context, codec durable.SnapshotCodec) (string, error) {
	if !record.Initialized() {
		return "", fmt.Errorf("loaded recovery journal record is required")
	}
	if record.selectedFile != nil {
		encoded, err := record.selectedFile.Encode()
		if err != nil {
			return "", err
		}
		return Fingerprint(encoded), nil
	}
	if record.selected != nil {
		data, err := record.selected.Encode()
		if err != nil {
			return "", err
		}
		return Fingerprint(data), nil
	}
	if record.skill != nil {
		data, err := record.skill.Encode()
		if err != nil {
			return "", err
		}
		return Fingerprint(data), nil
	}
	if record.ordinary != nil {
		return record.ordinary.AuthorityFingerprint(ctx, codec)
	}
	if record.release != nil {
		content, err := record.release.encode(ctx, record.nativeCodec)
		if err != nil {
			return "", err
		}
		return Fingerprint(content), nil
	}
	journal := *record.native
	content, err := journal.encode(ctx, record.nativeCodec)
	if err != nil {
		return "", err
	}
	return Fingerprint(content), nil
}

func DecodeOrdinarySnapshot(ctx context.Context, snapshot mutationfs.RegularFileSnapshot, path string, codec durable.SnapshotCodec) (Loaded, error) {
	if err := ctx.Err(); err != nil {
		return Loaded{}, err
	}
	journal, err := decodeOrdinarySnapshot(snapshot, path, codec)
	if err != nil {
		return Loaded{}, err
	}
	return Loaded{ordinary: &journal}, nil
}

func DecodeNativeSnapshot(ctx context.Context, snapshot mutationfs.RegularFileSnapshot, path string, codec durable.SnapshotCodec) (Loaded, error) {
	if err := ctx.Err(); err != nil {
		return Loaded{}, err
	}
	if snapshot.Identity() == nil || snapshot.Identity().Kind() != mutationfs.EntryKindFile {
		return Loaded{}, fmt.Errorf("native inventory journal %q requires a regular-file snapshot", path)
	}
	content := snapshot.Content()
	if int64(len(content)) > MaximumBytes {
		return Loaded{}, fmt.Errorf("native inventory journal exceeds the journal byte envelope")
	}
	version, err := jsonstrict.ValidateVersionedObject(content, "recovery inventory journal", MaximumJSONDepth)
	if err != nil {
		return Loaded{}, err
	}
	if !SupportsNativeVersion(version) {
		return Loaded{}, UnsupportedVersion(version)
	}
	if version == native17Version || version == nativeInstalledVersion {
		var purpose struct {
			Purpose string `json:"purpose"`
		}
		if err := json.Unmarshal(content, &purpose); err != nil {
			return Loaded{}, err
		}
		if purpose.Purpose == "release-only" {
			release, err := decodeNativeRelease(ctx, content, codec)
			if err != nil {
				return Loaded{}, err
			}
			return Loaded{release: &release, nativeCodec: codec}, nil
		}
	}
	journal, err := decodeNativeJournalRecord(ctx, content, codec)
	if err != nil {
		return Loaded{}, err
	}
	return Loaded{native: &journal, nativeCodec: codec}, nil
}
