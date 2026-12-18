// Package setting assesses direct settings before projecting document decisions.
package setting

import (
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type keyLocation struct {
	document    aggregate.DocumentAddress
	declaration topology.SubjectID
	path        output.KeyPath
}

// Keys keeps the two memberships separate even when only the requested
// key is selected. A recorded ancestor still protects its whole value.
type Keys struct {
	recorded, requested map[keyLocation]topology.SubjectID
	placements          map[topology.SubjectID]aggregate.DocumentAddress
}

func NewKeys() *Keys {
	return &Keys{
		recorded:   make(map[keyLocation]topology.SubjectID),
		requested:  make(map[keyLocation]topology.SubjectID),
		placements: make(map[topology.SubjectID]aggregate.DocumentAddress),
	}
}

func (keys *Keys) Record(subject topology.SubjectID, document aggregate.DocumentAddress) {
	if _, path, ok := topologyprojection.AgentConfigKeyIdentity(subject); ok {
		keys.recorded[keyLocation{document, declarationFor(subject, document), path}] = subject
		keys.placements[subject] = document
	}
}

func (keys *Keys) Request(subject topology.SubjectID, document aggregate.DocumentAddress) {
	if _, path, ok := topologyprojection.AgentConfigKeyIdentity(subject); ok {
		keys.requested[keyLocation{document, declarationFor(subject, document), path}] = subject
	}
}

type KeyConflict uint8

const (
	Exchange KeyConflict = iota + 1
	Move
)

// Conflicts checks strict ancestry in both directions. A sibling, including
// one with a literal dot in its name, does not consume the recorded key.
func (keys *Keys) Conflicts() map[topology.SubjectID]KeyConflict {
	blocked := make(map[topology.SubjectID]KeyConflict)
	overlap := func(from, to map[keyLocation]topology.SubjectID) {
		for location, subject := range from {
			for parent, ok := location.path.Parent(); ok; parent, ok = parent.Parent() {
				location.path = parent
				if other, found := to[location]; found {
					blocked[subject], blocked[other] = Exchange, Exchange
				}
			}
		}
	}
	overlap(keys.recorded, keys.requested)
	overlap(keys.requested, keys.recorded)
	for location, subject := range keys.requested {
		if prior, ok := keys.placements[subject]; ok && prior != location.document {
			blocked[subject] = Move
		}
	}
	return blocked
}
