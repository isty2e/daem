package store

import (
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/output/ownership"
)

// DecodeRegistryFacts reads strict default or supported legacy registry bytes
// without observing recorded path keys. Conversion must qualify independent
// access evidence; these facts do not replace a normal Store's live guards.
func DecodeRegistryFacts(content []byte) (ownership.Registry, error) {
	return decode(content)
}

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
