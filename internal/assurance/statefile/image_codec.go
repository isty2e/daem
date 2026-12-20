package statefile

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	pathreferencecodec "github.com/isty2e/daem/internal/encoding/pathreference"
)

const (
	hookPlacementSnapshotVersion = 12
	installedSnapshotVersion     = 14
	treeMembersSnapshotVersion   = 16
	codexHomeSnapshotVersion     = 18
	retainedAssetSnapshotVersion = 20
	hookEvidenceVersion          = 22
	physicalStateVersion         = 24
)

type stateImageRecord struct {
	snapshotDTO
	StatefileReference json.RawMessage `json:"statefile_reference,omitempty"`
}

// MarshalImage encodes a complete located statefile without publishing it.
func MarshalImage(snapshot durable.Snapshot, ref pathauthority.Reference) ([]byte, error) {
	if ref.IsZero() {
		return nil, fmt.Errorf("statefile reference is required")
	}
	return DefaultPhysicalCodec().encode(snapshot, ref)
}

func (codec PhysicalCodec) encode(snapshot durable.Snapshot, ref pathauthority.Reference) ([]byte, error) {
	if codec.IsZero() {
		return nil, fmt.Errorf("physical state codec is required")
	}
	facts, err := codec.codec.physicalImageFacts(context.Background())
	if err != nil {
		return nil, err
	}
	if err := facts.validateSnapshotForPersistence(snapshot); err != nil {
		return nil, err
	}
	record := stateImageRecord{snapshotDTO: persistedSnapshotAtVersion(snapshot, physicalStateVersion)}
	if !ref.IsZero() {
		if err := ref.Validate(); err != nil {
			return nil, err
		}
		if err := validateSnapshotStatefileIdentity(snapshot, ref.Identity()); err != nil {
			return nil, err
		}
		record.StatefileReference, err = json.Marshal(pathreferencecodec.EncodeOptional(ref))
		if err != nil {
			return nil, err
		}
	}
	return marshalState(record)
}

func (codec PhysicalCodec) decode(ctx context.Context, content []byte, version int) (durable.Snapshot, pathauthority.Reference, error) {
	var ref pathauthority.Reference
	facts, err := codec.codec.physicalImageFacts(ctx)
	if err != nil {
		return durable.Snapshot{}, ref, err
	}
	// From v10 through v23, each odd version added a mandatory location
	// to the preceding even version's facts.
	located := version > snapshotV10 && version < physicalStateVersion && version%2 == 1
	if version != physicalStateVersion && !located {
		snapshot, err := decodeSupported(content, version, facts)
		return snapshot, ref, err
	}
	var record stateImageRecord
	if err := decodeRecord(content, &record); err != nil {
		return durable.Snapshot{}, ref, err
	}
	if located {
		version--
	}
	if located || len(record.StatefileReference) != 0 {
		var reference pathreferencecodec.Record
		if err := decodeRecord(record.StatefileReference, &reference); err != nil {
			return durable.Snapshot{}, ref, fmt.Errorf("statefile reference: %w", err)
		}
		ref, err = pathreferencecodec.Decode(reference)
		if err != nil {
			return durable.Snapshot{}, pathauthority.Reference{}, fmt.Errorf("statefile reference: %w", err)
		}
	}
	snapshot, err := record.canonical(version, facts)
	if err != nil {
		return durable.Snapshot{}, pathauthority.Reference{}, err
	}
	if !ref.IsZero() {
		if err := validateSnapshotStatefileIdentity(snapshot, ref.Identity()); err != nil {
			return durable.Snapshot{}, pathauthority.Reference{}, err
		}
	}
	return snapshot, ref, nil
}
