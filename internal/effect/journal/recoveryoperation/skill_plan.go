package recoveryoperation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/execute/skillrepair"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journalqualification "github.com/isty2e/daem/internal/effect/journal/qualification"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	"github.com/isty2e/daem/internal/effect/journal/selectedwork"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

type SelectedRecoveryTarget struct {
	Subject     topology.SubjectID
	Destination string
	Path        string
	Scope       target.Scope
	Consumers   []target.Target
	Members     []string
}

type SkillRecoveryTarget = SelectedRecoveryTarget

type SkillRecoveryPlan struct {
	source      journalinventory.ActiveJournal
	inventory   recoverableInventoryAuthority
	finalize    bool
	prepared    bool
	targets     []SkillRecoveryTarget
	observation string
	listingWork int
}

func (SkillRecoveryPlan) recoverablePlan() {}
func (p SkillRecoveryPlan) Clone() RecoverablePlan {
	p.inventory = p.inventory.clone()
	p.targets = p.Targets()
	return p
}

func (SkillRecoveryPlan) AuthorityKind() RecoveryAuthorityKind { return RecoveryAuthorityActiveJournal }
func (p SkillRecoveryPlan) HasErrors() bool                    { return p.observation == "" }
func (p SkillRecoveryPlan) OperationID() string                { return p.source.Identity().OperationID() }
func (p SkillRecoveryPlan) OperationDir() string               { return p.source.OperationDir() }
func (p SkillRecoveryPlan) FinalizeOnly() bool                 { return p.finalize }
func (p SkillRecoveryPlan) ObservationFingerprint() string     { return p.observation }
func (p SkillRecoveryPlan) Targets() []SkillRecoveryTarget {
	out := slices.Clone(p.targets)
	for i := range out {
		out[i].Consumers = slices.Clone(out[i].Consumers)
		out[i].Members = slices.Clone(out[i].Members)
	}
	return out
}

func (p SkillRecoveryPlan) SameExecutionAuthority(other RecoverablePlan) bool {
	o, ok := other.(SkillRecoveryPlan)
	return ok && !p.HasErrors() && p.observation == o.observation && p.source.SameSource(o.source) && p.inventory.equal(o.inventory)
}

func SkillActiveRecoveryPlan(plan RecoverablePlan) (SkillRecoveryPlan, bool) {
	skill, ok := plan.(SkillRecoveryPlan)
	return skill, ok
}

func loadSkillRecoveryPlan(ctx context.Context, paths journalpublication.Paths, options PlanLoadOptions, inventory journalinventory.RootInventory) (SkillRecoveryPlan, error) {
	source := inventory.Active()
	if source == nil || !options.TreeBaseline.Empty() {
		return SkillRecoveryPlan{}, fmt.Errorf("skill member recovery requires its active journal, without a supplemental tree baseline")
	}
	prepared := inventory.Decision().State() == retirement.StatePrepared
	authority, err := newRecoverableInventoryAuthority(inventory, prepared)
	if err != nil {
		return SkillRecoveryPlan{}, err
	}
	plan, err := assessSkillRecovery(ctx, paths, options, *source, prepared, "", nil)
	if err != nil {
		return SkillRecoveryPlan{}, err
	}
	plan.inventory = authority
	return plan, nil
}

