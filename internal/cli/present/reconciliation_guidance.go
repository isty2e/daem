package clipresent

import (
	"fmt"
	"io"
	"slices"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/reconcile"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// PrintReconciliationGuidance reports whether selected recovery guidance was emitted.
func PrintReconciliationGuidance(output io.Writer, result reconcile.Result, manifestPath string, agentConfigDeclarations []entity.ID) bool {
	native := AgentConfigReconciliationGuidance(result, manifestPath, agentConfigDeclarations)
	for _, guidance := range native {
		fmt.Fprintln(output, guidance.HumanText())
	}
	var drift, unmanaged, wrongKind, pendingPin bool
	for _, decision := range result.Decisions() {
		var reason reconcile.ActionReason
		if managed, ok := decision.ManagedPath(); ok && managed.IsBlocked() {
			if id, retained := blockedRetainedAgentConfigDocument(managed); retained && agentConfigDeclarations != nil && !slices.Contains(agentConfigDeclarations, id) {
				continue
			}
			if managed.RequiresExplicitAdoption() || len(managed.MoveSources()) > 0 {
				continue
			}
			reason = managed.Reason()
		} else if aggregate, ok := decision.Aggregate(); ok && aggregate.IsBlocked() {
			if _, _, native := topologyprojection.AgentConfigKeyIdentity(aggregate.Subject()); native {
				continue
			}
			reason = aggregate.Reason()
		}
		switch reason {
		case reconcile.ReasonDriftedOutput:
			drift = true
		case reconcile.ReasonWrongOutputKind:
			wrongKind = true
		case reconcile.ReasonUnmanagedOutputExists:
			unmanaged = true
		}
	}
	for _, action := range result.Relations() {
		pendingPin = pendingPin || action.ResumesPinTransition()
	}
	for _, action := range result.CarrierAbsences() {
		_, pending := action.Claim().PendingPinTransition()
		pendingPin = pendingPin || pending
	}

	if drift {
		fmt.Fprintln(output, "drift: preserve the local edits before choosing a direction; --manage-existing does not override drift")
		fmt.Fprintln(output, "  to keep an intentional edit at the same destination, align its source or declaration, run lock, then preview apply again")
		fmt.Fprintln(output, "  to discard it, first preserve a copy and independently restore the known managed baseline; daem has no automatic baseline restore")
		fmt.Fprintln(output, "  use daem status --diff with the same selection to compare managed contents against the current lock, including blocked outputs")
	}
	if wrongKind {
		fmt.Fprintln(output, "unexpected output type: move the conflicting entry aside, then preview apply; daem will not follow a substituted link or remove the entry")
	}
	if unmanaged {
		fmt.Fprintln(output, "unmanaged content is preserved: compare the selected destination or config entry with its declaration before changing either")
		fmt.Fprintln(output, "  --manage-existing can adopt an eligible exact match, not overwrite a mismatch; preview it and review any other disclosed effects")
	}
	if pendingPin {
		fmt.Fprintln(output, "pending pin changes: preserve the original pending target in the manifest and lock; inspect scoped settings and conflicting consumers")
		fmt.Fprintln(output, "  retry only after a fresh apply --dry-run with the same selection and new authorization; settings alone do not finish the attempt, and recover cannot roll back Pi")
	}
	if drift || unmanaged || wrongKind || pendingPin || len(native) != 0 {
		fmt.Fprintln(output, "help: https://github.com/isty2e/daem/blob/main/docs/troubleshooting.md")
		return true
	}
	return false
}

// PrintReconciliationFailureGuidance keeps inspection available even when the
// failed command's reconciliation predates a pin reservation or completion.
func PrintReconciliationFailureGuidance(output io.Writer, result reconcile.Result, manifestPath string, agentConfigDeclarations []entity.ID) bool {
	for _, action := range result.Relations() {
		if _, planned := action.PinTransition(); !planned {
			continue
		}
		fmt.Fprintln(output, "pin change outcome: inspect current management and scoped settings before deciding whether to retry; recover cannot roll back Pi")
		fmt.Fprintln(output, "help: https://github.com/isty2e/daem/blob/main/docs/troubleshooting.md")
		return true
	}
	return PrintReconciliationGuidance(output, result, manifestPath, agentConfigDeclarations)
}
