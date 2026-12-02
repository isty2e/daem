package recover

import (
	"context"
	"fmt"
	"path/filepath"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/target"
)

type recordedOrdinaryCodexOutput struct {
	destination output.Destination
	name        string
	path        string
}

// selectOrdinaryCodexRecovery keeps historical literal destinations whenever
// they still name the recorded paths. An explicit locator that already names
// all recorded paths needs no probe of the unused literal default. The usual
// path and root provenance checks must still qualify the selected spelling.
func selectOrdinaryCodexRecovery(ctx context.Context, paths daempaths.Paths, record journalrecord.Loaded, budget rootedpath.PhysicalTraversalBudget) (daempaths.Paths, error) {
	recorded, err := recordedOrdinaryCodexOutputs(ctx, record)
	if err != nil {
		return daempaths.Paths{}, err
	}

	paths = paths.WithCodexHomeOverride("")
	selected := paths.WithLegacyCodexOutputs(false)
	if paths.CodexHomeEnvironment() != "" && explicitlyNamesRecordedCodexOutputs(selected, recorded) {
		return selected, ctx.Err()
	}

	legacy := paths.WithLegacyCodexOutputs(true)
	resolve := destinationResolver(legacy)
	checked := make(map[output.Destination]string)
	for _, entry := range recorded {
		if err := ctx.Err(); err != nil {
			return daempaths.Paths{}, err
		}
		physical, present := checked[entry.destination]
		if !present {
			path, err := resolve.Resolve(entry.destination, budget)
			if err != nil {
				return daempaths.Paths{}, err
			}
			physical, err = mutation.CanonicalDirectoryEntryPathBounded(path, physicalwork.MaximumPhysicalPathDepth, budget)
			if err != nil {
				return daempaths.Paths{}, fmt.Errorf("check historical Codex coordinate %q: %w", path, err)
			}
			checked[entry.destination] = physical
		}
		if physical != entry.path {
			return selected, ctx.Err()
		}
	}
	return legacy, ctx.Err()
}

func recordedOrdinaryCodexOutputs(ctx context.Context, record journalrecord.Loaded) ([]recordedOrdinaryCodexOutput, error) {
	if selected, ok := record.SelectedFile(); ok {
		var recorded []recordedOrdinaryCodexOutput
		for _, placement := range selected.Placements() {
			dest, err := placement.LogicalDestination()
			if err != nil {
				return nil, err
			}
			if coordinate, applies := codexhostpath.ManagedCoordinate(dest); applies && placement.Scope == target.ScopeGlobal {
				recorded = append(recorded, recordedOrdinaryCodexOutput{destination: dest, name: coordinate.RelativePath(), path: placement.HostPath})
			}
		}
		return recorded, ctx.Err()
	}
	if skill, ok := record.Skill(); ok {
		var recorded []recordedOrdinaryCodexOutput
		for _, placement := range skill.Placements() {
			dest, err := placement.LogicalDestination()
			if err != nil {
				return nil, err
			}
			if coordinate, applies := codexhostpath.ManagedCoordinate(dest); applies && placement.Scope == target.ScopeGlobal {
				recorded = append(recorded, recordedOrdinaryCodexOutput{destination: dest, name: coordinate.RelativePath(), path: placement.HostPath})
			}
		}
		return recorded, ctx.Err()
	}
	var entries []journalrecord.PathEntry
	var err error
	if native, ok := record.Native(); ok {
		entries, err = native.RecordedEntries()
	} else if ordinary, ok := record.Ordinary(); ok {
		entries, err = ordinary.RecordedEntries()
	}
	if err != nil {
		return nil, err
	}

	var recorded []recordedOrdinaryCodexOutput
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		scope, destination, err := entry.WriterAddress()
		if err != nil {
			return nil, err
		}
		coordinate, applies := codexhostpath.ManagedCoordinate(destination)
		if scope != target.ScopeGlobal || !applies {
			continue
		}
		path, _, err := entry.GlobalBinding()
		if err != nil {
			return nil, err
		}
		recorded = append(recorded, recordedOrdinaryCodexOutput{destination: destination, name: coordinate.RelativePath(), path: path})
	}
	return recorded, ctx.Err()
}

func explicitlyNamesRecordedCodexOutputs(paths daempaths.Paths, recorded []recordedOrdinaryCodexOutput) bool {
	if len(recorded) == 0 {
		return false
	}
	home, err := codexhostpath.SelectedHome(paths)
	if err != nil || filepath.Clean(home.Locator()) != home.Locator() {
		return false
	}
	for _, entry := range recorded {
		if filepath.Join(home.Locator(), entry.name) != entry.path {
			return false
		}
	}
	return true
}
