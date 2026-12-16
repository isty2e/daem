package statefile

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	pathreferencecodec "github.com/isty2e/daem/internal/encoding/pathreference"
)

const (
	locatedSnapshotVersion       = 11
	hookPlacementSnapshotVersion = 12
	locatedHookPlacementVersion  = 13
	installedSnapshotVersion     = 14
	locatedInstalledVersion      = 15
	treeMembersSnapshotVersion   = 16
	locatedTreeMembersVersion    = 17
	codexHomeSnapshotVersion     = 18
	locatedCodexHomeVersion      = 19
	retainedAssetSnapshotVersion = 20
	locatedRetainedAssetVersion  = 21
	hookEvidenceVersion          = 22
	locatedHookEvidenceVersion   = 23
)

func snapshotFactVersion(version int) (factsVersion int, located bool) {
	switch version {
	case locatedSnapshotVersion:
		return snapshotV10, true
	case locatedHookPlacementVersion:
		return hookPlacementSnapshotVersion, true
	case locatedInstalledVersion:
		return installedSnapshotVersion, true
	case locatedTreeMembersVersion:
		return treeMembersSnapshotVersion, true
	case locatedCodexHomeVersion:
		return codexHomeSnapshotVersion, true
	case locatedHookEvidenceVersion:
		return hookEvidenceVersion, true
	case locatedRetainedAssetVersion:
		return retainedAssetSnapshotVersion, true
	default:
		return version, false
	}
}

func isLocatedSnapshot(version int) bool {
	_, located := snapshotFactVersion(version)
	return located
}

type stateImageRecord struct {
	snapshotDTO
	StatefileReference pathreferencecodec.Record `json:"statefile_reference"`
}

// MarshalImage encodes a complete located statefile without publishing it.
func MarshalImage(image StateImage) ([]byte, error) {
	codec, err := currentSnapshotCodec(context.Background())
	if err != nil {
		return nil, err
	}
	return marshalImage(image, codec)
}

func marshalImage(image StateImage, codec snapshotCodec) ([]byte, error) {
	if err := image.Validate(); err != nil {
		return nil, err
	}
	if err := codec.validateSnapshotForPersistence(image.Snapshot()); err != nil {
		return nil, err
	}
	reference, err := pathreferencecodec.Encode(image.Reference())
	if err != nil {
		return nil, err
	}
	version := locatedSnapshotVersion
	if image.Snapshot().HasHookAssetEvidence() {
		version = locatedHookEvidenceVersion
	} else if image.Snapshot().HasRetainedInstallations() {
		version = locatedRetainedAssetVersion
	} else if image.Snapshot().HasRecordedCodexHome() {
		version = locatedCodexHomeVersion
	} else if image.Snapshot().HasTreeMembers() {
		version = locatedTreeMembersVersion
	} else if image.Snapshot().HasInstalledHashes() {
		version = locatedInstalledVersion
	} else if image.Snapshot().ClaudeHookSettings().Path() != "" {
		version = locatedHookPlacementVersion
	}
	record := stateImageRecord{snapshotDTO: persistedSnapshotAtVersion(image.Snapshot(), version), StatefileReference: reference}
	content, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > maximumStatefileBytes {
		return nil, fmt.Errorf("statefile exceeds %d bytes", maximumStatefileBytes)
	}
	return content, nil
}

// UnmarshalImage requires a located image; comparison keys are never locators.
func UnmarshalImage(content []byte) (StateImage, error) {
	codec, err := currentSnapshotCodec(context.Background())
	if err != nil {
		return StateImage{}, err
	}
	return unmarshalImage(content, codec)
}

func unmarshalImage(content []byte, codec snapshotCodec) (StateImage, error) {
	record, err := decodeStateImageRecord(content)
	if err != nil {
		return StateImage{}, err
	}
	reference, err := pathreferencecodec.Decode(record.StatefileReference)
	if err != nil {
		return StateImage{}, fmt.Errorf("statefile reference: %w", err)
	}
	factsVersion, _ := snapshotFactVersion(record.Version)
	snapshot, err := record.snapshotDTO.canonical(factsVersion, codec)
	if err != nil {
		return StateImage{}, err
	}
	return NewStateImage(snapshot, reference)
}

func decodeStateImageRecord(content []byte) (stateImageRecord, error) {
	version, err := statefileDocumentVersion(content)
	if err != nil {
		return stateImageRecord{}, err
	}
	if !isLocatedSnapshot(version) {
		return stateImageRecord{}, fmt.Errorf("statefile v%d is not a located image", version)
	}
	var record stateImageRecord
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil {
		return stateImageRecord{}, err
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err == nil {
		return stateImageRecord{}, fmt.Errorf("statefile contains multiple JSON values")
	} else if err != io.EOF {
		return stateImageRecord{}, err
	}
	return record, nil
}

func stateImageReference(content []byte) (pathauthority.Reference, error) {
	version, err := statefileDocumentVersion(content)
	if err != nil {
		return pathauthority.Reference{}, err
	}
	if !isLocatedSnapshot(version) {
		return pathauthority.Reference{}, nil
	}
	record, err := decodeStateImageRecord(content)
	if err != nil {
		return pathauthority.Reference{}, err
	}
	return pathreferencecodec.Decode(record.StatefileReference)
}
