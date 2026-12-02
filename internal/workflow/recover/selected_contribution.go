package recover

import (
	"path/filepath"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/operationplan"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/recoverygate"
)

func selectedContributionRecoveryFingerprint(paths daempaths.Paths, plan journal.SelectedContributionRecoveryPlan, stateDir recoverygate.StateDirAuthority) (mutation.OperationFingerprint, error) {
	state, err := stateDir.IdentityFingerprint()
	if err != nil {
		return mutation.OperationFingerprint{}, err
	}
	return mutation.NewOperationFingerprint([]byte("recover-selected-contribution\x00" + paths.RecoveryDir + "\x00" + state + "\x00" + plan.ObservationFingerprint())), nil
}

func buildSelectedContributionRecoveryAuthority(paths daempaths.Paths, plan journal.SelectedContributionRecoveryPlan, stateDir recoverygate.StateDirAuthority) (recoveryAuthorityEvidence, error) {
	builder, err := newRecoveryAuthorityBuilder(paths)
	if err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	state, err := stateDir.IdentityFingerprint()
	if err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	if err := builder.AddFingerprintOnly(operationplan.FactStateDirIdentity, paths.StateDir, mutation.AccessShared, mutation.PathEffectDirectoryEntry, state); err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	for _, path := range []string{paths.StateDir, paths.OwnershipRegistryPath} {
		if err := builder.AddLogicalPair(path, mutation.AccessShared, mutation.AccessShared); err != nil {
			return recoveryAuthorityEvidence{}, err
		}
	}
	for _, path := range []string{paths.RecoveryDir, plan.OperationDir(), filepath.Join(plan.OperationDir(), journalrecord.FileName), paths.StatefilePath} {
		if err := builder.AddLogicalPair(path, mutation.AccessExclusive, mutation.AccessExclusive); err != nil {
			return recoveryAuthorityEvidence{}, err
		}
	}
	for _, request := range plan.Requests() {
		if err := builder.AddDocumentWritePair(request.Path, request.Target, request.Scope); err != nil {
			return recoveryAuthorityEvidence{}, err
		}
	}
	compiled := builder.Compile()
	domains, err := recoverygate.LowerDomainSteps(compiled.DomainSteps())
	if err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	requests := compiled.DocumentWriteRequests()
	physical, err := mutation.NewPhysicalAuthoritySet(requests...)
	if err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	fingerprint, err := operationplan.RecoverAuthorityFingerprint(compiled)
	if err != nil {
		return recoveryAuthorityEvidence{}, err
	}
	return recoveryAuthorityEvidence{domains: domains, initialDocumentWrites: physical, documentWriteRequests: requests, authorityFingerprint: fingerprint}, nil
}
