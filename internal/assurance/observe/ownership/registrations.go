package ownership

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
)

// ObserveRegistrations uses the entire effective State, including participants
// outside the report. Their routes are comparison evidence only; they do
// not select file contents or expand the scope of approval.
func (r *Result) ObserveRegistrations(ctx context.Context, paths daempaths.Paths, state durable.Snapshot, budget *physicalwork.Budget) error {
	facts := &r.ControlFacts
	history := make(observe.RegistrationHistory)
	for unit := range facts.ExactActiveUnits(r.Owner) {
		history[unit.Footprint()] = nil
	}
	if len(history) == 0 {
		return ctx.Err()
	}

	if budget == nil {
		budget = physicalwork.NewCaptureBudget(nil)
	}
	// Installed hooks retain their original profile even outside the selection.
	paths.ClaudeHookSettings = state.ClaudeHookSettings().Path()
	locator := physicalhostpath.DocumentLocator{Paths: paths}
	locations := make(map[registrationRoute]ownership.PhysicalLocation)

	add := func(record observe.RegistrationRecord, native bool) error {
		unit := record.Unit
		if _, needed := history[unit.Footprint()]; !needed {
			return nil
		}
		record.RequiresBinding = native
		if record.RequiresBinding {
			if binding, ok := r.ApprovalRegistry.registry.DocumentBinding(r.Owner.Key(), unit.Destination()); ok {
				record.Binding = binding.PathAuthority()
			}
		}

		// A selected ordinary document has only an entry check. Reuse its
		// path, but do not mistake the entry for the referent.
		entry, hasEntry := facts.Entries[unit.Document()]
		if !hasEntry {
			record.Current = facts.CheckedPlacement(unit)
		}
		if record.Current == (ownership.Placement{}) && !facts.Unlocated(unit.Document()) {
			route := registrationRoute{
				destination: unit.Destination(), document: unit.Document(),
				native: native, selectedPath: entry.Path,
			}
			location, observed := locations[route]
			var err error
			if !observed {
				location, err = route.observe(&locator, budget)
				if err != nil {
					return err
				}
				locations[route] = location
			}
			if location != nil {
				record.Current, err = ownership.NewPlacement(location, unit.Footprint())
				if err != nil {
					return err
				}
			}
		}
		history[unit.Footprint()] = append(history[unit.Footprint()], record)
		return nil
	}
	for _, row := range state.ManagedPaths() {
		if err := ctx.Err(); err != nil {
			return err
		}
		native := aggregate.IsAgentConfigDocumentSubject(row.Subject())
		if row.Scope() != target.ScopeGlobal && !native {
			continue
		}
		unit := observe.PathUnit(row.Destination())
		consumers := row.ConsumerTargets()
		if native {
			if len(consumers) != 1 {
				return fmt.Errorf("recorded configuration must identify one target")
			}
			alias, err := aggregate.NewDocumentAddress(consumers[0], row.Scope(), row.Destination())
			if err != nil {
				return err
			}
			unit = observe.DocumentUnit(alias, output.WholePathFootprint())
		}
		if err := add(observe.RegistrationRecord{Unit: unit, Subject: row.Subject(), Consumers: consumers}, native); err != nil {
			return err
		}
	}
	for _, row := range state.ManagedAggregates() {
		if err := ctx.Err(); err != nil {
			return err
		}
		contribution := row.Contribution()
		key := contribution.Address()
		_, native := aggregate.AgentConfigSyntaxForCodec(contribution.CodecContractID())
		if key.Document().Scope() != target.ScopeGlobal && !native {
			continue
		}
		unit := observe.DocumentUnit(key.Document(), key.Footprint())
		if err := add(observe.RegistrationRecord{Unit: unit, Subject: row.Subject()}, native); err != nil {
			return err
		}
	}
	facts.Registrations = history
	return ctx.Err()
}

// A path installation occupies its directory entry. Every document role,
// including a standalone hook or MCP server, competes at the file it reaches.
type registrationRoute struct {
	destination  output.Destination
	document     aggregate.DocumentAddress
	native       bool
	selectedPath string
}

func (route registrationRoute) observe(locator *physicalhostpath.DocumentLocator, budget *physicalwork.Budget) (ownership.PhysicalLocation, error) {
	allocation := &physicalhostpath.DocumentBudget{Budget: budget}
	path := route.selectedPath
	var err error
	if route.native {
		path, err = locator.NativePath(route.document)
	} else if path == "" {
		path, err = physicalhostpath.NewResolver(locator.Paths).Resolve(route.destination, allocation)
	}
	var current mutation.DirectoryEntryAuthorityObservation
	if err == nil {
		const depth = physicalwork.MaximumPhysicalPathDepth
		if route.document != (aggregate.DocumentAddress{}) {
			_, current, err = mutation.ObserveFutureReferentAuthorityBounded(path, depth, allocation)
		} else {
			current, err = mutation.ObserveDirectoryEntryAuthorityBounded(path, depth, allocation)
		}
	}
	if err != nil || allocation.Refusal != nil {
		// Local failures leave the location unknown. Exhaustion stops the operation.
		return nil, allocation.Refusal
	}
	return current, nil
}
