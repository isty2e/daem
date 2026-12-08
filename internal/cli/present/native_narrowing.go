package clipresent

import (
	"fmt"
	"io"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

type nativeNarrowingActionJSON struct {
	Name            string `json:"name"`
	Target          string `json:"target"`
	Scope           string `json:"scope"`
	Destination     string `json:"destination"`
	DesiredKeyCount int    `json:"desired_key_count"`
	ValuesOmitted   bool   `json:"values_omitted"`
}

func nativeNarrowingJSONActions(actions []reconcile.NativeNarrowingAction) []nativeNarrowingActionJSON {
	var rows []nativeNarrowingActionJSON
	for _, action := range actions {
		placement, _ := action.SourceContract().AgentConfigPlacement()
		rows = append(rows, nativeNarrowingActionJSON{
			Name: action.SourceContract().EntityID().Name(), Target: string(placement.Target()), Scope: string(placement.Scope()),
			Destination: placement.Destination().String(), DesiredKeyCount: len(action.DesiredContributions()), ValuesOmitted: true,
		})
	}
	return rows
}

func printNativeNarrowingActions(output io.Writer, actions []reconcile.NativeNarrowingAction, options HumanOptions) {
	if len(actions) == 0 {
		return
	}
	fmt.Fprintf(output, "configuration ownership transitions: %s\n", CountLabel(len(actions), "transition", "transitions"))
	for _, row := range nativeNarrowingJSONActions(actions) {
		if options.Verbose {
			fmt.Fprintf(output, "  agent-config=%s target=%s scope=%s\n", Quote(row.Name), Escape(row.Target), Escape(row.Scope))
			fmt.Fprintf(output, "    %s: document -> keys (managed keys=%d; values omitted)\n", Quote(row.Destination), row.DesiredKeyCount)
			continue
		}
		printTargetLocation(output, ResourceReference(entity.KindAgentConfig, row.Name), target.Target(row.Target), target.Scope(row.Scope))
		fmt.Fprintf(output, "    ownership: document -> keys (managed keys=%d; values omitted)\n", row.DesiredKeyCount)
		fmt.Fprintf(output, "    destination: %s\n", Quote(row.Destination))
	}
}
