package recoveryoperation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/effect/execute/selecteddocument"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
)

// SelectedContributionRecoveryPlan describes v28 only. The recovery action is
// regenerated under leases, never serialized as a replacement document image.
type SelectedContributionRecoveryPlan struct {
	source             journalinventory.ActiveJournal
	inventory          recoverableInventoryAuthority
	observation        string
	requests           []mutation.PhysicalAuthorityRequest
	targets            []SelectedRecoveryTarget
	finalize, prepared bool
}

func (SelectedContributionRecoveryPlan) recoverablePlan() {}
func (p SelectedContributionRecoveryPlan) Clone() RecoverablePlan {
	p.inventory = p.inventory.clone()
	p.requests = slices.Clone(p.requests)
	p.targets = p.Targets()
	return p
}

func (SelectedContributionRecoveryPlan) AuthorityKind() RecoveryAuthorityKind {
	return RecoveryAuthorityActiveJournal
}
func (p SelectedContributionRecoveryPlan) HasErrors() bool { return p.observation == "" }
func (p SelectedContributionRecoveryPlan) OperationID() string {
	return p.source.Identity().OperationID()
}

func (p SelectedContributionRecoveryPlan) OperationDir() string           { return p.source.OperationDir() }
func (p SelectedContributionRecoveryPlan) FinalizeOnly() bool             { return p.finalize }
func (p SelectedContributionRecoveryPlan) ObservationFingerprint() string { return p.observation }
func (p SelectedContributionRecoveryPlan) Targets() []SelectedRecoveryTarget {
	rows := slices.Clone(p.targets)
	for i := range rows {
		rows[i].Consumers = slices.Clone(rows[i].Consumers)
	}
	return rows
}

func (p SelectedContributionRecoveryPlan) Requests() []mutation.PhysicalAuthorityRequest {
	return slices.Clone(p.requests)
}

func (p SelectedContributionRecoveryPlan) SameExecutionAuthority(other RecoverablePlan) bool {
	want, ok := other.(SelectedContributionRecoveryPlan)
	return ok && !p.HasErrors() && p.observation == want.observation && p.source.SameSource(want.source) && p.inventory.equal(want.inventory)
}

func SelectedContributionActiveRecoveryPlan(plan RecoverablePlan) (SelectedContributionRecoveryPlan, bool) {
	selected, ok := plan.(SelectedContributionRecoveryPlan)
	return selected, ok
}

func loadSelectedContributionPlan(ctx context.Context, paths journalpublication.Paths, options PlanLoadOptions, inventory journalinventory.RootInventory) (SelectedContributionRecoveryPlan, error) {
	source := inventory.Active()
	if source == nil || !options.TreeBaseline.Empty() {
		return SelectedContributionRecoveryPlan{}, fmt.Errorf("selected contribution recovery requires its active journal")
	}
	prepared := inventory.Decision().State() == retirement.StatePrepared
	authority, err := newRecoverableInventoryAuthority(inventory, prepared)
	if err != nil {
		return SelectedContributionRecoveryPlan{}, err
	}
	plan, err := assessSelectedContribution(ctx, paths, options, *source, prepared, nil)
	if err != nil {
		return SelectedContributionRecoveryPlan{}, err
	}
	plan.inventory = authority
	return plan, nil
}