// assessSkillRecovery binds recorded logical destinations through the current
// resolver and validates all compensations before any effect is attempted.
func assessSkillRecovery(ctx context.Context, paths journalpublication.Paths, options PlanLoadOptions, source journalinventory.ActiveJournal, prepared bool, expected string, compensate func(mutationnamespace.Namespace, *physicalwork.TraversalPhase, []mutationnamespace.Destination, []journalrecord.SkillPlacement, int) error) (plan SkillRecoveryPlan, resultErr error) {
	journal, ok := source.Record().Skill()
	if !ok || options.NativeDocuments == nil || options.NativeDocuments.StateReader == nil || options.NativeDocuments.StateCodec == nil {
		return plan, fmt.Errorf("skill recovery requires a published skill journal and selected state reader")
	}
	qualified, err := source.VerifySelectedPayloads(ctx, options.Filesystem, options.PhysicalPathBudget)
	if err != nil {
		return plan, err
	}
	source = qualified
	snapshot, err := options.NativeDocuments.StateReader(ctx)
	if err != nil {
		return plan, err
	}
	finish, err := journal.StateBoundary(snapshot, options.NativeDocuments.StateCodec, prepared)
	if err != nil {
		return plan, err
	}
	plan = SkillRecoveryPlan{source: source, finalize: finish, prepared: prepared}
	if finish {
		plan.observation = journalrecord.Fingerprint([]byte(source.Identity().JournalAuthorityFingerprint() + "\x00finalize"))
		return plan, nil
	}
	if options.Resolver == nil || options.OwnershipRegistry == nil {
		return plan, fmt.Errorf("skill recovery requires selected destination and ownership observation")
	}
	budget, ok := options.PhysicalPathBudget.(physicalwork.PathWorkBudget)
	if !ok {
		return plan, fmt.Errorf("skill recovery physical work budget is unavailable")
	}
	phase, err := physicalwork.NewTraversalPhase(budget)
	if err != nil {
		return plan, err
	}
	space, err := mutationnamespace.New(func(d output.Destination, _ rootedpath.PhysicalTraversalBudget) (string, error) {
		return options.Resolver(d)
	}, phase)
	if err != nil {
		return plan, err
	}
	defer func() { resultErr = errors.Join(resultErr, space.Close()) }()
	placements := journal.Placements()
	for _, p := range placements {
		if p.Scope != target.ScopeProject {
			continue
		}
		root, err := rootedpath.CaptureRootBounded(paths.ManifestRoot, physicalwork.MaximumPhysicalPathDepth, budget)
		if err != nil {
			return plan, err
		}
		defer func() { resultErr = errors.Join(resultErr, root.Close()) }()
		if err := space.BindProject(root, nil); err != nil {
			return plan, err
		}
		break
	}
	registry, err := options.OwnershipRegistry.LoadForClaimRemovals(ctx, nil, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		return plan, err
	}
	owner, err := journalqualification.ObserveRestorationOwner(paths.StatefilePath, budget)
	if err != nil {
		return plan, err
	}
	bound := make([]mutationnamespace.Destination, 0, len(placements))
	var observed [][]journalrecord.SkillMemberEffect
	for _, p := range placements {
		logical, err := p.LogicalDestination()
		if err != nil {
			return plan, err
		}
		if err := space.Bind(p.Scope, logical); err != nil {
			return plan, err
		}
		destination, err := space.Resolve(p.Scope, logical)
		if err != nil {
			return plan, err
		}
		bound = append(bound, destination)
		undo, listings, err := skillrepair.PrepareRollbackWithWork(ctx, space, destination, options.Filesystem, p)
		plan.listingWork += listings
		if err != nil {
			return plan, err
		}
		observed = append(observed, undo)
		if len(undo) == 0 {
			continue
		}
		claimPath, err := mutation.ObserveDirectoryEntryAuthorityBounded(destination.HostPath(), physicalwork.MaximumPhysicalPathDepth, budget)
		if err != nil {
			return plan, err
		}
		if p.Scope == target.ScopeGlobal {
			exact, ok := claimPath.Exact()
			if !ok {
				return plan, fmt.Errorf("global skill compensation requires an exact registered placement")
			}
			if err := registry.RequireActiveWholePath(owner, exact); err != nil {
				return plan, err
			}
		}
		if exact, ok := claimPath.Exact(); ok {
			err = registry.RequireWriteExclusion(owner, nil, []pathauthority.Exact{exact}, nil, nil)
		} else if missing, ok := claimPath.Provisional(); ok {
			err = registry.RequireWriteExclusion(owner, nil, nil, nil, []pathauthority.Provisional{missing})
		} else {
			return plan, fmt.Errorf("skill recovery cannot qualify path ownership")
		}
		if err != nil {
			return plan, err
		}
		target := SkillRecoveryTarget{Destination: p.Destination, Path: destination.HostPath(), Scope: p.Scope}
		for _, state := range snapshot.ManagedPaths() {
			if state.Scope() == p.Scope && state.Destination() == logical {
				target.Consumers = state.ConsumerTargets()
				break
			}
		}
		for _, e := range undo {
			target.Members = append(target.Members, e.Path)
		}
		plan.targets = append(plan.targets, target)
	}
	data, err := json.Marshal(observed)
	if err != nil {
		return plan, err
	}
	plan.observation = journalrecord.Fingerprint(append([]byte(source.Identity().JournalAuthorityFingerprint()+"\x00rollback\x00"), data...))
	if compensate != nil {
		if plan.observation != expected {
			return plan, mutation.StaleSnapshotError{}
		}
		if err := compensate(space, phase, bound, placements, plan.listingWork); err != nil {
			return plan, err
		}
	}
	return plan, nil
}

