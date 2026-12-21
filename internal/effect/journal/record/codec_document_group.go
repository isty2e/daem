package record

import (
	"cmp"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
)

type recoveryDocumentObservation struct {
	Kind               string            `json:"kind"`
	Authority          *pathAuthorityDTO `json:"authority,omitempty"`
	NamespaceAuthority *pathAuthorityDTO `json:"namespace_authority,omitempty"`
}

func (record recoveryDocumentAliasRef) canonical() (aggregate.DocumentAddress, error) {
	selected, err := target.ParseTarget(record.Target)
	if err != nil {
		return aggregate.DocumentAddress{}, err
	}
	scope, err := target.ParseScope(record.Scope)
	if err != nil {
		return aggregate.DocumentAddress{}, err
	}
	destination, err := output.Parse(record.Destination)
	if err != nil {
		return aggregate.DocumentAddress{}, err
	}
	return aggregate.NewDocumentAddress(selected, scope, destination)
}

func compareDocumentAliasRefs(left, right recoveryDocumentAliasRef) int {
	for _, comparison := range []int{cmp.Compare(left.Target, right.Target), cmp.Compare(left.Scope, right.Scope), cmp.Compare(left.Destination, right.Destination)} {
		if comparison != 0 {
			return comparison
		}
	}
	return 0
}

func (record recoveryDocumentObservation) validate() error {
	switch record.Kind {
	case "exact":
		if record.Authority == nil || record.NamespaceAuthority != nil {
			return fmt.Errorf("exact observation requires only exact authority")
		}
		_, err := canonicalPathAuthority(*record.Authority)
		return err
	case "provisional":
		_, err := record.provisional()
		return err
	default:
		return fmt.Errorf("unsupported document path observation")
	}
}

func (record recoveryDocumentObservation) provisional() (pathauthority.Provisional, error) {
	if record.Kind != "provisional" || record.Authority == nil || record.NamespaceAuthority == nil {
		return pathauthority.Provisional{}, fmt.Errorf("provisional observation requires candidate and namespace authorities")
	}
	return pathauthority.NewProvisional(record.Authority.Key, record.Authority.Witness, record.NamespaceAuthority.Key, record.NamespaceAuthority.Witness)
}

func (record recoveryDocumentObservation) equal(other recoveryDocumentObservation) bool {
	if record.Kind != other.Kind || record.validate() != nil || other.validate() != nil || *record.Authority != *other.Authority {
		return false
	}
	return record.NamespaceAuthority == nil && other.NamespaceAuthority == nil || record.NamespaceAuthority != nil && other.NamespaceAuthority != nil && *record.NamespaceAuthority == *other.NamespaceAuthority
}

func (record recoveryDocumentObservation) matchesRetainedExact(exact pathauthority.Exact) bool {
	if record.validate() != nil || exact.Validate() != nil {
		return false
	}
	if record.Kind == "exact" {
		return *record.Authority == *persistedPathAuthority(exact)
	}
	missing, err := record.provisional()
	return err == nil && missing.MatchesMissingExact(exact)
}

func persistedNativeRoot(provenance rootedpath.AuthorityProvenance) recoveryRootProvenance {
	return recoveryRootProvenance{PhysicalRoot: provenance.PhysicalRoot(), ObjectFingerprint: provenance.ObjectFingerprint(), MountFingerprint: provenance.MountFingerprint()}
}

func persistedNativeObservation(observation mutation.DirectoryEntryAuthorityObservation) (recoveryDocumentObservation, error) {
	if err := observation.Validate(); err != nil {
		return recoveryDocumentObservation{}, err
	}
	if exact, known := observation.Exact(); known {
		return recoveryDocumentObservation{Kind: "exact", Authority: persistedPathAuthority(exact)}, nil
	}
	provisional, _ := observation.Provisional()
	return recoveryDocumentObservation{Kind: "provisional", Authority: &pathAuthorityDTO{Key: provisional.CandidateKey(), Witness: provisional.CandidateWitness()}, NamespaceAuthority: persistedPathAuthority(provisional.Namespace())}, nil
}