func assessSelectedContribution(ctx context.Context, paths journalpublication.Paths, options PlanLoadOptions, source journalinventory.ActiveJournal, prepared bool, apply func(SelectedContributionRecoveryPlan, []func(context.Context) error) error) (plan SelectedContributionRecoveryPlan, resultErr error) {
	journal, ok := source.Record().SelectedContribution()
	profile := options.NativeDocuments
	if !ok || profile == nil || profile.StateReader == nil || profile.StateCodec == nil || profile.Budget == nil {
		return plan, fmt.Errorf("selected contribution recovery requires its state and root profile")
	}
	owner, err := journal.Owner()
	if err != nil {
		return plan, err
	}
	actualOwner, err := journalqualification.ObserveRestorationOwner(paths.StatefilePath, profile.Budget)
	if err != nil {
		return plan, err
	}
	if owner.Key() != actualOwner || owner.ManifestPath() != profile.ManifestPath {
		return plan, fmt.Errorf("selected journal owner differs from the current workspace")
	}
	snapshot, err := profile.StateReader(ctx)
	if err != nil {
		return plan, err
	}
	finalize, err := journal.StateBoundary(snapshot, profile.StateCodec, prepared)
	if err != nil {
		return plan, err
	}
	plan = SelectedContributionRecoveryPlan{source: source, finalize: finalize, prepared: prepared}
	facts := []string{source.Identity().JournalAuthorityFingerprint()}
	if finalize {
		plan.observation = journalrecord.Fingerprint([]byte(facts[0] + "\x00finalize"))
		return plan, nil
	}
	filesystem, ok := options.Filesystem.(mutationfs.RootedStore)
	if !ok || profile.RawRegistry == nil || profile.RestoreSelectedContribution == nil {
		return plan, fmt.Errorf("selected recovery requires rooted IO, current claims and contribution codecs")
	}
	registry, err := profile.RawRegistry(ctx)
	if err != nil {
		return plan, err
	}
	var effects []func(context.Context) error
	for _, placement := range journal.Placements() {
		if len(placement.Proof) == 0 || string(placement.Proof) == "null" {
			continue
		}
		roots, err := openSelectedContributionRoots(ctx, *profile, snapshot, placement)
		if err != nil {
			return plan, err
		}
		defer func() { resultErr = errors.Join(resultErr, roots.Close()) }()
		aliases, writer, err := placement.NamespaceEvidence()
		if err != nil {
			return plan, err
		}
		namespace, err := journalnamespace.Reobserve(ctx, aliases, roots.Selection(), profile.Protection, filesystem, profile.Budget, writer)
		if err != nil {
			return plan, err
		}
		recorded, err := placement.PathAuthority()
		if err != nil {
			return plan, err
		}
		current, exact := namespace.Observation().Exact()
		if !exact || !current.Equal(recorded) {
			return plan, fmt.Errorf("selected document referent changed since journal capture")
		}
		fact, compensate, err := selecteddocument.Compensation(ctx, namespace, placement, owner, registry, profile.RestoreSelectedContribution, filesystem, profile.Budget)
		if err != nil {
			return plan, err
		}
		if compensate == nil {
			continue
		}
		before, _, err := placement.Contributors()
		if err != nil {
			return plan, err
		}
		item := before.Contribution()
		ref, ok := namespace.Observation().Reference()
		if !ok {
			return plan, fmt.Errorf("selected contribution has no qualified referent")
		}
		out := SelectedRecoveryTarget{Subject: before.Subject(), Scope: item.Scope(), Destination: item.AggregateRoot().String(), Path: ref.Locator()}
		for _, a := range namespace.Addresses() {
			if !slices.Contains(out.Consumers, a.Target()) {
				out.Consumers = append(out.Consumers, a.Target())
			}
		}
		plan.targets = append(plan.targets, out)
		effects = append(effects, compensate)
		facts = append(facts, recorded.Key(), fact)
		for _, alias := range namespace.Aliases() {
			request, err := alias.PhysicalAuthorityRequest()
			if err != nil {
				return plan, err
			}
			plan.requests = append(plan.requests, request)
		}
	}
	data, err := json.Marshal(facts)
	if err != nil {
		return plan, err
	}
	plan.observation = journalrecord.Fingerprint(data)
	if apply != nil {
		return plan, apply(plan, effects)
	}
	return plan, nil
}

func openSelectedContributionRoots(ctx context.Context, profile Profile, snapshot durable.Snapshot, placement journalrecord.SelectedPlacement) (owned *OwnedRoots, resultErr error) {
	anchors, err := placement.RootEvidence()
	if err != nil {
		return nil, err
	}
	roots := &OwnedRoots{}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, roots.Close())
		}
	}()
	for _, anchor := range anchors {
		var path string
		switch {
		case anchor.Manifest:
			path = profile.Manifest
		case anchor.Alternative != "" && profile.ResolvePoint != nil:
			path, err = profile.ResolvePoint(anchor.Reference, anchor.Alternative)
		case anchor.Alternative == "" && profile.ResolveSelectedRoot != nil:
			path, err = profile.ResolveSelectedRoot(snapshot, anchor.Reference)
		case anchor.Alternative == "" && profile.ResolveRoot != nil:
			path, err = profile.ResolveRoot(anchor.Reference)
		}
		if err != nil {
			return nil, err
		}
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("selected recovery root is not independently resolved")
		}
		var selection journalnamespace.RootSelection
		if anchor.Alternative != "" {
			selection, err = journalnamespace.CaptureRecordedEndpointRoot(ctx, path, anchor.Alternative, anchor.Provenance, profile.Budget)
		} else {
			selection, err = journalnamespace.CaptureRecordedRoot(ctx, path, anchor.Provenance, profile.Budget)
		}
		if err != nil {
			return nil, err
		}
		roots.retained = append(roots.retained, selection)
		roots.selection, err = roots.selection.With(anchor.Reference, selection)
		if err != nil {
			return nil, err
		}
	}
	return roots, nil
}

