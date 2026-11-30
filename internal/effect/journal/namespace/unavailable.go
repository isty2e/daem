package namespace

import (
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

// UnavailableDocument retains the identity, physical rules, and aliases of
// an unreadable document. It contains no original bytes or writer.
type UnavailableDocument struct {
	physicalDocumentRules
	reason    observe.DocumentReadUnavailable
	addresses []aggregate.DocumentAddress
	paths     []string
}

func newUnavailableDocument(namespace DocumentNamespace, reason observe.DocumentReadUnavailable) *UnavailableDocument {
	document := &UnavailableDocument{reason: reason, physicalDocumentRules: namespace.physicalDocumentRules, addresses: namespace.Addresses()}
	for _, alias := range namespace.Aliases() {
		document.paths = append(document.paths, alias.ReadPaths()...)
	}
	if exact, present := namespace.Observation().Exact(); present {
		document.paths = append(document.paths, exact.Key())
	}
	slices.Sort(document.paths)
	document.paths = slices.Compact(document.paths)
	return document
}

func (document *UnavailableDocument) Error() string { return document.reason.Error() }

func (document *UnavailableDocument) Reason() observe.DocumentReadUnavailable { return document.reason }

func (document *UnavailableDocument) Addresses() []aggregate.DocumentAddress {
	return slices.Clone(document.addresses)
}

func (document *UnavailableDocument) ReadPaths() []string { return slices.Clone(document.paths) }
