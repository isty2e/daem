package carrierclaim

import (
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
)

// DecodePersisted reads carrier facts and any recorded owner references without
// looking up any location in the filesystem. A nil reference slice denotes
// the format without an owner table, distinct from a recorded empty table.
func DecodePersisted(content []byte) (durablecarrier.GlobalCarrierClaims, []pathauthority.Reference, error) {
	document, err := decodeRegistryDocument(content)
	if err != nil {
		return durablecarrier.GlobalCarrierClaims{}, nil, err
	}
	if document.references.Validate() != nil {
		return document.registry, nil, nil
	}
	return document.registry, document.references.References(), nil
}
