package statefile

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/encoding/jsonstrict"
)

const (
	maximumStatefileBytes     int64 = 16 << 20
	maximumStatefileJSONDepth       = 64
)

// Load reads current state or one exact empty retired statefile into canonical durable state.
func Load(ctx context.Context, path string) (durable.Snapshot, error) {
	state, err := LoadPhysical(ctx, path)
	if err != nil {
		return durable.Snapshot{}, err
	}
	return state.Snapshot(), nil
}

// LoadOptional reads admissible persisted state or returns the canonical empty snapshot.
func LoadOptional(ctx context.Context, path string) (durable.Snapshot, error) {
	state, err := LoadOptionalPhysical(ctx, path)
	if err != nil {
		return durable.Snapshot{}, fmt.Errorf("read statefile: %w", err)
	}
	return state.Snapshot(), nil
}

// Decode reads a journal snapshot, not a physical State image.
func Decode(content []byte) (durable.Snapshot, error) {
	codec, err := currentSnapshotCodec(context.Background())
	if err != nil {
		return durable.Snapshot{}, err
	}
	return decodeSnapshot(content, codec)
}

func decodeSnapshot(content []byte, codec snapshotCodec) (durable.Snapshot, error) {
	if err := codec.contributions.Validate(); err != nil {
		return durable.Snapshot{}, err
	}
	version, err := statefileDocumentVersion(content)
	if err != nil {
		return durable.Snapshot{}, err
	}
	return decodeSupported(content, version, codec)
}

func (codec PhysicalCodec) decodePersisted(ctx context.Context, content []byte) (durable.Snapshot, pathauthority.Reference, error) {
	version, err := statefileDocumentVersion(content)
	if err != nil {
		return durable.Snapshot{}, pathauthority.Reference{}, err
	}
	if version == retiredStatefileVersion {
		snapshot, err := decodeRetiredStatefile(content)
		return snapshot, pathauthority.Reference{}, err
	}
	return codec.decode(ctx, content, version)
}

func statefileDocumentVersion(content []byte) (int, error) {
	if int64(len(content)) > maximumStatefileBytes {
		return 0, fmt.Errorf("statefile exceeds %d bytes", maximumStatefileBytes)
	}
	return jsonstrict.ValidateVersionedObject(content, "statefile", maximumStatefileJSONDepth)
}

func decodeSupported(content []byte, version int, codec snapshotCodec) (durable.Snapshot, error) {
	switch version {
	case snapshotV10, hookPlacementSnapshotVersion, installedSnapshotVersion, treeMembersSnapshotVersion, codexHomeSnapshotVersion, retainedAssetSnapshotVersion, hookEvidenceVersion:
		return decodeSnapshotDocument[managedAggregateV10DTO](content, version, codec)
	case previousSnapshotVersion, legacySnapshotVersion:
		codec.nativeDocuments = false
		return decodeSnapshotDocument[legacyManagedAggregateDTO](content, version, codec)
	default:
		return durable.Snapshot{}, unsupportedStatefileVersion(version)
	}
}

func decodeSnapshotDocument[Aggregate aggregateStateRecord](content []byte, version int, codec snapshotCodec) (durable.Snapshot, error) {
	var persisted snapshotDocumentDTO[Aggregate]
	if err := decodeRecord(content, &persisted); err != nil {
		return durable.Snapshot{}, err
	}
	if persisted.Version != version {
		return durable.Snapshot{}, unsupportedStatefileVersion(persisted.Version)
	}
	return persisted.canonical(version, codec)
}

// statefileDocumentVersion already checked for duplicate keys and trailing input.
func decodeRecord[T any](content []byte, record *T) error {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	return decoder.Decode(record)
}

func unsupportedStatefileVersion(version int) error {
	if version > snapshotV10 {
		return fmt.Errorf(
			"unsupported statefile version %d; it was written by a newer daem, so upgrade daem before reading it",
			version,
		)
	}
	return fmt.Errorf(
		"unsupported statefile version %d; use the daem version that wrote it to recover or retire managed state before upgrading",
		version,
	)
}

// Marshal preserves the canonical snapshot bytes used by recovery journals.
func Marshal(snapshot durable.Snapshot) ([]byte, error) {
	codec, err := currentSnapshotCodec(context.Background())
	if err != nil {
		return nil, err
	}
	return marshalSnapshot(snapshot, codec)
}

func marshalSnapshot(snapshot durable.Snapshot, codec snapshotCodec) ([]byte, error) {
	if err := codec.validateSnapshotForPersistence(snapshot); err != nil {
		return nil, err
	}
	return marshalState(stateImageRecord{snapshotDTO: persistedSnapshot(snapshot)})
}

func marshalState(record stateImageRecord) ([]byte, error) {
	content, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > maximumStatefileBytes {
		return nil, fmt.Errorf("statefile exceeds %d bytes", maximumStatefileBytes)
	}
	return content, nil
}

func readStatefile(ctx context.Context, path string) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("statefile context is required")
	}
	canonicalPath, err := mutation.CanonicalDirectoryEntryPath(path)
	if err != nil {
		return nil, fmt.Errorf("canonicalize statefile path: %w", err)
	}
	snapshot, err := storagecommit.ReadRegularFileSnapshotUpTo(ctx, canonicalPath, maximumStatefileBytes)
	if err != nil {
		return nil, err
	}
	return snapshot.Content(), nil
}

func validateLoadedStateAuthority(
	snapshot durable.Snapshot,
	authority mutation.PersistedDirectoryEntryAuthority,
) error {
	return validateSnapshotStatefileIdentity(snapshot, authority.Exact())
}

func validateSnapshotStatefileIdentity(snapshot durable.Snapshot, authority pathauthority.Exact) error {
	for index, pending := range snapshot.PendingCarrierInstalls() {
		if !authority.Equal(pending.Owner().StatefileAuthority()) {
			return fmt.Errorf(
				"pending_carrier_installs[%d] belongs to foreign statefile authority %q with semantics %q",
				index,
				pending.Owner().StatefileKey(),
				pending.Owner().StatefileAuthority().Witness(),
			)
		}
	}
	for index, pending := range snapshot.PendingCarrierRemovals() {
		if !authority.Equal(pending.Owner().StatefileAuthority()) {
			return fmt.Errorf(
				"pending_carrier_removals[%d] belongs to foreign statefile authority %q with semantics %q",
				index,
				pending.Owner().StatefileKey(),
				pending.Owner().StatefileAuthority().Witness(),
			)
		}
	}
	for index, claim := range snapshot.ManagedCarrierClaims() {
		if !authority.Equal(claim.Owner().StatefileAuthority()) {
			return fmt.Errorf(
				"managed_carrier_claims[%d] belongs to foreign statefile authority %q with semantics %q",
				index,
				claim.Owner().StatefileKey(),
				claim.Owner().StatefileAuthority().Witness(),
			)
		}
	}
	return nil
}
