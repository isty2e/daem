package store

import (
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/output/ownership"
)

// DecodePersisted reads registry facts and recorded path references without
// filesystem observations. Legacy registries have no reference table (nil).
func DecodePersisted(content []byte) (ownership.Registry, []pathauthority.Reference, error) {
	document, err := decodeRegistryDocument(content)
	if err != nil {
		return ownership.Registry{}, nil, err
	}
	if document.references.Validate() != nil {
		return document.registry, nil, nil
	}
	return document.registry, document.references.References(), nil
}
