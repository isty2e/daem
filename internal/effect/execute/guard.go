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

// PrepareOrdinaryEffects reports planner refusals before checking execution support.
func PrepareOrdinaryEffects(result reconcile.Result) ([]effectpreparation.ManagedPathEffect, []effectpreparation.AggregateEffect, error) {
	if err := RejectBlockedProjections(result); err != nil {
		return nil, nil, err
	}
	if result.ContainsAgentConfig() {
		return nil, nil, ErrNativeOperationRequired
	}
	paths, err := effectpreparation.ManagedPathEffects(result.ManagedPaths())
	if err != nil {
		return nil, nil, err
	}
	aggregates, err := effectpreparation.AggregateEffects(result.Aggregates())
	if err != nil {
		return nil, nil, err
	}
	return paths, aggregates, nil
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
