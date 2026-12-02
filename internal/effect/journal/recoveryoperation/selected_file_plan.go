package recoveryoperation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/execute/filerepair"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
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
)

type SelectedFileRecoveryPlan struct {
	source      journalinventory.ActiveJournal
	inventory   recoverableInventoryAuthority
	finalize    bool
	prepared    bool
	targets     []SelectedRecoveryTarget
	observation string
}

func (SelectedFileRecoveryPlan) recoverablePlan() {}
func (SelectedFileRecoveryPlan) AuthorityKind() RecoveryAuthorityKind {
	return RecoveryAuthorityActiveJournal
}

func (p SelectedFileRecoveryPlan) Clone() RecoverablePlan {
	p.inventory = p.inventory.clone()
	p.targets = p.Targets()
	return p
}
func (p SelectedFileRecoveryPlan) HasErrors() bool                { return p.observation == "" }
func (p SelectedFileRecoveryPlan) OperationID() string            { return p.source.Identity().OperationID() }
func (p SelectedFileRecoveryPlan) OperationDir() string           { return p.source.OperationDir() }
func (p SelectedFileRecoveryPlan) FinalizeOnly() bool             { return p.finalize }
func (p SelectedFileRecoveryPlan) ObservationFingerprint() string { return p.observation }
func (p SelectedFileRecoveryPlan) Targets() []SelectedRecoveryTarget {
	out := slices.Clone(p.targets)
	for i := range out {
		out[i].Consumers = slices.Clone(out[i].Consumers)
	}
	return out
}

func (p SelectedFileRecoveryPlan) SameExecutionAuthority(other RecoverablePlan) bool {
	o, ok := other.(SelectedFileRecoveryPlan)
	return ok && !p.HasErrors() && p.observation == o.observation && p.source.SameSource(o.source) && p.inventory.equal(o.inventory)
}

func SelectedFileActiveRecoveryPlan(plan RecoverablePlan) (SelectedFileRecoveryPlan, bool) {
	selected, ok := plan.(SelectedFileRecoveryPlan)
	return selected, ok
}

func loadSelectedFileRecoveryPlan(ctx context.Context, paths journalpublication.Paths, options PlanLoadOptions, inventory journalinventory.RootInventory) (SelectedFileRecoveryPlan, error) {
	active := inventory.Active()
	if active == nil || !options.TreeBaseline.Empty() {
		return SelectedFileRecoveryPlan{}, fmt.Errorf("selected file recovery requires its active journal without a tree baseline")
	}
	prepared := inventory.Decision().State() == retirement.StatePrepared
	authority, err := newRecoverableInventoryAuthority(inventory, prepared)
	if err != nil {
		return SelectedFileRecoveryPlan{}, err
	}
	plan, err := assessSelectedFileRecovery(ctx, paths, options, *active, prepared, "", nil)
	if err != nil {
		return SelectedFileRecoveryPlan{}, err
	}
	plan.inventory = authority
	return plan, nil
}

