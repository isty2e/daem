package preparation

import (
	"fmt"
	"os"
	"slices"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

// Admit only through ManagedPathEffects. Embedding the decision privately keeps
// its immutable facts without letting callers promote an arbitrary decision.
type admittedPath = reconcile.ManagedPathDecision

// ManagedPathEffect is a decision admitted for execution.
type ManagedPathEffect struct{ admittedPath }

// ManagedPathEffects drops no-ops and rejects the entire batch on any refusal.
func ManagedPathEffects(decisions []reconcile.ManagedPathDecision) ([]ManagedPathEffect, error) {
	effects := make([]ManagedPathEffect, 0, len(decisions))
	for index, decision := range decisions {
		if decision.IsNoOp() {
			continue
		}
		if err := CheckManagedPathEffect(decision); err != nil {
			return nil, fmt.Errorf("managed path effect[%d]: %w", index, err)
		}
		effects = append(effects, ManagedPathEffect{decision})
	}
	return effects, nil
}

// CheckManagedPathEffect checks execution requirements beyond reconciliation.
// Preview can check an executable decision without preparing a second work list.
func CheckManagedPathEffect(d reconcile.ManagedPathDecision) error {
	if d.IsBlocked() {
		return fmt.Errorf("managed path decision for %q is blocked: %s: %s", d.Destination(), d.Reason(), d.Detail())
	}
	if d.Kind() == "" || d.IsNoOp() {
		return fmt.Errorf("managed path decision %q is not executable", d.Kind())
	}
	if mode := d.PlacementMode(); mode != "" && mode != realization.PathProjectionCopy {
		if d.ContentKind() == realization.PathProjectionDirectory {
			return fmt.Errorf("managed path %s for %q uses unsupported placement mode %q", d.Kind(), d.Destination(), mode)
		}
		return fmt.Errorf("apply %s mode for %q is not implemented", mode, d.Destination())
	}

	switch d.ContentKind() {
	case realization.PathProjectionDirectory:
		if d.PermissionPolicy() != realization.PathPermissionsNone || d.DesiredFileMode() != 0 || d.LiveFileMode() != 0 {
			return fmt.Errorf("managed directory effect must not carry file modes")
		}
	case realization.PathProjectionFile:
		writes := d.Kind() == reconcile.ManagedPathCreate || d.Kind() == reconcile.ManagedPathReplace
		mode := d.DesiredFileMode()
		switch d.PermissionPolicy() {
		case realization.PathPermissionsExecutableClass:
			if writes && mode != 0o600 && mode != 0o700 {
				return fmt.Errorf("executable-class managed file write requires a canonical publish mode")
			}
		case realization.PathPermissionsExact:
			if writes && mode != mode.Perm() {
				return fmt.Errorf("exact managed file write mode must contain permission bits only")
			}
		default:
			return fmt.Errorf("managed file permission policy %q is unsupported", d.PermissionPolicy())
		}
	default:
		return fmt.Errorf("content kind %q is not implemented", d.ContentKind())
	}

	previous, recorded := d.PreviousState()
	consumers := d.ConsumerTargets()
	switch d.Kind() {
	case reconcile.ManagedPathRetireAbsent:
		return nil
	case reconcile.ManagedPathRemove, reconcile.ManagedPathHandoff:
		if !recorded || d.LiveHash() == "" {
			return fmt.Errorf("remove effect requires previous managed state and fresh live hash")
		}
		if previous.Scope() != d.Scope() || previous.Destination() != d.Destination() {
			return fmt.Errorf("departure does not match previous installation or its deletion authority")
		}
		if len(consumers) != 0 {
			return fmt.Errorf("remove effect must not retain consumers")
		}
		if err := d.LiveHash().ValidateManaged(); err != nil {
			return fmt.Errorf("remove effect live hash: %w", err)
		}
		if d.LiveHash() != d.PreviousLiveHash() {
			return fmt.Errorf("remove effect live hash does not match previous managed state")
		}
		return nil
	}
	script, scripted := d.Script()
	if scripted && script.WithdrawalOnly {
		if d.Kind() != reconcile.ManagedPathRecord || !recorded || !previous.IsHookAsset() || previous.Destination() != d.Destination() ||
			len(script.Withdrawn) == 0 || len(script.Accepted) != 0 || script.FileWork != nil {
			return fmt.Errorf("invalid script withdrawal")
		}
		return nil
	}
	if len(consumers) == 0 {
		return fmt.Errorf("effect requires at least one consumer target")
	}
	if !slices.IsSorted(consumers) {
		return fmt.Errorf("consumer targets must be sorted and duplicate-free")
	}
	if err := d.DesiredHash().ValidateManaged(); err != nil {
		return fmt.Errorf("desired hash: %w", err)
	}
	switch d.Kind() {
	case reconcile.ManagedPathCreate:
		return nil
	case reconcile.ManagedPathReplace:
		if !recorded {
			return fmt.Errorf("replace effect requires previous managed state")
		}
		if d.LiveHash() != "" {
			if err := d.LiveHash().ValidateManaged(); err != nil {
				return fmt.Errorf("replace effect live hash: %w", err)
			}
		} else if previous.Scope() == d.Scope() && previous.Destination() == d.Destination() {
			return fmt.Errorf("in-place replace effect requires fresh live hash")
		}
		if d.RetiresAbsentPrevious() && !scripted && !aggregate.IsAgentConfigDocumentSubject(d.Subject()) {
			return fmt.Errorf("a move from an absent path requires a script or dedicated agent configuration and an absent destination")
		}
	case reconcile.ManagedPathRecord:
		if d.LiveHash() == "" {
			return fmt.Errorf("record effect requires fresh live hash")
		}
		if err := d.LiveHash().ValidateManaged(); err != nil {
			return fmt.Errorf("record effect live hash: %w", err)
		}
		if d.LiveHash() != d.DesiredHash() && !(recorded && d.PreviousMembers().Known() && d.PreviousLiveHash() == d.LiveHash()) {
			return fmt.Errorf("record effect live hash does not match desired hash")
		}
	default:
		return fmt.Errorf("unsupported managed path effect %q", d.Kind())
	}
	return nil
}

// Validate rejects an uninitialized effect at execution boundaries.
func (effect ManagedPathEffect) Validate() error {
	if effect.Kind() == "" {
		return fmt.Errorf("uninitialized managed path effect")
	}
	return nil
}

func (effect ManagedPathEffect) DropsManagedState() bool {
	switch effect.Kind() {
	case reconcile.ManagedPathHandoff, reconcile.ManagedPathRemove, reconcile.ManagedPathRetireAbsent:
		return true
	}
	return false
}

func (effect ManagedPathEffect) WithdrawsScriptWork() bool {
	script, ok := effect.Script()
	return ok && script.WithdrawalOnly
}

func (effect ManagedPathEffect) BindingConsumers() []target.Target {
	if script, ok := effect.Script(); ok {
		return script.Hosts
	}
	return effect.PlacementConsumers()
}

func (effect ManagedPathEffect) PreviousPhysicalTargets() []target.Target {
	if script, ok := effect.Script(); ok {
		return script.PreviousHosts
	}
	previous, _ := effect.PreviousState()
	return previous.ConsumerTargets()
}

// StateFileMode retains the declared creation mode for exact-policy records.
func (effect ManagedPathEffect) StateFileMode() os.FileMode {
	if effect.PermissionPolicy() != realization.PathPermissionsExact {
		return 0
	}
	return effect.DesiredFileMode().Perm()
}

// RequiresPayload reports whether execution must materialize exact Supply
// bytes for this effect.
func (effect ManagedPathEffect) RequiresPayload() bool {
	return effect.Kind() == reconcile.ManagedPathCreate || effect.Kind() == reconcile.ManagedPathReplace
}

// ManagedPathJournalMutations projects a batch in journal order.
func ManagedPathJournalMutations(effects []ManagedPathEffect) ([]journalrecord.ManagedPathMutation, error) {
	mutations := make([]journalrecord.ManagedPathMutation, 0, len(effects))
	for index, effect := range effects {
		var err error
		mutations, err = effect.AppendJournalMutations(mutations)
		if err != nil {
			return nil, fmt.Errorf("managed path effect[%d]: %w", index, err)
		}
	}
	return mutations, nil
}

// AppendJournalMutations skips script-only withdrawals and emits both endpoints
// of a relocation, with creation before departure.
func (effect ManagedPathEffect) AppendJournalMutations(mutations []journalrecord.ManagedPathMutation) ([]journalrecord.ManagedPathMutation, error) {
	if effect.RetiresAbsentPrevious() && aggregate.IsAgentConfigDocumentSubject(effect.Subject()) {
		return nil, ErrNativeOperationRequired
	}
	previous, hasPrevious := effect.PreviousState()
	script, scripted := effect.Script()
	if scripted && script.WithdrawalOnly {
		return mutations, nil
	}
	var prior *durable.ManagedPathState
	if hasPrevious {
		prior = &previous
	}
	var mutation journalrecord.ManagedPathMutation
	var err error
	switch effect.Kind() {
	case reconcile.ManagedPathCreate:
		mutation, err = effect.createMutation(prior)
	case reconcile.ManagedPathReplace:
		if previous.Scope() != effect.Scope() || previous.Destination() != effect.Destination() {
			create, createErr := effect.createMutation(nil)
			if createErr != nil {
				return nil, fmt.Errorf("relocation creation: %w", createErr)
			}
			var departure journalrecord.ManagedPathMutation
			if effect.RetiresAbsentPrevious() {
				departure, err = journalrecord.NewManagedPathAbsentRetirement(previous)
			} else {
				departure, err = journalrecord.NewManagedPathDeparture(previous, effect.PreviousLiveHash())
			}
			if err != nil {
				return nil, fmt.Errorf("relocation departure: %w", err)
			}
			if scripted {
				create, err = create.WithHookHosts(script.Hosts)
				if err != nil {
					return nil, err
				}
				departure, err = departure.WithHookHosts(script.PreviousHosts)
				if err != nil {
					return nil, err
				}
			}
			return append(mutations, create, departure), nil
		}
		expectedMode := effect.DesiredFileMode()
		if effect.ContentKind() == realization.PathProjectionFile && effect.DesiredHash().IsInstalled() {
			expectedMode = effect.LiveFileMode()
		}
		mutation, err = journalrecord.NewManagedPathReplaceMutation(
			effect.Subject(), effect.ConsumerTargets(), effect.Scope(), effect.Destination(),
			effect.DesiredHash(), effect.LiveHash(), effect.ContentKind(), expectedMode, previous,
		)
	case reconcile.ManagedPathRemove, reconcile.ManagedPathHandoff:
		mutation, err = journalrecord.NewManagedPathDeparture(previous, effect.LiveHash())
	case reconcile.ManagedPathRetireAbsent:
		if aggregate.IsAgentConfigDocumentSubject(effect.Subject()) {
			return nil, fmt.Errorf("absent native document retirement requires native publication")
		}
		mutation, err = journalrecord.NewManagedPathAbsentRetirement(previous)
	case reconcile.ManagedPathRecord:
		expectedMode := effect.DesiredFileMode()
		if effect.ContentKind() == realization.PathProjectionFile && !aggregate.IsAgentConfigDocumentSubject(effect.Subject()) {
			expectedMode = effect.LiveFileMode()
		}
		mutation, err = journalrecord.NewManagedPathRecordMutation(
			effect.Subject(), effect.ConsumerTargets(), effect.Scope(), effect.Destination(),
			effect.DesiredHash(), effect.LiveHash(), effect.ContentKind(), expectedMode,
			prior,
		)
	default:
		return nil, fmt.Errorf("invalid kind %q", effect.Kind())
	}
	if err != nil {
		return nil, fmt.Errorf("journal mutation: %w", err)
	}
	if scripted {
		mutation, err = mutation.WithHookHosts(script.Hosts)
		if err != nil {
			return nil, err
		}
	}
	return append(mutations, mutation), nil
}

// AbsentRelocationCreation projects only the new endpoint of a native move.
// The enclosing native operation still has to capture the old absence.
func (effect ManagedPathEffect) AbsentRelocationCreation() (journalrecord.ManagedPathMutation, error) {
	if !effect.RetiresAbsentPrevious() {
		return journalrecord.ManagedPathMutation{}, fmt.Errorf("managed path effect does not retire an absent previous endpoint")
	}
	if err := effect.Validate(); err != nil {
		return journalrecord.ManagedPathMutation{}, err
	}
	return effect.createMutation(nil)
}

func (effect ManagedPathEffect) createMutation(previous *durable.ManagedPathState) (journalrecord.ManagedPathMutation, error) {
	return journalrecord.NewManagedPathCreateMutation(
		effect.Subject(), effect.ConsumerTargets(), effect.Scope(), effect.Destination(),
		effect.DesiredHash(), effect.ContentKind(), effect.DesiredFileMode(), previous,
	)
}
