package durable

import (
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// HasRecordedCodexHome reports whether this snapshot needs an encoding that
// preserves the home of ordinary Codex outputs or plugin management records.
func (snapshot Snapshot) HasRecordedCodexHome() bool {
	if !snapshot.OrdinaryCodexHome().IsZero() {
		return true
	}
	for _, item := range snapshot.pendingCarrierInstalls {
		if !item.CodexHome().IsZero() {
			return true
		}
	}
	for _, item := range snapshot.pendingCarrierRemovals {
		if !item.Claim().CodexHome().IsZero() {
			return true
		}
	}
	for _, item := range snapshot.managedCarrierClaims {
		if !item.CodexHome().IsZero() {
			return true
		}
	}
	return false
}

// UnfinishedCodexPlugins identifies the owner's pending work by declaration or host plugin.
type UnfinishedCodexPlugins struct {
	relations map[topology.SubjectID]struct{}
	plugins   map[topology.SubjectID]struct{}
}

func (state Snapshot) UnfinishedCodexPlugins(owner stateauthority.Authority) UnfinishedCodexPlugins {
	work := UnfinishedCodexPlugins{
		relations: make(map[topology.SubjectID]struct{}),
		plugins:   make(map[topology.SubjectID]struct{}),
	}
	record := func(candidate stateauthority.Authority, identity durablecarrier.ManagedCarrierIdentity) {
		if candidate.Equal(owner) && identity.Target() == target.TargetCodex {
			work.relations[identity.RelationSubject()] = struct{}{}
			work.plugins[identity.CarrierSubject()] = struct{}{}
		}
	}
	for _, pending := range state.pendingCarrierInstalls {
		record(pending.Owner(), pending.Identity())
	}
	for _, pending := range state.pendingCarrierRemovals {
		record(pending.Owner(), pending.Identity())
	}
	return work
}

func (work UnfinishedCodexPlugins) Overlaps(identity durablecarrier.ManagedCarrierIdentity) bool {
	_, relation := work.relations[identity.RelationSubject()]
	_, plugin := work.plugins[identity.CarrierSubject()]
	return relation || plugin
}
