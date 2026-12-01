package reconcile

// RelationActionBasis identifies the canonical facts from which a relation action was derived.
type RelationActionBasis string

const (
	ActionBasisLockedRelation      RelationActionBasis = "locked_relation"
	ActionBasisUnlockedDeclaration RelationActionBasis = "unlocked_declaration"
)

// Basis returns the canonical fact family from which this action was derived.
func (action RelationAction) Basis() RelationActionBasis {
	return action.basis
}

// EvidenceSource returns the evidence class consumed by this action.
func (action RelationAction) EvidenceSource() string {
	if action.basis == ActionBasisUnlockedDeclaration {
		return "current_declaration_and_lock"
	}
	return "passive_relation_inventory"
}

// ReplayBoundary states the strongest replay claim carried by this action.
func (action RelationAction) ReplayBoundary() string {
	if action.basis == ActionBasisUnlockedDeclaration {
		return "no_qualified_lock"
	}
	return "locked_route_request_identity_only"
}
