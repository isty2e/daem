package attach

import (
	"fmt"
	"slices"
	"strings"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired/extension"
	"github.com/isty2e/daem/internal/target"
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