func assessSelectedFileRecovery(ctx context.Context, paths journalpublication.Paths, options PlanLoadOptions, active journalinventory.ActiveJournal, prepared bool, expected string, compensate func(mutationnamespace.Namespace, *physicalwork.TraversalPhase, []mutationnamespace.Destination, []journalrecord.SelectedFilePlacement, int) error) (plan SelectedFileRecoveryPlan, resultErr error) {
	journal, ok := active.Record().SelectedFile()
	if !ok || options.NativeDocuments == nil || options.NativeDocuments.StateReader == nil || options.NativeDocuments.StateCodec == nil {
		return plan, fmt.Errorf("selected file recovery requires its published record and canonical state reader")
	}
	qualified, err := active.VerifySelectedPayloads(ctx, options.Filesystem, options.PhysicalPathBudget)
	if err != nil {
		return plan, err
	}
	active = qualified
	state, err := options.NativeDocuments.StateReader(ctx)
	if err != nil {
		return plan, err
	}
	finish, err := journal.StateBoundary(state, options.NativeDocuments.StateCodec, prepared)
	if err != nil {
		return plan, err
	}
	plan = SelectedFileRecoveryPlan{source: active, finalize: finish, prepared: prepared}
	if finish {
		plan.observation = journalrecord.Fingerprint([]byte(active.Identity().JournalAuthorityFingerprint() + "\x00finalize"))
		return plan, nil
	}
	if options.Resolver == nil || options.OwnershipRegistry == nil {
		return plan, fmt.Errorf("selected file recovery requires destination and claim observation")
	}
	budget := options.PhysicalPathBudget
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
	placements := slices.DeleteFunc(journal.Placements(), func(p journalrecord.SelectedFilePlacement) bool { return p.Before == p.After })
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
	observed := make([]filerepair.RollbackEvidence, 0, len(placements))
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
		evidence, err := filerepair.PrepareRollback(ctx, space, destination, options.Filesystem, p)
		if err != nil {
			return plan, err
		}
		observed = append(observed, evidence)
		if !evidence.Needed {
			continue
		}
		path, err := mutation.ObserveDirectoryEntryAuthorityBounded(destination.HostPath(), physicalwork.MaximumPhysicalPathDepth, budget)
		if err != nil {
			return plan, err
		}
		exact, ok := path.Exact()
		if !ok {
			return plan, fmt.Errorf("selected file compensation requires an exact current path namespace")
		}
		if p.Scope == target.ScopeGlobal {
			if err := registry.RequireActiveWholePath(owner, exact); err != nil {
				return plan, err
			}
		}
		if err := registry.RequireWriteExclusion(owner, nil, []pathauthority.Exact{exact}, nil, nil); err != nil {
			return plan, err
		}
		plan.targets = append(plan.targets, SelectedRecoveryTarget{Destination: p.Destination, Path: p.HostPath, Scope: p.Scope, Consumers: p.Consumers})
	}
	data, err := json.Marshal(observed)
	if err != nil {
		return plan, err
	}
	plan.observation = journalrecord.Fingerprint(append([]byte(active.Identity().JournalAuthorityFingerprint()+"\x00rollback\x00"), data...))
	if compensate != nil {
		if plan.observation != expected {
			return plan, mutation.StaleSnapshotError{}
		}
		if err := compensate(space, phase, bound, placements, 0); err != nil {
			return plan, err
		}
	}
	return plan, nil
}

func ExecuteSelectedFileRecovery(ctx context.Context, plan SelectedFileRecoveryPlan, paths journalpublication.Paths, options PlanLoadOptions, filesystem mutationfs.RootedStore, validate, accept func(context.Context) error) (resultErr error) {
	budget, ok := options.PhysicalPathBudget.(*physicalwork.Budget)
	if !ok || validate == nil || accept == nil || plan.HasErrors() {
		return fmt.Errorf("selected file recovery requires its selected authority and physical budget")
	}
	if err := validate(ctx); err != nil {
		return err
	}
	inventory, err := journalinventory.LoadRoot(ctx, paths.RecoveryDir, inventoryOptionsFromPlan(options))
	if err != nil || inventory.Active() == nil {
		return errors.Join(fmt.Errorf("selected file journal is no longer active"), err)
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
		value, _ := current.source.Record().SelectedFile()
		if err := selectedwork.RequireRemaining(paths.RecoveryDir, current.OperationID(), value, 0, budget); err != nil {
			return fmt.Errorf("selected rollback cannot fit remaining operation capacity: %w", err)
		}
	}
	retiring, err := PrepareSelectedFileRetirement(ctx, current.source, budget, filesystem, options.NativeDocuments.StateCodec)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, retiring.Close()) }()
	var terminalBudget *physicalwork.Budget
	if !current.finalize {
		_, err := assessSelectedFileRecovery(ctx, paths, options, current.source, current.prepared, current.observation, func(space mutationnamespace.Namespace, phase *physicalwork.TraversalPhase, bound []mutationnamespace.Destination, placements []journalrecord.SelectedFilePlacement, listings int) error {
			value, _ := current.source.Record().SelectedFile()
			host, terminal, err := selectedwork.ReserveUndoContinuation(paths.RecoveryDir, current.OperationID(), value, listings, len(placements), budget)
			if err != nil {
				return fmt.Errorf("reserve selected rollback before effects: %w", err)
			}
			if err := phase.Advance(host, host); err != nil {
				return err
			}
			terminalBudget = terminal
			for i, p := range placements {
				if err := filerepair.Rollback(ctx, space, bound[i], filesystem, p, current.source); err != nil {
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
		now, err := assessSelectedFileRecovery(ctx, paths, terminalOptions, current.source, current.prepared, "", nil)
		if err != nil {
			return err
		}
		if now.finalize != current.finalize || len(now.targets) != 0 {
			return fmt.Errorf("selected file recovery has not reached its recorded terminal state")
		}
		return nil
	})
}
