package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	mcphost "github.com/isty2e/daem/internal/assurance/observe/mcp/effective/host"
	"github.com/isty2e/daem/internal/hostsurface/catalog"
	"github.com/isty2e/daem/internal/output"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
)

func (input managedAggregatePlanningInputs) checkSeparation(ctx context.Context, paths daempaths.Paths, resolver liveobserve.DestinationResolver, targets reconcile.SelectedTargets, selected reconcile.SelectedProjections, control setting.Control, inspect bool) error {
	configured := physicalhostpath.NewResolver(paths).ForBudget(nil)
	entries := make(map[output.Destination]observe.RoleEntry)
	for doc, entry := range control.Physical.Facts.Entries {
		entries[doc.AggregateRoot()] = entry
	}
	entry := func(role aggregate.MCPPlacement) observe.RoleEntry {
		destination := role.ConfigPath()
		if e, ok := entries[destination]; ok {
			return e
		}
		e := mcphost.ObserveEntry(configured.Resolve(destination))
		entries[destination] = e
		return e
	}
	checked := make(map[aggregate.DocumentAddress]setting.Finding)
	check := func(subject topology.SubjectID, contribution aggregate.ManagedContribution) error {
		document := contribution.Address().Document()
		if !targets.Contains(document.Target()) || !selected.Includes(subject) {
			return nil
		}
		view, ok := catalog.Product().LookupMCPBySubject(subject)
		if !ok {
			return nil
		}
		peer, required := view.SeparationPeer()
		if !required {
			return nil
		}
		finding, seen := checked[document]
		if !seen {
			route, attempted := control.Physical.Facts.Entries[document]
			selectedPath := route.Path
			if !attempted {
				var err error
				selectedPath, err = resolver(document.AggregateRoot())
				if err != nil {
					return err
				}
			}
			own, other := entry(view.Placement()), entry(peer)
			if err := ctx.Err(); err != nil {
				return err
			}
			configuredPath, err := configured.Resolve(view.Placement().ConfigPath())
			if err != nil {
				own = observe.RoleEntry{}
			} else {
				own.Path = configuredPath
			}
			finding = setting.CheckSeparation(selectedPath, own, other)
			checked[document] = finding
		}
		if finding.Reason != "" {
			if !inspect {
				return fmt.Errorf("%s MCP: %s", document.Target(), finding.Detail)
			}
			control.Placements.Refuse(subject, document, finding)
		}
		return nil
	}
	for _, desired := range input.desired {
		if err := check(desired.SubjectID(), desired.Contribution()); err != nil {
			return err
		}
	}
	for _, state := range input.states {
		if err := check(state.Subject(), state.Contribution()); err != nil {
			return err
		}
	}
	return nil
}
