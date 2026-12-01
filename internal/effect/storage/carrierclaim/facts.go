package carrierclaim

import (
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
)

// DecodeRegistryFacts reads strict default or supported retired registry bytes
// without observing owner keys. Conversion must qualify independent access
// evidence; these facts do not replace a normal Store's live guards.
func DecodeRegistryFacts(content []byte) (durablecarrier.GlobalCarrierClaims, error) {
	return decode(content)
}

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
