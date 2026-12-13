package operationplan

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/topology"
)

// ApplyIdentityInput is the exact apply operation projection. Opaque JSON
// members are canonical owner projections assembled without I/O.
type ApplyIdentityInput struct {
	ManifestPath        string
	LockfilePath        string
	LockfileExplicit    bool
	Targets             []string
	ManageUnmanaged     bool
	DelegateMode        string
	ManagedPaths        json.RawMessage
	Aggregates          json.RawMessage
	MCPProviders        json.RawMessage
	RelationActions     json.RawMessage
	RelationOrders      json.RawMessage
	CarrierAdoptions    json.RawMessage
	CarrierAbsences     json.RawMessage
	CarrierHandoffs     json.RawMessage `json:",omitempty"`
	PathRelease         string          `json:",omitempty"`
	DelegateActions     json.RawMessage
	Owner               json.RawMessage
	Ownership           json.RawMessage
	GlobalCarrierClaims json.RawMessage
	Diagnostics         json.RawMessage
	ProjectRoot         json.RawMessage
}

// ProviderStableIdentityInput is the exact post-provider stable projection.
type ProviderStableIdentityInput struct {
	ManifestPath     string
	LockfilePath     string
	LockfileExplicit bool
	StatePath        string
	Targets          []string
	ManageUnmanaged  bool
	DelegateMode     string
	ManagedPaths     json.RawMessage
	Aggregates       json.RawMessage
	RelationActions  json.RawMessage
	CarrierAbsences  json.RawMessage
	DelegateActions  json.RawMessage
	Owner            json.RawMessage
	Ownership        json.RawMessage
	Diagnostics      json.RawMessage
	ProjectRoot      json.RawMessage
}

// RemainingApplyIdentityInput is the exact post-order/delegate projection.
type RemainingApplyIdentityInput struct {
	RelationOrders  json.RawMessage
	DelegateActions json.RawMessage
}

// ApplyOperationFingerprint hashes the historical apply operation projection
// without interpreting reconciliation, ownership, or diagnostic semantics.
func ApplyOperationFingerprint(input ApplyIdentityInput) (mutation.OperationFingerprint, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return mutation.OperationFingerprint{}, fmt.Errorf("fingerprint apply plan: %w", err)
	}
	return mutation.NewOperationFingerprint(payload), nil
}

type NamedApplyFileMode struct {
	Subject  topology.SubjectID
	Policy   string
	Desired  os.FileMode
	Live     os.FileMode
	Previous os.FileMode
}

type NamedApplyApprovalInput struct {
	Resources []string
	Keys      []string
	Subjects  []topology.SubjectID
	FileModes []NamedApplyFileMode
	Documents []DocumentApprovalProtection
}

// NamedApplyApprovalFingerprint binds the effect and authority projections to the named request.
func NamedApplyApprovalFingerprint(operation, authority mutation.OperationFingerprint, selected NamedApplyApprovalInput) (mutation.OperationFingerprint, error) {
	payload, err := json.Marshal(struct {
		Operation string
		Effects   string
		Authority string
		Selected  NamedApplyApprovalInput
	}{"named-apply/v1", operation.Hex(), authority.Hex(), selected})
	if err != nil {
		return mutation.OperationFingerprint{}, fmt.Errorf("fingerprint named apply approval: %w", err)
	}
	return mutation.NewOperationFingerprint(payload), nil
}

// ProviderStableOperationFingerprint hashes the historical provider-stable
// projection without interpreting provider or reconciliation semantics.
func ProviderStableOperationFingerprint(
	input ProviderStableIdentityInput,
) (mutation.OperationFingerprint, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return mutation.OperationFingerprint{}, fmt.Errorf(
			"fingerprint post-provider apply plan: %w",
			err,
		)
	}
	return mutation.NewOperationFingerprint(payload), nil
}

// RemainingApplyOperationFingerprint hashes the historical remaining-execution
// projection without interpreting relation-order or delegate semantics.
func RemainingApplyOperationFingerprint(
	input RemainingApplyIdentityInput,
) (mutation.OperationFingerprint, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return mutation.OperationFingerprint{}, fmt.Errorf(
			"fingerprint remaining apply execution: %w",
			err,
		)
	}
	return mutation.NewOperationFingerprint(payload), nil
}
