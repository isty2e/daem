package apply

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/execute/selecteddocument"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	journalobservation "github.com/isty2e/daem/internal/effect/journal/observation"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/realization/aggregate"
	aggregatecodec "github.com/isty2e/daem/internal/realization/aggregate/codec"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type contributionEffect struct {
	prepared        selecteddocument.Prepared
	ns              journalnamespace.DocumentNamespace
	next            durable.ManagedAggregateState
	peers           []aggregate.ManagedContribution
	budget          *physicalwork.Budget
	createsDocument bool
}

func (e contributionEffect) Execute(ctx context.Context, active journalinventory.ActiveJournal) error {
	if _, ok := active.Record().SelectedContribution(); !ok {
		return fmt.Errorf("selected contribution requires a published recovery record")
	}
	return e.prepared.Publish(ctx)
}

func (e contributionEffect) RequirePublished(ctx context.Context) error {
	doc, _, _, err := e.ns.ReadReferent(ctx, selecteddocument.MaximumDocumentBytes, e.budget)
	if err != nil {
		return err
	}
	expected := e.next.Contribution()
	plan, err := aggregatecodec.PlanSelectedContribution(doc, expected, expected, e.peers)
	if err != nil {
		return err
	}
	if !plan.Evidence().Current {
		return fmt.Errorf("selected contribution did not reach its locked state")
	}
	return nil
}

type ContributionDiff struct {
	Key              output.KeyPath
	File             string
	Present          bool
	Current, Desired string
}
type selectedContributionRepair struct {
	owner               stateauthority.Authority
	plans               []contributionEffect
	outputs             []ReplacementOutput
	diff                []ContributionDiff
	approvals           []contributionApproval
	requests            []mutation.PhysicalAuthorityRequest
	successor           durable.Snapshot
	registryFingerprint string
}

func selectsContribution(selection topologyprojection.ReplacementSelection) bool {
	if selection == nil {
		return false
	}
	switch selection.Declaration().Kind() {
	case entity.KindMCPServer, entity.KindHook:
		return true
	}
	return false
}

func (p *commandPlan) prepareContributionRepair(ctx context.Context) error {
	native, ok := p.nativeOperation.NativeInput()
	if !ok || native.Documents == nil || p.projectRoot == nil {
		return fmt.Errorf("selected contribution requires retained document and project authority")
	}
	evidence := native.Documents.Evidence()
	namespaces := evidence.Namespaces()
	approvals, err := evidence.ApprovalEvidence()
	if err != nil {
		return err
	}
	scope, err := journalnamespace.RegistryScope(namespaces)
	if err != nil {
		return err
	}
	scoped, err := native.Registry.Documents(scope)
	if err != nil {
		return err
	}
	fingerprint, err := scoped.Fingerprint()
	if err != nil {
		return err
	}
	r := &selectedContributionRepair{owner: native.Owner, registryFingerprint: fingerprint}
	for _, row := range p.assessment.SelectedContributions {
		address := row.Before.Contribution().Address().Document()
		i := slices.IndexFunc(namespaces, func(ns journalnamespace.DocumentNamespace) bool { return slices.Contains(ns.Addresses(), address) })
		approval := slices.IndexFunc(approvals, func(fact journalobservation.ApprovalEvidence) bool { return slices.Contains(fact.Aliases, address) })
		doc, _, ok := evidence.Document(address)
		if !ok || i < 0 || approval < 0 {
			return fmt.Errorf("selected contribution has no retained evidence")
		}
		out := ReplacementOutput{Companion: row.Companion}
		for _, asset := range row.Assets {
			out.Assets = append(out.Assets, ReferencedAsset{Name: asset.Name, State: asset.State})
		}
		if err := r.add(ctx, namespaces[i], native.Registry, native.Budget, doc, row.Before, row.After, row.Peers, approvals[approval].Protection, out); err != nil {
			return err
		}
	}
	if len(r.plans) == 0 {
		return fmt.Errorf("no qualified contribution to replace")
	}
	if err := r.settle(p.assessment.CurrentState); err != nil {
		return err
	}
	if slices.ContainsFunc(r.outputs, func(out ReplacementOutput) bool { return out.Action != "current" }) {
		_, codec, _, err := nativePersistenceCodecs(ctx)
		if err != nil {
			return err
		}
		record, err := r.journal(journalpublication.PlanningOperationID(), p.assessment.CurrentState, codec)
		if err != nil {
			return err
		}
		if _, err := record.Encode(); err != nil {
			return err
		}
	}
	p.contributionRepair = r
	return nil
}

type contributionApproval struct {
	// The codec digest binds the actual selected entry; peer bytes and recovery
	// splicing hints are deliberately excluded. The placement still binds roots
	// and alias routes, including those not named by --target.
	Placement         journalrecord.SelectedPlacement
	Entry, Protection string
	Roles             []string
	Output            ReplacementOutput
}

