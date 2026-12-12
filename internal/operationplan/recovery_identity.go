package operationplan

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/isty2e/daem/internal/effect/mutation"
	footprintcodec "github.com/isty2e/daem/internal/encoding/footprint"
)

type NativeActiveRecoveryIdentityInput struct {
	ManifestRoot, StatefilePath, RecoveryDir   string
	OperationID, Observation, StateDirIdentity string
}

func (input NativeActiveRecoveryIdentityInput) canonicalBytes() []byte {
	return []byte(strings.Join([]string{
		input.ManifestRoot, input.StatefilePath, input.RecoveryDir,
		input.OperationID, input.Observation, input.StateDirIdentity,
	}, "\x00"))
}

func (input NativeActiveRecoveryIdentityInput) Fingerprint() mutation.OperationFingerprint {
	return mutation.NewOperationFingerprint(input.canonicalBytes())
}

type NativeReleaseRecoveryIdentityInput struct {
	RecoveryDir, LocalManifest, LocalDefaultLock, LocalState string
	OperationID, Observation, StateDirIdentity               string
}

func (input NativeReleaseRecoveryIdentityInput) canonicalBytes() []byte {
	return []byte(strings.Join([]string{
		input.RecoveryDir, input.LocalManifest, input.LocalDefaultLock, input.LocalState,
		input.OperationID, input.Observation, input.StateDirIdentity,
	}, "\x00"))
}

func (input NativeReleaseRecoveryIdentityInput) Fingerprint() mutation.OperationFingerprint {
	return mutation.NewOperationFingerprint(input.canonicalBytes())
}

// ManagementReleaseRecoveryIdentityInput binds the selected workspace and
// qualified observation without fingerprinting unrelated registry contents.
type ManagementReleaseRecoveryIdentityInput struct {
	RecoveryDir, StatefilePath                 string
	OperationID, Observation, StateDirIdentity string
}

func (input ManagementReleaseRecoveryIdentityInput) Fingerprint() mutation.OperationFingerprint {
	return mutation.NewOperationFingerprint([]byte(strings.Join([]string{
		input.RecoveryDir, input.StatefilePath, input.OperationID, input.Observation, input.StateDirIdentity,
	}, "\x00")))
}

// RecoveryPathAuthorityFingerprint is one owner-supplied exact path-authority
// identity projected into an active recovery fingerprint.
type RecoveryPathAuthorityFingerprint struct {
	Key              string
	SemanticsWitness string
}

// ActiveRecoveryCleanupObligation is one owner-classified removal continuation.
type ActiveRecoveryCleanupObligation struct {
	Scope       string
	Destination string
	Action      string
	Readiness   string
	Reason      string
	Detail      string
}

// ActiveRecoveryClaimTransition is one owner-supplied durable claim transition.
type ActiveRecoveryClaimTransition struct {
	Kind                    string
	PathAuthority           RecoveryPathAuthorityFingerprint
	Footprint               footprintcodec.Record
	OwnerStatefileAuthority RecoveryPathAuthorityFingerprint
	OwnerManifestPath       string
	OperationID             string
}

// ActiveRecoveryIdentityInput is the exact active-journal operation projection.
// Opaque JSON members are canonical owner projections assembled without I/O.
type ActiveRecoveryIdentityInput struct {
	ManifestRoot                 string
	StatefilePath                string
	RecoveryDir                  string
	OperationID                  string
	OperationDir                 string
	Classification               string
	JournalAuthorityFingerprint  string
	StateDirAuthorityFingerprint string
	Actions                      json.RawMessage
	GuardedActions               json.RawMessage
	RemovalCleanupObligations    []ActiveRecoveryCleanupObligation
	StatefileBefore              json.RawMessage
	ClaimTransitions             []ActiveRecoveryClaimTransition
}

// ActiveRecoveryOperationFingerprint hashes the current active-journal
// recovery projection without interpreting journal or StateDir semantics.
func ActiveRecoveryOperationFingerprint(
	input ActiveRecoveryIdentityInput,
) (mutation.OperationFingerprint, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return mutation.OperationFingerprint{}, fmt.Errorf("fingerprint recovery plan: %w", err)
	}
	return mutation.NewOperationFingerprint(payload), nil
}

// CleanupRecoveryIdentityInput is the exact cleanup-only journal operation
// projection. Journal authority is supplied as an opaque owner fingerprint.
type CleanupRecoveryIdentityInput struct {
	RecoveryDir                 string
	OperationID                 string
	Classification              string
	Action                      string
	JournalAuthorityFingerprint string
	Phase                       string
	ResiduePresent              bool
}

// CleanupRecoveryOperationFingerprint hashes the historical cleanup-only
// recovery projection without interpreting journal or retirement semantics.
func CleanupRecoveryOperationFingerprint(
	input CleanupRecoveryIdentityInput,
) (mutation.OperationFingerprint, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return mutation.OperationFingerprint{}, fmt.Errorf(
			"fingerprint journal cleanup plan: %w",
			err,
		)
	}
	return mutation.NewOperationFingerprint(payload), nil
}
