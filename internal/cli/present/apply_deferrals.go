package clipresent

import (
	"fmt"
	"io"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
)

type deferredOutputJSON struct {
	planJSONPathParticipation
	Subject     *planJSONSubject  `json:"subject"`
	Resource    *planJSONResource `json:"resource,omitempty"`
	ResourceID  string            `json:"resource_id,omitempty"`
	Target      string            `json:"target,omitempty"`
	Targets     []string          `json:"targets,omitempty"`
	Scope       string            `json:"scope"`
	Destination string            `json:"destination"`
	KeyPath     []string          `json:"key_path,omitempty"`
	Reason      string            `json:"reason"`
	Late        bool              `json:"late,omitempty"`
}

func projectDeferredOutputs(values []applyworkflow.DeferredOutput, settings durable.ClaudeHookSettings) ([]deferredOutputJSON, error) {
	rows := make([]deferredOutputJSON, 0, len(values))
	for _, value := range values {
		output, err := planJSONActionForDecision(value.Decision, settings)
		if err != nil {
			return nil, err
		}
		reason := output.Reason
		if value.Dependent {
			reason = "depends_on_conflict"
		}
		if path, managed := value.Decision.ManagedPath(); managed {
			output.Targets = targetStrings(path.PlacementConsumers())
		}
		rows = append(rows, deferredOutputJSON{
			planJSONPathParticipation: output.planJSONPathParticipation,
			Subject:                   output.Subject, Resource: output.Resource, ResourceID: output.ResourceID,
			Target: output.Target, Targets: output.Targets, Scope: output.Scope,
			Destination: output.Destination, KeyPath: output.KeyPath, Reason: reason, Late: value.Late,
		})
	}
	return rows, nil
}

func PrintApplyDeferrals(output io.Writer, heading string, values []applyworkflow.DeferredOutput) {
	if len(values) == 0 {
		return
	}
	fmt.Fprintf(output, "%s: %d\n", heading, len(values))
	for _, value := range values {
		reason := func(reason reconcile.ActionReason) string {
			if value.Dependent {
				return "depends on a deferred output"
			}
			return actionReasonLabel(reason)
		}
		if path, ok := value.Decision.ManagedPath(); ok {
			_, name := projectionIdentityLabel(path.Subject())
			description := reason(path.Reason())
			if !value.Dependent {
				description = managedPathBlockReason(path)
			}
			location := changeLocation(managedPathRowTargets(path), path.Scope())
			destinations := path.Destination().String()
			if previous, ok := path.PreviousState(); ok && previous.Destination() != path.Destination() {
				destinations = previous.Destination().String() + " -> " + destinations
			}
			printChangeRow(output, "  Leave", name, location+"; "+destinations+"; "+description)
			fmt.Fprint(output, managedParticipation(path))
			continue
		}
		item, _ := value.Decision.Aggregate()
		_, name := projectionIdentityLabel(item.Subject())
		printChangeRow(output, "  Leave", name, changeLocation([]target.Target{item.Target()}, item.Scope())+"; "+reason(item.Reason()))
		printNativeKeyLocation(output, item)
	}
}

func retainedApplyDecisions(decisions []reconcile.Decision, deferred []applyworkflow.DeferredOutput) []reconcile.Decision {
	if len(deferred) == 0 {
		return decisions
	}
	excluded := make(map[topology.SubjectID]struct{}, len(deferred))
	for _, row := range deferred {
		excluded[row.Decision.Subject()] = struct{}{}
	}
	return slices.DeleteFunc(decisions, func(decision reconcile.Decision) bool {
		_, skip := excluded[decision.Subject()]
		return skip
	})
}