func (r *selectedContributionRepair) add(ctx context.Context, ns journalnamespace.DocumentNamespace, registry ownership.Registry, budget *physicalwork.Budget, doc aggregate.Document, previous, next durable.ManagedAggregateState, peers []aggregate.ManagedContribution, protection string, out ReplacementOutput) error {
	before, after := previous.Contribution(), next.Contribution()
	patch, err := aggregatecodec.PlanSelectedContribution(doc, before, after, peers)
	if err != nil {
		return err
	}
	effect, err := selecteddocument.Prepare(ctx, selecteddocument.Input{Namespace: ns, Owner: r.owner, Registry: registry, Before: previous, After: next, Patch: patch.Patch, Filesystem: storagecommit.Adapter{}, Budget: budget, CreateMode: aggregate.DocumentFileMode})
	if err != nil {
		return err
	}
	ev := patch.Evidence()
	switch {
	case ev.Absent:
		out.Action = "recreate"
	case !ev.Current:
		out.Action = "replace"
	case !previous.Equal(next):
		out.Action = "record"
	default:
		out.Action = "current"
	}
	if effect.Mutates() == ev.Current {
		return fmt.Errorf("selected contribution patch and observation disagree")
	}
	actual, present := patch.ActualValue()
	recorded, desired := before.CanonicalContribution(), after.CanonicalContribution()
	out.InstalledBaseline = observe.CompareInstalled(present && actual == recorded, desired == recorded)
	out.Scope = before.Scope()
	reference, ok := ns.Observation().Reference()
	if !ok {
		return fmt.Errorf("selected contribution lacks a qualified file")
	}
	out.Referent = reference.Locator()
	for _, alias := range ns.Aliases() {
		req, err := alias.PhysicalAuthorityRequest()
		if err != nil {
			return err
		}
		r.requests = append(r.requests, req)
		if alias.Address() == before.Address().Document() {
			out.File = req.Path
		}
		if t := alias.Address().Target(); !slices.Contains(out.Consumers, t) {
			out.Consumers = append(out.Consumers, t)
		}
	}
	if out.File == "" {
		return fmt.Errorf("recorded contribution is outside selected document")
	}
	for _, role := range ns.PhysicalRoles() {
		if !slices.Contains(out.Consumers, role.Target()) {
			out.Consumers = append(out.Consumers, role.Target())
		}
	}
	slices.Sort(out.Consumers)
	r.plans = append(r.plans, contributionEffect{effect, ns, next, peers, budget, !doc.Exists()})
	r.outputs = append(r.outputs, out)
	r.diff = append(r.diff, ContributionDiff{Key: before.Address().KeyPath(), File: out.File, Present: present, Current: actual, Desired: desired})
	placement := effect.Placement()
	placement.Proof = nil
	approval := contributionApproval{Placement: placement, Entry: ev.Digest, Protection: protection, Output: out}
	for _, role := range ns.PhysicalRoles() {
		approval.Roles = append(approval.Roles, role.PolicyID()+"\x00"+role.Destination().String())
	}
	for _, root := range ns.GlobalLocations() {
		approval.Roles = append(approval.Roles, root.Identity()+"\x00"+root.LocatorPolicy())
	}
	slices.Sort(approval.Roles)
	r.approvals = append(r.approvals, approval)
	return nil
}

func (r *selectedContributionRepair) settle(before durable.Snapshot) error {
	rows := before.ManagedAggregates()
	for _, p := range r.plans {
		i := slices.IndexFunc(rows, func(row durable.ManagedAggregateState) bool {
			return row.Subject() == p.next.Subject() && row.Contribution().Contract().Equal(p.next.Contribution().Contract())
		})
		if i < 0 {
			return fmt.Errorf("selected contribution is no longer recorded")
		}
		rows[i] = p.next
	}
	var err error
	r.successor, err = before.WithManagedAggregates(rows)
	return err
}

func (r *selectedContributionRepair) payload(declaration string) ([]byte, error) {
	return json.Marshal(struct {
		Operation, Declaration, Owner, Manifest, Registry string
		Placements                                        []contributionApproval
	}{"replace-contribution/v1", declaration, r.owner.Key().String(), r.owner.ManifestPath(), r.registryFingerprint, r.approvals})
}

func (r *selectedContributionRepair) journal(id string, before durable.Snapshot, codec durable.SnapshotEncoder) (journalrecord.SelectedContribution, error) {
	placements := make([]journalrecord.SelectedPlacement, 0, len(r.plans))
	for _, e := range r.plans {
		placements = append(placements, e.prepared.Placement())
	}
	return journalrecord.NewSelectedContribution(id, r.owner, before, r.successor, placements, codec)
}

func (r *selectedContributionRepair) batch() selectedRepairBatch[contributionEffect, journalrecord.SelectedContribution, *recoveryoperation.SelectedContributionRetirement] {
	return selectedRepairBatch[contributionEffect, journalrecord.SelectedContribution, *recoveryoperation.SelectedContributionRetirement]{
		r.plans, r.outputs, r.successor, r.journal,
		func(ctx context.Context, paths journalpublication.Paths, rec journalrecord.SelectedContribution, authority *rootedpath.EntryAuthority, budget *physicalwork.Budget) (journalinventory.ActiveJournal, error) {
			return journalpublication.CaptureSelectedContribution(ctx, paths, rec, journalpublication.SelectedContributionPublicationOptions{OperationAuthority: authority, Filesystem: storagecommit.Adapter{}, Budget: budget})
		}, recoveryoperation.PrepareSelectedContributionRetirement,
		func(ctx context.Context, p commandPlan, _ []ReplacementOutput) error {
			reg, err := ownershipstore.ReadProtectionRegistryBounded(ctx, p.context.Paths.OwnershipRegistryPath, physicalwork.MaximumPhysicalPathDepth, p.context.physicalBudget)
			if err != nil {
				return err
			}
			for _, e := range r.plans {
				if err := selecteddocument.RequireWrite(e.ns, r.owner, reg, e.next.Contribution(), e.createsDocument); err != nil {
					return err
				}
			}
			return nil
		},
	}
}
