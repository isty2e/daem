package namespace

import (
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

// UnavailableDocument retains only the aliases proved to name an unreadable
// document. It contains no original bytes and cannot supply a writer.
type UnavailableDocument struct {
	reason      observe.DocumentReadUnavailable
	observation mutation.DirectoryEntryAuthorityObservation
	addresses   []aggregate.DocumentAddress
	paths       []string
}

func newUnavailableDocument(namespace DocumentNamespace, reason observe.DocumentReadUnavailable) *UnavailableDocument {
	document := &UnavailableDocument{reason: reason, observation: namespace.Observation(), addresses: namespace.Addresses()}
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

func (document *UnavailableDocument) Observation() mutation.DirectoryEntryAuthorityObservation {
	return document.observation
}

func (document *UnavailableDocument) Addresses() []aggregate.DocumentAddress {
	return slices.Clone(document.addresses)
}

func (document *UnavailableDocument) ReadPaths() []string { return slices.Clone(document.paths) }
