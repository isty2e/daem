package record

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/effect/journal/recovery"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
)

// Loaded records retain decoded family facts and native codec custody. Neither
// this value nor its projections prove publication or grant execution rights.
type Loaded struct {
	ordinary          *Ordinary
	native            *Native
	managementRelease *ManagementRelease
	nativeCodec       durable.SnapshotCodec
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
	if record.managementRelease != nil {
		return record.ordinary == nil && record.native == nil && record.nativeCodec == nil && record.managementRelease.Validate() == nil
	}
	if record.ordinary != nil {
		return record.native == nil && record.nativeCodec == nil && record.ordinary.Validate() == nil
	}
	return record.native != nil && record.nativeCodec != nil && record.native.requireNativeValue() == nil
}

// ClaudeHookPlacement reports the recorded lookup for a managed hook, never
// permission to use a path supplied by the journal.
func (record Loaded) ClaudeHookPlacement() (durable.ClaudeHookSettings, error) {
	if ordinary, ok := record.Ordinary(); ok {
		return ordinary.record.StatefileBefore.ClaudeHookPlacementForTransition(ordinary.record.StatefileAfter)
	}
	if native, ok := record.Native(); ok {
		return native.Before().ClaudeHookPlacementForTransition(native.After())
	}
	return durable.ClaudeHookSettings{}, nil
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

func (record Loaded) ManagementRelease() (ManagementRelease, bool) {
	if !record.Initialized() || record.managementRelease == nil {
		return ManagementRelease{}, false
	}
	return *record.managementRelease, true
}

// OperationID returns the decoded operation identity, or an empty string for zero.
func (record Loaded) OperationID() string {
	if !record.Initialized() {
		return ""
	}
	if record.ordinary != nil {
		return record.ordinary.OperationID()
	}
	if record.managementRelease != nil {
		return record.managementRelease.OperationID()
	}
	return record.native.OperationID()
}

func (record Loaded) AuthorityFingerprint(ctx context.Context, codec durable.SnapshotCodec) (string, error) {
	if !record.Initialized() {
		return "", fmt.Errorf("loaded recovery journal record is required")
	}
	if record.managementRelease != nil {
		return Fingerprint(record.managementRelease.content), nil
	}
	if record.ordinary != nil {
		return record.ordinary.AuthorityFingerprint(ctx, codec)
	}
	journal := *record.native
	content, err := journal.Encode(ctx, record.nativeCodec)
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
	journal, err := decodeNativeJournalRecord(ctx, snapshot.Content(), codec)
	if err != nil {
		return Loaded{}, err
	}
	return Loaded{native: &journal, nativeCodec: codec}, nil
}
