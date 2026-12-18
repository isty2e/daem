package namespace

import (
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

// UnavailableDocument retains the identity, physical rules, and aliases of
// an unreadable document. It contains no original bytes or writer.
type UnavailableDocument struct {
	physicalDocumentRules
	reason    observe.DocumentReadUnavailable
	addresses []aggregate.DocumentAddress
	paths     []string
	requests  map[aggregate.DocumentAddress]mutation.PhysicalAuthorityRequest
}

func newUnavailableDocument(namespace DocumentNamespace, reason observe.DocumentReadUnavailable) error {
	document := &UnavailableDocument{reason: reason, physicalDocumentRules: namespace.physicalDocumentRules, addresses: namespace.Addresses()}
	document.requests = make(map[aggregate.DocumentAddress]mutation.PhysicalAuthorityRequest)
	for _, alias := range namespace.Aliases() {
		request, err := alias.PhysicalAuthorityRequest()
		if err != nil {
			return err
		}
		document.requests[alias.Address()] = request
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

func (document *UnavailableDocument) AuthorityRequest(address aggregate.DocumentAddress) (mutation.PhysicalAuthorityRequest, bool) {
	request, ok := document.requests[address]
	return request, ok
}
