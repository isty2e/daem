package piorder

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/isty2e/daem/internal/realization/aggregate"
	piconfig "github.com/isty2e/daem/internal/realization/configrelation/pi"
)

const (
	// MaximumSettingsBytes is the observation and mutation limit for Pi settings.
	MaximumSettingsBytes = 4 << 20
)

// settingsImage retains the original bytes for publication, independent of the
// package sources used to identify the selected rows.
type settingsImage struct {
	original aggregate.Document
	sources  []string
	revision string
}

func readSettingsImage(document aggregate.Document) (settingsImage, error) {
	if err := document.Validate(); err != nil {
		return settingsImage{}, err
	}
	if document.ContentSize() > MaximumSettingsBytes {
		return settingsImage{}, fmt.Errorf("Pi settings exceeds %d bytes", MaximumSettingsBytes)
	}
	content := document.Content()
	var sources []string
	if document.Exists() {
		var err error
		sources, err = piconfig.PackageSources(content)
		if err != nil {
			return settingsImage{}, err
		}
	}
	return settingsImage{original: document, sources: sources, revision: SettingsRevision(content)}, nil
}

func SettingsRevision(content []byte) string {
	digest := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(digest[:])
}
