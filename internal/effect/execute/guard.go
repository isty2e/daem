package execute

import (
	"fmt"

	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
)

// ErrNativeOperationRequired marks work the ordinary Apply pipeline cannot execute.
var ErrNativeOperationRequired = effectpreparation.ErrNativeOperationRequired

// RequireOrdinarySnapshot rejects a persistence payload the ordinary pipeline
// cannot cover, even if the caller supplied an empty plan.
func RequireOrdinarySnapshot(before durable.Snapshot) error {
	if before.ContainsAgentConfig() {
		return ErrNativeOperationRequired
	}
	return nil
}

func rejectUnsupportedNativeInput(input ApplyInput) error {
	if err := RequireOrdinarySnapshot(input.CurrentState); err != nil {
		return err
	}
	if len(input.NativeNarrowings) != 0 {
		return ErrNativeOperationRequired
	}
	for _, effect := range input.ManagedPathEffects {
		if aggregate.IsAgentConfigDocumentSubject(effect.Subject()) {
			return ErrNativeOperationRequired
		}
	}
	for _, effect := range input.AggregateEffects {
		if _, native := aggregate.AgentConfigSyntaxForCodec(effect.CodecContractID()); native {
			return ErrNativeOperationRequired
		}
	}
	return nil
}

// RejectUnsupportedActions rejects planner errors and action shapes execution cannot commit.
func RejectUnsupportedActions(planResult reconcile.Result) error {
	if err := RejectBlockedProjections(planResult); err != nil {
		return err
	}

	return RejectUnsupportedExecutableActions(planResult)
}

// RejectBlockedProjections reports the first path or document refusal without preparing effects.
func RejectBlockedProjections(planResult reconcile.Result) error {
	for _, decision := range planResult.ManagedPaths() {
		if !decision.IsBlocked() {
			continue
		}
		if decision.Detail() != "" {
			return fmt.Errorf("plan contains error action for %q: %s: %s", decision.Destination(), decision.Reason(), decision.Detail())
		}
		return fmt.Errorf("plan contains error action for %q: %s", decision.Destination(), decision.Reason())
	}
	for _, decision := range planResult.Aggregates() {
		if !decision.IsBlocked() {
			continue
		}
		if decision.Detail() != "" {
			return fmt.Errorf("plan contains aggregate error for %q: %s: %s", decision.DocumentAddress().AggregateRoot(), decision.Reason(), decision.Detail())
		}
		return fmt.Errorf("plan contains aggregate error for %q: %s", decision.DocumentAddress().AggregateRoot(), decision.Reason())
	}

	return nil
}

// RejectUnsupportedExecutableActions rejects work outside the ordinary execution contract.
func RejectUnsupportedExecutableActions(planResult reconcile.Result) error {
	if planResult.ContainsAgentConfig() {
		return ErrNativeOperationRequired
	}

	managedPaths := planResult.ManagedPaths()
	executableManagedPaths := make([]reconcile.ManagedPathDecision, 0, len(managedPaths))
	for _, decision := range managedPaths {
		if decision.IsBlocked() || decision.IsNoOp() {
			continue
		}
		executableManagedPaths = append(executableManagedPaths, decision)
	}
	if _, err := effectpreparation.ManagedPathEffects(executableManagedPaths); err != nil {
		return err
	}
	aggregates := planResult.Aggregates()
	executableAggregates := make([]reconcile.AggregateDecision, 0, len(aggregates))
	for _, decision := range aggregates {
		if decision.IsBlocked() || decision.IsNoOp() {
			continue
		}
		executableAggregates = append(executableAggregates, decision)
	}
	if _, err := effectpreparation.AggregateEffects(executableAggregates); err != nil {
		return err
	}
	return nil
}
