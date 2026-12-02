package apply

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/effect/execute/filerepair"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/execute/preparation"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
)

type selectedFileRepair struct {
	namespace mutationnamespace.Namespace
	plans     []filerepair.Plan
	successor durable.Snapshot
	outputs   []ReplacementOutput
}

func (p *commandPlan) preparePathRepair(ctx context.Context) error {
	if selectsContribution(p.context.nativeReplacement) {
		return p.prepareContributionRepair(ctx)
	}
	if len(p.fileWitnesses) == 0 {
		return p.prepareSkillRepair(ctx)
	}
	if p.projectRoot == nil {
		return fmt.Errorf("selected file replacement requires a retained project root")
	}
	id := p.context.nativeReplacement.Declaration()
	contract, ok := p.context.Lockfile.Locked.ExactSupplySubject(id)
	if !ok {
		return fmt.Errorf("selected file requires locked supply")
	}
	locked, ok := contract.ExactSupply()
	output, materialized := contract.MaterializedFileIdentity()
	use, used := contract.ExactFileUse()
	if !materialized || !used {
		return fmt.Errorf("missing locked file use")
	}
	source, err := p.context.SourceEpoch.FileResolution(id)
	if err != nil {
		return err
	}
	if !ok || !source.Identity().Equal(locked) {
		return fmt.Errorf("locked file source is unavailable")
	}
	r := &selectedFileRepair{}
	p.fileRepair = r
	phase, err := physicalwork.NewTraversalPhase(p.context.physicalBudget)
	if err != nil {
		return err
	}
	r.namespace, err = mutationnamespace.New(destinationResolver(p.context.Paths).Resolve, phase)
	if err != nil {
		return err
	}
	if err = r.namespace.BindProject(p.projectRoot, nil); err != nil {
		return err
	}
	rows := p.assessment.Reconciliation.ManagedPaths()
	r.outputs, err = replacementFileOutputs(*p)
	if err != nil {
		return err
	}
	for i, row := range rows {
		old, ok := row.PreviousState()
		if !ok {
			return fmt.Errorf("selected file has no installed state")
		}
		if err := r.namespace.Bind(old.Scope(), old.Destination()); err != nil {
			return err
		}
		dest, err := r.namespace.Resolve(old.Scope(), old.Destination())
		if err != nil {
			return err
		}
		plan, err := filerepair.Prepare(ctx, filerepair.Options{Namespace: r.namespace, Destination: dest, Installed: old, Desired: locked, OutputHash: output.ContentHash(), Executable: use.Executable(), Source: source.View(), Filesystem: storagecommit.Adapter{}})
		if err != nil {
			return err
		}
		placement := plan.Placement()
		if (plan.InstalledHash() != row.DesiredHash() && output.ContentHash() != row.DesiredHash()) || (placement.HostPath != r.outputs[i].Referent) {
			return fmt.Errorf("selected file no longer matches its locked placement")
		}
		switch r.outputs[i].Action {
		case "recreate":
			if placement.Before.Present {
				return ErrReplacementPlanChanged
			}
		case "replace":
			if !placement.Before.Present || placement.Before == placement.After {
				return ErrReplacementPlanChanged
			}
		default:
			if placement.Before != placement.After {
				return ErrReplacementPlanChanged
			}
		}
		r.plans = append(r.plans, plan)
		p.fileWitnesses[i].Selected, err = plan.ApprovalFingerprint()
		if err != nil {
			return err
		}
	}
	effects, err := preparation.ManagedPathEffects(rows)
	if err != nil {
		return err
	}
	r.successor, err = preparation.AfterManagedPaths(p.assessment.CurrentState, effects)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(r.outputs, func(o ReplacementOutput) bool { return o.Action != "current" }) {
		return nil
	}
	if err = p.requireReplacementWriteExclusion(ctx, r.outputs); err != nil {
		return err
	}
	_, codec, _, err := nativePersistenceCodecs(ctx)
	if err != nil {
		return err
	}
	rec, err := r.journal(journalpublication.PlanningOperationID(), p.assessment.CurrentState, codec)
	if err != nil {
		return err
	}
	return journalpublication.AdmitSelectedFileRecovery(p.repairJournalPaths(), rec, r.plans)
}

func (r *selectedFileRepair) journal(id string, before durable.Snapshot, codec durable.SnapshotEncoder) (journalrecord.SelectedFile, error) {
	placements := make([]journalrecord.SelectedFilePlacement, 0, len(r.plans))
	for _, p := range r.plans {
		placements = append(placements, p.Placement())
	}
	return journalrecord.NewSelectedFile(id, before, r.successor, placements, codec)
}

func (r *selectedFileRepair) batch() selectedRepairBatch[filerepair.Plan, journalrecord.SelectedFile, *recoveryoperation.SelectedRetirement] {
	return selectedRepairBatch[filerepair.Plan, journalrecord.SelectedFile, *recoveryoperation.SelectedRetirement]{
		r.plans, r.outputs, r.successor, r.journal,
		func(ctx context.Context, paths journalpublication.Paths, record journalrecord.SelectedFile, authority *rootedpath.EntryAuthority, budget *physicalwork.Budget) (journalinventory.ActiveJournal, error) {
			return journalpublication.CaptureSelectedFile(ctx, paths, record, journalpublication.SelectedFilePublicationOptions{OperationAuthority: authority, Filesystem: storagecommit.Adapter{}, Budget: budget, Plans: r.plans})
		}, recoveryoperation.PrepareSelectedFileRetirement, checkSelectedPathWrites,
	}
}
