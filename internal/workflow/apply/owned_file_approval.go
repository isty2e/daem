package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type HookConsumer struct {
	Name   string        `json:"name"`
	Target target.Target `json:"target"`
}

type fileReplacementNamespace struct {
	Entry             pathAuthorityFingerprintFacts
	ProvisionalParent *pathAuthorityFingerprintFacts `json:",omitempty"`
}

type fileReplacementWitness struct {
	Subject, File, QualifiedFile, Protection string
	Namespace                                fileReplacementNamespace
	Selected                                 string
	Hooks                                    []HookConsumer
}

func observeReplacementFiles(ctx context.Context, planned commandPlan, selection topologyprojection.FileReplacementSelection) ([]fileReplacementWitness, error) {
	if planned.result.Reconciliation.HasErrors() {
		return nil, fmt.Errorf("selected file replacement is blocked")
	}
	var model topologyhook.Model
	if selection.Declaration().Kind() == entity.KindHookAsset {
		env := planned.context.RuntimeEnvironment
		var err error
		model, err = topologyhook.Lower(env.HookAssets(), env.Hooks())
		if err != nil {
			return nil, err
		}
	}
	var witnesses []fileReplacementWitness
	for _, row := range planned.assessment.Reconciliation.ManagedPaths() {
		file, err := resolveManagedMutationPath(planned, row.Subject(), row.Destination())
		if err != nil {
			return nil, err
		}
		auth, err := mutation.ObserveDirectoryEntryAuthorityBounded(file, physicalwork.MaximumPhysicalPathDepth, planned.context.physicalBudget)
		if err != nil {
			return nil, err
		}

		w := fileReplacementWitness{Subject: row.Subject().String(), File: file}
		if exact, ok := auth.Exact(); ok {
			w.Namespace.Entry = pathAuthorityFingerprintFactsFor(exact)
		} else {
			provisional, _ := auth.Provisional()
			w.Namespace.Entry = pathAuthorityFingerprintFacts{Key: provisional.CandidateKey(), SemanticsWitness: provisional.CandidateWitness()}
			parent := pathAuthorityFingerprintFactsFor(provisional.Namespace())
			w.Namespace.ProvisionalParent = &parent
		}
		if ref, ok := auth.Reference(); ok {
			w.QualifiedFile = ref.Locator()
		} else {
			w.QualifiedFile, err = mutation.ResolveDirectoryEntryPathBounded(file, physicalwork.MaximumPhysicalPathDepth, planned.context.physicalBudget)
			if err != nil {
				return nil, err
			}
		}
		entry, err := storagecommit.ObserveEntryIdentity(ctx, w.QualifiedFile)
		switch {
		case errors.Is(err, fs.ErrNotExist) && row.Kind() == reconcile.ManagedPathCreate:
			w.Protection = "absent"
		case err != nil:
			return nil, err
		case row.Kind() == reconcile.ManagedPathCreate || entry.Kind() != mutationfs.EntryKindFile:
			return nil, fmt.Errorf("selected file changed during assessment")
		default:
			w.Protection, err = entry.OwnershipFingerprint()
			if err != nil {
				return nil, err
			}
		}
		for _, p := range model.Projections() {
			if slices.Contains(model.AssetSubjectsOf(p.SubjectID()), row.Subject()) {
				w.Hooks = append(w.Hooks, HookConsumer{p.EntityID().Name(), p.Target()})
			}
		}
		witnesses = append(witnesses, w)
	}
	if len(witnesses) == 0 {
		return nil, fmt.Errorf("no selected file placement")
	}
	return witnesses, nil
}

func replacementApprovalPayload(planned commandPlan) ([]byte, error) {
	if r := planned.contributionRepair; r != nil {
		return r.payload(planned.context.nativeReplacement.Declaration().String())
	}
	if _, ok := planned.context.nativeReplacement.(topologyprojection.SkillReplacementSelection); ok {
		return skillApprovalPayload(planned)
	}
	sel, ok := planned.context.nativeReplacement.(topologyprojection.FileReplacementSelection)
	if !ok || sel.Declaration().Kind() == entity.KindAgentConfig {
		return nativeReplacementApprovalPayload(planned)
	}
	contract, ok := planned.context.Lockfile.Locked.ExactSupplySubject(sel.Declaration())
	if !ok || len(planned.fileWitnesses) == 0 {
		return nil, fmt.Errorf("replacement requires observed placements and an exact source")
	}
	supply, ok := contract.ExactSupply()
	if !ok {
		return nil, fmt.Errorf("replacement requires exact supply identity")
	}
	// The command is not an approval for any carrier, including one with
	// independent pending work in the same workspace.
	planned.assessment.GlobalCarrierClaims = durablecarrier.EmptyGlobalCarrierClaims()
	identity, err := applyOperationIdentity(planned, reconcile.ContextApply)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Operation, Declaration string
		Source                 operationplan.ReplacementSource
		Identity               operationplan.ApplyIdentityInput
		Placements             []fileReplacementWitness
	}{"replace-file/v1", sel.Declaration().String(), operationplan.ReplacementSource{
		Subject: contract.SubjectID().String(), SourceID: string(supply.SourceID()), ResolvedRef: string(supply.ResolvedRef()), ContentHash: string(supply.ContentHash()),
	}, identity, planned.fileWitnesses})
}
