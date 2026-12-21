package inventory

import (
	"context"

	"github.com/isty2e/daem/internal/encoding/jsonstrict"

	"github.com/isty2e/daem/internal/assurance/durable"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
)

type JournalDecoder func(context.Context, mutationfs.RegularFileSnapshot, string, durable.SnapshotCodec) (journalrecord.Loaded, error)

// FamilyDecoder admits ordinary and native journals, plus management release
// when the caller handles it. The ordinary codec comes from Options.StateCodec.
func FamilyDecoder(native durable.SnapshotCodec, managementRelease bool) JournalDecoder {
	return func(ctx context.Context, snapshot mutationfs.RegularFileSnapshot, path string, ordinary durable.SnapshotCodec) (journalrecord.Loaded, error) {
		if err := ctx.Err(); err != nil {
			return journalrecord.Loaded{}, err
		}
		version, err := jsonstrict.ValidateVersionedObject(snapshot.Content(), "recovery inventory journal", journalrecord.MaximumJSONDepth)
		if err != nil {
			return journalrecord.Loaded{}, err
		}
		switch {
		case version == journalrecord.OrdinaryVersion:
			return journalrecord.DecodeOrdinarySnapshot(ctx, snapshot, path, ordinary)
		case version == journalrecord.NativeVersion:
			return journalrecord.DecodeNativeSnapshot(ctx, snapshot, path, native)
		case managementRelease && version == journalrecord.ManagementReleaseVersion:
			return journalrecord.DecodeManagementReleaseSnapshot(ctx, snapshot, path, nil)
		default:
			return journalrecord.Loaded{}, journalrecord.UnsupportedVersion(version)
		}
	}
}

// LoadNativeRoot requires the selected journal to be a native operation.
func LoadNativeRoot(ctx context.Context, root string, options Options) (RootInventory, error) {
	options.Decoder = journalrecord.DecodeNativeSnapshot
	return LoadRoot(ctx, root, options)
}
