package carrierclaim

import (
	"encoding/json"
	"fmt"

	"github.com/isty2e/daem/internal/encoding/jsonstrict"
	pathreferencecodec "github.com/isty2e/daem/internal/encoding/pathreference"
)

const (
	locatedRegistryVersion          = 3
	locatedCodexHomeRegistryVersion = 5
)

func isLocatedRegistry(version int) bool {
	return version == locatedRegistryVersion || version == locatedCodexHomeRegistryVersion
}

type registryImageRecord struct {
	Version        int                         `json:"version"`
	Claims         []recordedClaimV5           `json:"claims"`
	PathReferences []pathreferencecodec.Record `json:"path_references"`
}

// MarshalImage encodes a complete owner-located registry without publishing it.
func MarshalImage(image RegistryImage) ([]byte, error) {
	if err := image.Validate(); err != nil {
		return nil, err
	}
	version := locatedRegistryVersion
	if image.Registry().HasRecordedCodexHome() {
		version = locatedCodexHomeRegistryVersion
	}
	claims := image.Registry().Claims()
	record := registryImageRecord{Version: version, Claims: make([]recordedClaimV5, 0, len(claims))}
	for _, claim := range claims {
		record.Claims = append(record.Claims, recordedClaimV5From(claim))
	}
	references, err := pathreferencecodec.EncodeTable(image.references)
	if err != nil {
		return nil, err
	}
	record.PathReferences = references
	content, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return nil, err
	}
	content = append(content, '\n')
	if len(content) > maximumRegistryBytes {
		return nil, fmt.Errorf("carrier claim registry exceeds %d bytes", maximumRegistryBytes)
	}
	return content, nil
}

// UnmarshalImage admits owner-located registries; keys never supply locators.
func UnmarshalImage(content []byte) (RegistryImage, error) {
	if len(content) > maximumRegistryBytes {
		return RegistryImage{}, fmt.Errorf("carrier claim registry exceeds %d bytes", maximumRegistryBytes)
	}
	version, err := jsonstrict.ValidateVersionedObject(content, "carrier claim registry image", maximumRegistryJSONDepth)
	if err != nil {
		return RegistryImage{}, err
	}
	if !isLocatedRegistry(version) {
		return RegistryImage{}, fmt.Errorf("carrier claim registry image requires an owner-located version, got %d", version)
	}
	var record registryImageRecord
	if err := decodeRegistryJSON(content, &record); err != nil {
		return RegistryImage{}, err
	}
	registry, err := canonicalClaimsV5(record.Claims, version == locatedCodexHomeRegistryVersion)
	if err != nil {
		return RegistryImage{}, err
	}
	references, err := pathreferencecodec.DecodeTable(record.PathReferences)
	if err != nil {
		return RegistryImage{}, fmt.Errorf("carrier claim registry path_references: %w", err)
	}
	return NewRegistryImage(registry, references)
}
