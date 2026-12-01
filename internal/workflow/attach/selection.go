package attach

import (
	"fmt"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired/extension"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

type evidence struct {
	registry   durablecarrier.GlobalCarrierClaims
	home       pathauthority.Reference
	configPath string
	records    []record
}

type record struct {
	claim durablecarrier.ManagedCarrierClaim
	row   Row
}

func (record record) sameDecision(other record) bool {
	return record.claim.ExactEqual(other.claim) && record.row.Decision == other.row.Decision
}

func selectedIDs(operands []string) ([]string, error) {
	if len(operands) == 0 {
		return nil, fmt.Errorf("select at least one exact extension id")
	}
	ids := make([]string, 0, len(operands))
	for _, operand := range operands {
		id, err := extension.NewID(strings.TrimSpace(operand))
		if err != nil {
			return nil, err
		}
		ids = append(ids, id.Name())
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func selectClaims(
	registry durablecarrier.GlobalCarrierClaims,
	owner stateauthority.Authority,
	ids []string,
) ([]durablecarrier.ManagedCarrierClaim, error) {
	byID := make(map[string]durablecarrier.ManagedCarrierClaim, len(ids))
	for _, claim := range registry.ClaimsForOwner(owner) {
		identity := claim.Identity()
		id := identity.RelationSubject().Key()
		if identity.Target() != target.TargetCodex {
			continue
		}
		if _, selected := slices.BinarySearch(ids, id); !selected {
			continue
		}
		if !claim.Owner().ExactEqual(owner) {
			return nil, fmt.Errorf("extension %q belongs to the same statefile via a different manifest; select the recorded manifest %q", id, claim.Owner().ManifestPath())
		}
		if _, duplicate := byID[id]; duplicate {
			return nil, fmt.Errorf("extension %q has more than one Codex claim; no exact record was selected", id)
		}
		byID[id] = claim
	}

	claims := make([]durablecarrier.ManagedCarrierClaim, 0, len(ids))
	for _, id := range ids {
		claim, found := byID[id]
		if !found {
			return nil, fmt.Errorf("extension %q has no settled Codex claim for the selected workspace", id)
		}
		claims = append(claims, claim)
	}
	return claims, nil
}

type unfinishedWork struct {
	relations map[topology.SubjectID]struct{}
	plugins   map[topology.SubjectID]struct{}
}

func collectUnfinished(owner stateauthority.Authority, state durable.Snapshot) unfinishedWork {
	work := unfinishedWork{
		relations: make(map[topology.SubjectID]struct{}),
		plugins:   make(map[topology.SubjectID]struct{}),
	}
	record := func(candidate stateauthority.Authority, identity durablecarrier.ManagedCarrierIdentity) {
		if candidate.Equal(owner) && identity.Target() == target.TargetCodex {
			work.relations[identity.RelationSubject()] = struct{}{}
			work.plugins[identity.CarrierSubject()] = struct{}{}
		}
	}
	for _, pending := range state.PendingCarrierInstalls() {
		record(pending.Owner(), pending.Identity())
	}
	for _, pending := range state.PendingCarrierRemovals() {
		record(pending.Owner(), pending.Identity())
	}
	return work
}

func (work unfinishedWork) overlaps(identity durablecarrier.ManagedCarrierIdentity) bool {
	_, relation := work.relations[identity.RelationSubject()]
	_, plugin := work.plugins[identity.CarrierSubject()]
	return relation || plugin
}
