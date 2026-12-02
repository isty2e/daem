package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/execute/skillrepair"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	payloadbuild "github.com/isty2e/daem/internal/effect/payload/build"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type selectedSkillRepair struct {
	namespace mutationnamespace.Namespace
	release   func() error
	plans     []skillrepair.Plan
	successor durable.Snapshot
	outputs   []ReplacementOutput
}

func (r *selectedSkillRepair) close() error {
	err := r.namespace.Close()
	if r.release != nil {
		err = errors.Join(err, r.release())
		r.release = nil
	}
	return err
}

func (p *commandPlan) prepareSkillRepair(ctx context.Context) error {
	selection, ok := p.context.nativeReplacement.(topologyprojection.SkillReplacementSelection)
	if !ok {
		return nil
	}
	if p.skillRepair != nil || p.projectRoot == nil || len(p.assessment.SkillRepairs) == 0 {
		return fmt.Errorf("selected skill repair requires recorded placements and a retained root")
	}

	contract, source, err := p.context.SourceEpoch.SelectedSkillSource(selection.Declaration())
	if err != nil {
		return err
	}
	identity, view, release, err := payloadbuild.MaterializeLockedSkill(ctx, selection.Declaration().Name(), contract, source)
	repair := &selectedSkillRepair{release: release}
	p.skillRepair = repair // cleaned by the plan's owner on every return
	if err != nil {
		return err
	}
	phase, err := physicalwork.NewTraversalPhase(p.context.physicalBudget)
	if err != nil {
		return err
	}
	repair.namespace, err = mutationnamespace.New(destinationResolver(p.context.Paths).Resolve, phase)
	if err != nil {
		return err
	}
	if err = repair.namespace.BindProject(p.projectRoot, nil); err != nil {
		return err
	}

	successor := make(map[topology.SubjectID]durable.ManagedPathState)
	for _, placement := range p.assessment.SkillRepairs {
		old, next := placement.Installed, placement.Desired
		if !slices.Equal(old.ConsumerTargets(), next.ConsumerTargets()) {
			return fmt.Errorf("skill repair cannot change consumers at %s", old.Destination())
		}
		if err := repair.namespace.Bind(old.Scope(), old.Destination()); err != nil {
			return err
		}
		bound, err := repair.namespace.Resolve(old.Scope(), old.Destination())
		if err != nil {
			return err
		}
		plan, err := skillrepair.Prepare(ctx, skillrepair.Options{Namespace: repair.namespace, Destination: bound, Installed: old.TreeMembers(), Source: view, Desired: identity, Filesystem: storagecommit.Adapter{}})
		if err != nil {
			return err
		}
		if !plan.Membership().Equal(next.TreeMembers()) {
			return fmt.Errorf("locked skill membership changed during replacement planning")
		}
		changes := plan.MemberChanges()
		out := ReplacementOutput{Scope: next.Scope(), File: bound.HostPath(), Consumers: next.ConsumerTargets(), Action: "current", Members: changes, InstalledBaseline: placement.Observed.CompareInstalledHashes(old.ContentHash(), next.ContentHash())}
		switch {
		case len(changes) > 0 && !placement.Observed.Exists():
			out.Action = "recreate"
		case len(changes) > 0:
			out.Action = "replace"
		case !old.Equal(next):
			out.Action = "record"
		}
		repair.outputs = append(repair.outputs, out)
		repair.plans = append(repair.plans, plan)
		successor[old.Subject()] = next
	}
	rows := p.assessment.CurrentState.ManagedPaths()
	for i, row := range rows {
		if next, ok := successor[row.Subject()]; ok {
			rows[i] = next
			delete(successor, row.Subject())
		}
	}
	if len(successor) != 0 {
		return fmt.Errorf("missing recorded skill placement")
	}
	repair.successor, err = p.assessment.CurrentState.WithManagedPaths(rows)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(repair.outputs, func(o ReplacementOutput) bool { return o.Action != "current" }) {
		return nil
	}
	if err := p.requireReplacementWriteExclusion(ctx, repair.outputs); err != nil {
		return err
	}
	_, codec, _, err := nativePersistenceCodecs(ctx)
	if err != nil {
		return err
	}
	rec, err := repair.journal(journalpublication.PlanningOperationID(), p.assessment.CurrentState, codec)
	if err != nil {
		return err
	}
	return journalpublication.AdmitSkillRecovery(p.repairJournalPaths(), rec, repair.plans)
}

func skillApprovalPayload(p commandPlan) ([]byte, error) {
	repair := p.skillRepair
	if repair == nil || len(repair.plans) != len(p.assessment.SkillRepairs) {
		return nil, fmt.Errorf("missing qualified skill member plan")
	}
	p.assessment.GlobalCarrierClaims = durablecarrier.EmptyGlobalCarrierClaims()
	identity, err := applyOperationIdentity(p, reconcile.ContextApply)
	if err != nil {
		return nil, err
	}
	type placementApproval struct {
		Subject, Installed, Desired, MemberFingerprint string
		Output                                         ReplacementOutput
	}
	placements := make([]placementApproval, 0, len(repair.plans))
	for i, r := range p.assessment.SkillRepairs {
		placements = append(placements, placementApproval{r.Installed.Subject().String(), string(r.Installed.ContentHash()), string(r.Desired.ContentHash()), repair.plans[i].Fingerprint(), repair.outputs[i]})
	}
	return json.Marshal(struct {
		Operation, Declaration string
		Identity               operationplan.ApplyIdentityInput
		Placements             []placementApproval
	}{"replace-skill-members/v1", p.context.nativeReplacement.Declaration().String(), identity, placements})
}