type SelectedContributionRetirement struct{ continuation *RetirementContinuation }

func PrepareSelectedContributionRetirement(ctx context.Context, source journalinventory.ActiveJournal, budget *physicalwork.Budget, filesystem mutationfs.RootedStore, codec durable.SnapshotCodec) (*SelectedContributionRetirement, error) {
	if _, ok := source.Record().SelectedContribution(); !ok || budget == nil || filesystem == nil || codec == nil {
		return nil, fmt.Errorf("selected contribution retirement requires its v28 record and rooted authority")
	}
	if budget.RequireCapturePending() == nil {
		if err := budget.AdmitRemovalDemands(recovery.RemovalDemandSet{}); err != nil {
			return nil, err
		}
	}
	identity := source.Identity()
	fingerprint := identity.JournalAuthorityFingerprint()
	record, err := retirement.NewRecord(identity.OperationID(), fingerprint, retirement.PhasePrepared)
	if err != nil {
		return nil, err
	}
	prepared, err := prepareRetirement(ctx, retirementExecution{record: record, activePath: source.OperationDir(), activeAuthority: source.PhysicalAuthority(), journalFingerprint: fingerprint, start: retirementStartActive}, filepath.Dir(source.OperationDir()), physicalwork.MaximumPhysicalPathDepth, budget, filesystem, codec)
	if err != nil {
		return nil, err
	}
	prepared.journalDecoder = journalrecord.DecodeSelectedContributionSnapshot
	return &SelectedContributionRetirement{prepared}, nil
}

func (r *SelectedContributionRetirement) Close() error { return r.continuation.Close() }

func (r *SelectedContributionRetirement) Complete(ctx context.Context, validateTerminal func(context.Context) error) error {
	if ctx == nil || r == nil || r.continuation == nil || validateTerminal == nil {
		return fmt.Errorf("selected contribution retirement requires terminal validation")
	}
	prepared := r.continuation
	prepared.mu.Lock()
	defer prepared.mu.Unlock()
	if prepared.closed || prepared.consumed {
		return fmt.Errorf("selected contribution retirement already consumed")
	}
	if err := validateTerminal(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	prepared.consumed = true
	return executePreparedRetirement(ctx, prepared, nil)
}

func ExecuteSelectedContributionRecovery(ctx context.Context, plan SelectedContributionRecoveryPlan, paths journalpublication.Paths, options PlanLoadOptions, filesystem mutationfs.RootedStore, validate, accept func(context.Context) error) (resultErr error) {
	if ctx == nil || options.NativeDocuments == nil || validate == nil || accept == nil || plan.HasErrors() {
		return fmt.Errorf("selected contribution recovery requires a qualified plan")
	}
	if err := validate(ctx); err != nil {
		return err
	}
	inventory, err := journalinventory.LoadRoot(ctx, paths.RecoveryDir, inventoryOptionsFromPlan(options))
	if err != nil {
		return err
	}
	current, err := loadSelectedContributionPlan(ctx, paths, options, inventory)
	if err != nil {
		return err
	}
	if !plan.SameExecutionAuthority(current) {
		return mutation.StaleSnapshotError{}
	}
	profile := options.NativeDocuments
	retiring, err := PrepareSelectedContributionRetirement(ctx, current.source, profile.Budget, filesystem, profile.StateCodec)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, retiring.Close()) }()
	if !current.finalize {
		_, err := assessSelectedContribution(ctx, paths, options, current.source, current.prepared, func(fresh SelectedContributionRecoveryPlan, actions []func(context.Context) error) error {
			if fresh.observation != current.observation || !slices.Equal(fresh.requests, current.requests) {
				return mutation.StaleSnapshotError{}
			}
			if err := validate(ctx); err != nil {
				return err
			}
			for _, action := range actions {
				if err := action(ctx); err != nil {
					return err
				}
			}
			return accept(ctx)
		})
		if err != nil {
			return err
		}
	}
	return retiring.Complete(ctx, func(ctx context.Context) error {
		if err := validate(ctx); err != nil {
			return err
		}
		terminal, err := assessSelectedContribution(ctx, paths, options, current.source, current.prepared, nil)
		if err != nil {
			return err
		}
		if terminal.finalize != current.finalize || len(terminal.requests) > 0 {
			return fmt.Errorf("selected contributions have not reached the terminal recovery fence")
		}
		return nil
	})
}
