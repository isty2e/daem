package apply

import (
	"encoding/json"

	journalobservation "github.com/isty2e/daem/internal/effect/journal/observation"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
)

func namedApplyApprovalFingerprint(
	planned commandPlan,
	operation mutation.OperationFingerprint,
	authority applyAuthorityEvidence,
) (mutation.OperationFingerprint, error) {
	selection := planned.context.NamedSelection
	input := operationplan.NamedApplyApprovalInput{
		Subjects: planned.context.SelectedProjections.Subjects(),
	}
	for _, id := range selection.resources {
		input.Resources = append(input.Resources, id.String())
	}
	for _, key := range selection.keys {
		input.Keys = append(input.Keys, key.String())
	}
	for _, decision := range planned.assessment.Reconciliation.MutatingManagedPaths() {
		if decision.ContentKind() != realization.PathProjectionFile {
			continue
		}
		mode := operationplan.NamedApplyFileMode{
			Subject: decision.Subject(), Policy: string(decision.PermissionPolicy()),
			Desired: decision.DesiredFileMode(), Live: decision.LiveFileMode(),
		}
		if before, present := decision.PreviousState(); present {
			mode.Previous = before.FileMode()
		}
		input.FileModes = append(input.FileModes, mode)
	}

	writers := make(map[string]struct{}, len(authority.documentWriteRequests))
	for _, request := range authority.documentWriteRequests {
		writers[request.Path] = struct{}{}
	}
	for _, evidence := range planned.assessment.NativeApproval {
		for _, alias := range evidence.Aliases {
			request, err := evidence.AuthorityRequest(alias)
			if err != nil {
				return mutation.OperationFingerprint{}, err
			}
			if _, writes := writers[request.Path]; !writes {
				continue
			}
			protection, err := nativeDocumentApprovalProtection(evidence)
			if err != nil {
				return mutation.OperationFingerprint{}, err
			}
			input.Documents = append(input.Documents, protection)
			break
		}
	}

	return operationplan.NamedApplyApprovalFingerprint(operation, authority.authorityFingerprint, input)
}

func nativeDocumentApprovalProtection(evidence journalobservation.ApprovalEvidence) (operationplan.DocumentApprovalProtection, error) {
	var namespaces []ownershipObservationFingerprintFacts
	for _, alias := range evidence.Aliases {
		fact := ownershipObservationFingerprintFacts{Destination: alias.AggregateRoot().String(), FootprintKind: output.WholePathFootprint().Kind().String()}
		if exact, present := evidence.Authority.Exact(); present {
			fact.AuthorityKind = "exact"
			fact.PathAuthority = pathAuthorityFingerprintFactsFor(exact)
		} else {
			missing, _ := evidence.Authority.Provisional()
			fact.AuthorityKind = "provisional"
			fact.ProvisionalCandidateKey = missing.CandidateKey()
			fact.ProvisionalWitness = missing.CandidateWitness()
			fact.ProvisionalNamespaceKey = missing.Namespace().Key()
			fact.ProvisionalNamespaceWitness = missing.Namespace().Witness()
		}
		namespaces = append(namespaces, fact)
	}
	namespace, err := json.Marshal(namespaces)
	if err != nil {
		return operationplan.DocumentApprovalProtection{}, err
	}
	protection := operationplan.DocumentApprovalProtection{Namespace: namespace, Protection: evidence.Protection}
	for _, role := range evidence.Roles {
		child, _ := role.Coordinate().DirectoryChild()
		root := role.RootReference()
		protection.Roles = append(protection.Roles, operationplan.ReplacementRole{
			Root:   operationplan.ReplacementRoot{Identity: root.Identity(), Policy: root.LocatorPolicy()},
			Target: string(role.Target()), Scope: string(role.Scope()), Path: role.Destination().String(), Child: child, Policy: role.PolicyID(),
		})
	}
	for _, root := range evidence.GlobalLocations {
		protection.Global = append(protection.Global, operationplan.ReplacementRoot{Identity: root.Identity(), Policy: root.LocatorPolicy()})
	}
	return protection, nil
}