func ExecuteSkillRecovery(ctx context.Context, plan SkillRecoveryPlan, paths journalpublication.Paths, options PlanLoadOptions, filesystem mutationfs.RootedStore, validate func(context.Context) error, accept func(context.Context) error) (resultErr error) {
	budget, ok := options.PhysicalPathBudget.(*physicalwork.Budget)
	if !ok || validate == nil || accept == nil || plan.HasErrors() {
		return fmt.Errorf("skill recovery requires its selected authority and physical budget")
	}
	if err := validate(ctx); err != nil {
		return err
	}
	inventory, err := journalinventory.LoadRoot(ctx, paths.RecoveryDir, inventoryOptionsFromPlan(options))
	if err != nil || inventory.Active() == nil {
		return errors.Join(fmt.Errorf("selected skill journal is no longer active"), err)
	}
	freshSource := inventory.Active()
	prepared := inventory.Decision().State() == retirement.StatePrepared
	witness, err := newRecoverableInventoryAuthority(inventory, prepared)
	if err != nil {
		return err
	}
	if !plan.source.SameSource(*freshSource) || plan.prepared != prepared || !plan.inventory.equal(witness) {
		return mutation.StaleSnapshotError{}
	}
	current := plan
	if !current.finalize {
		value, _ := current.source.Record().Skill()
		if err := selectedwork.RequireRemaining(paths.RecoveryDir, current.OperationID(), value, current.listingWork, budget); err != nil {
			return fmt.Errorf("selected rollback cannot fit remaining operation capacity: %w", err)
		}
	}
	retiring, err := PrepareSkillRetirement(ctx, current.source, budget, filesystem, options.NativeDocuments.StateCodec)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, retiring.Close()) }()
	var terminalBudget *physicalwork.Budget
	if !current.finalize {
		_, err := assessSkillRecovery(ctx, paths, options, current.source, current.prepared, current.observation, func(space mutationnamespace.Namespace, phase *physicalwork.TraversalPhase, bound []mutationnamespace.Destination, placements []journalrecord.SkillPlacement, listings int) error {
			value, _ := current.source.Record().Skill()
			host, terminal, err := selectedwork.ReserveUndoContinuation(paths.RecoveryDir, current.OperationID(), value, listings, len(placements), budget)
			if err != nil {
				return fmt.Errorf("reserve selected rollback before effects: %w", err)
			}
			if err := phase.Advance(host, host); err != nil {
				return err
			}
			terminalBudget = terminal
			for i, p := range placements {
				if err := skillrepair.Rollback(ctx, space, bound[i], filesystem, p, current.source); err != nil {
					return err
				}
			}
			return accept(ctx)
		})
		if err != nil {
			return err
		}
	}
	terminalOptions := options
	if terminalBudget != nil {
		terminalOptions.PhysicalPathBudget = terminalBudget
	}
	return retiring.Complete(ctx, func(ctx context.Context) error {
		if err := validate(ctx); err != nil {
			return err
		}
		now, err := assessSkillRecovery(ctx, paths, terminalOptions, current.source, current.prepared, "", nil)
		if err != nil {
			return err
		}
		if now.finalize != current.finalize || len(now.targets) != 0 {
			return fmt.Errorf("skill recovery has not reached its terminal recorded state")
		}
		return nil
	})
}
