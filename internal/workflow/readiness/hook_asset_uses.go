package readiness

import (
	"fmt"
	"os"
	"strings"

	"github.com/isty2e/daem/internal/assurance/durable"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type recordedHookAsset struct {
	subject topology.SubjectID
	root    string
	suffix  string
}

type recordedHookPaths struct {
	byScope map[target.Scope][]recordedHookAsset
	roots   map[string]os.FileInfo
}

func recordedHookAssets(states []durable.ManagedPathState, resolve liveobserve.DestinationResolver) (recordedHookPaths, error) {
	assets := recordedHookPaths{
		byScope: make(map[target.Scope][]recordedHookAsset),
		roots:   make(map[string]os.FileInfo),
	}
	for _, state := range states {
		id, _ := topologyprojection.EntityID(state.Subject())
		if id.Kind() != entity.KindHookAsset {
			continue
		}
		absolute, err := resolve(state.Destination())
		if err != nil {
			return recordedHookPaths{}, err
		}
		suffix := "/" + state.Destination().RelativePath()
		root, ok := strings.CutSuffix(absolute, suffix)
		if !ok {
			return recordedHookPaths{}, fmt.Errorf("resolve recorded HookAsset %q: path does not end at its portable destination", id.Name())
		}
		if root == "" {
			root = "/"
		}
		assets.byScope[state.Scope()] = append(assets.byScope[state.Scope()], recordedHookAsset{
			subject: state.Subject(), root: root, suffix: suffix,
		})
	}
	return assets, nil
}

func (assets recordedHookPaths) directory(path string) os.FileInfo {
	if directory, seen := assets.roots[path]; seen {
		return directory
	}
	directory, _ := os.Stat(path)
	if directory != nil && !directory.IsDir() {
		directory = nil
	}
	assets.roots[path] = directory
	return directory
}

// references correlates a literal occurrence of the known path with its
// root directory. The entry itself need not still exist.
func (assets recordedHookPaths) references(command string, asset recordedHookAsset) bool {
	for offset := 0; offset < len(command); {
		index := strings.Index(command[offset:], asset.suffix)
		if index < 0 {
			break
		}
		suffixStart := offset + index
		offset = suffixStart + len(asset.suffix)
		if offset < len(command) && !hookPathTerminator(command[offset]) {
			continue
		}

		// Use the first directory spelling that resolves. A shorter spelling
		// nested inside a different literal path is not that path's root.
		for start := 0; start <= suffixStart; start++ {
			if command[start] != '/' {
				continue
			}
			root := command[start:suffixStart]
			if root == "" {
				root = "/"
			}
			if root == asset.root {
				return true
			}
			if spelling := assets.directory(root); spelling != nil {
				expected := assets.directory(asset.root)
				if expected != nil && os.SameFile(expected, spelling) {
					return true
				}
				break
			}
		}
	}
	return false
}

func hookPathTerminator(char byte) bool {
	switch char {
	case ' ', '\t', '\r', '\n', '\'', '"', '=', ';', '&', '|', '<', '>', '(', ')', ',', '}', ']', '`':
		return true
	default:
		return false
	}
}

func (assets recordedHookPaths) uses(
	contributions []aggregate.SubjectContribution,
	codecs aggregate.CodecCatalog,
) (reconcile.HookAssetUses, error) {
	if len(assets.byScope) == 0 {
		return nil, nil
	}
	uses := make(reconcile.HookAssetUses)
	for _, candidates := range assets.byScope {
		for _, asset := range candidates {
			uses[asset.subject] = nil
		}
	}
	for _, item := range contributions {
		id, _ := topologyprojection.EntityID(item.SubjectID())
		if id.Kind() != entity.KindHook {
			continue
		}
		contribution := item.Contribution()
		candidates := assets.byScope[contribution.Scope()]
		if len(candidates) == 0 {
			continue
		}
		codec, _ := codecs.Lookup(contribution.CodecContractID())
		reader, ok := codec.(interface {
			RecordedHookCommand(string) (string, error)
		})
		if !ok {
			return nil, fmt.Errorf("Hook codec %q cannot read recorded commands", contribution.CodecContractID())
		}
		command, err := reader.RecordedHookCommand(contribution.CanonicalContribution())
		if err != nil {
			return nil, fmt.Errorf("read managed Hook %q command: %w", id.Name(), err)
		}
		for _, asset := range candidates {
			if assets.references(command, asset) {
				uses[asset.subject] = append(uses[asset.subject], reconcile.HookAssetUse{
					Hook: item.SubjectID(), Target: contribution.Target(),
				})
			}
		}
	}
	return uses, nil
}

func (assets recordedHookPaths) installedUses(
	states []durable.ManagedAggregateState,
	codecs aggregate.CodecCatalog,
) (reconcile.HookAssetUses, error) {
	if len(assets.byScope) == 0 {
		return nil, nil
	}
	var hooks []aggregate.SubjectContribution
	for _, state := range states {
		id, _ := topologyprojection.EntityID(state.Subject())
		if id.Kind() != entity.KindHook {
			continue
		}
		hook, err := aggregate.NewSubjectContribution(state.Subject(), state.Contribution())
		if err != nil {
			return nil, err
		}
		hooks = append(hooks, hook)
	}
	return assets.uses(hooks, codecs)
}
