package clipresent

import (
	"fmt"
	"io"
	"slices"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// PrintReconciliationGuidance reports whether selected recovery guidance was emitted.
func PrintReconciliationGuidance(output io.Writer, result reconcile.Result, manifestPath string, agentConfigDeclarations []entity.ID) bool {
	native := AgentConfigReconciliationGuidance(result, manifestPath, agentConfigDeclarations)
	selected := selectedOutputPreviews(result, manifestPath)
	for _, guidance := range append(native, selected...) {
		fmt.Fprintln(output, guidance.HumanText())
	}
	var drift, unmanaged, wrongKind, pendingPin bool
	for _, decision := range result.Decisions() {
		var reason reconcile.ActionReason
		if managed, ok := decision.ManagedPath(); ok && managed.IsBlocked() {
			if id, retained := blockedRetainedAgentConfigDocument(managed); retained && agentConfigDeclarations != nil && !slices.Contains(agentConfigDeclarations, id) {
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
		fmt.Fprintln(output, "  to discard a managed edit, review a named replacement against the current lock; a recorded baseline hash is not a backup")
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
	if drift || unmanaged || wrongKind || pendingPin || len(native)+len(selected) != 0 {
		fmt.Fprintln(output, "help: https://github.com/isty2e/daem/blob/main/docs/troubleshooting.md")
		return true
	}
	return false
}

func selectedOutputPreviews(result reconcile.Result, manifest string) []Guidance {
	var guidance []Guidance
	add := func(id entity.ID, t target.Target) {
		kind := ResourceKindName(id.Kind())
		if id.Kind() == entity.KindHookAsset {
			kind = "hook-asset"
		}
		guidance = append(guidance, resourcePreviewGuidance("replace", kind, id, manifest, "to preview restoring just this managed output", "--target", string(t)))
	}
	relevant := func(reason reconcile.ActionReason) bool {
		return reason == reconcile.ReasonDriftedOutput || reason == reconcile.ReasonMissingOutput
	}
	for _, row := range result.ManagedPaths() {
		old, recorded := row.PreviousState()
		id, ok := topologyprojection.EntityID(row.Subject())
		targets := row.ConsumerTargets()
		if !relevant(row.Reason()) || !recorded || !ok || old.Destination() != row.Destination() || old.Scope() != row.Scope() || row.DesiredHash() == "" || len(targets) == 0 {
			continue
		}
		switch id.Kind() {
		case entity.KindInstructions, entity.KindSkill, entity.KindHookAsset:
			add(id, targets[0])
		}
	}
	for _, doc := range result.Aggregates() {
		for _, p := range doc.Projections() {
			desired, ok := p.Desired()
			if !ok {
				continue
			}
			entries := desired.Contributions()
			for _, row := range p.SubjectDecisions() {
				_, recorded := row.PreviousContribution()
				if !recorded || !relevant(row.Reason()) || !slices.ContainsFunc(entries, func(entry aggregate.SubjectContribution) bool { return entry.SubjectID() == row.Subject() }) {
					continue
				}
				if name, ok := topologymcp.ServerID(row.Subject()); ok {
					if id, err := entity.New(entity.KindMCPServer, name); err == nil {
						add(id, row.Target())
					}
				} else if id, ok := topologyprojection.EntityID(row.Subject()); ok && id.Kind() == entity.KindHook {
					add(id, row.Target())
				}
			}
		}
	}
	return guidance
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
