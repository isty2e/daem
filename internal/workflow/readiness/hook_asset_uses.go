package readiness

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/reconcile/build/setting"

	"github.com/isty2e/daem/internal/assurance/durable"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/hook"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

type recordedHookAsset struct {
	realization.HookAssetAddress
	root, suffix string
}

type recordedHookPaths struct {
	prepared map[realization.HookAssetAddress]bool
	byScope  map[target.Scope]map[realization.HookAssetAddress]recordedHookAsset
	roots    map[string]os.FileInfo
	resolve  liveobserve.DestinationResolver
	commands map[topology.SubjectID]string
}

func recordedHookAssets(states []durable.ManagedPathState, resolve liveobserve.DestinationResolver) (recordedHookPaths, error) {
	assets := recordedHookPaths{prepared: make(map[realization.HookAssetAddress]bool), byScope: make(map[target.Scope]map[realization.HookAssetAddress]recordedHookAsset), roots: make(map[string]os.FileInfo), resolve: resolve, commands: make(map[topology.SubjectID]string)}
	for _, state := range states {
		if !state.IsHookAsset() {
			continue
		}
		key := realization.HookAssetAddress{Subject: state.Subject(), Destination: state.Destination()}
		work, _ := state.HookAssetWork()
		assets.prepared[key] = len(work.Prepared()) != 0
		if err := assets.add(state.Scope(), key); err != nil {
			return recordedHookPaths{}, err
		}
	}
	return assets, nil
}

func (assets recordedHookPaths) add(scope target.Scope, key realization.HookAssetAddress) error {
	if _, ok := assets.byScope[scope][key]; ok {
		return nil
	}
	absolute, err := assets.resolve(key.Destination)
	if err != nil {
		return err
	}
	suffix := "/" + key.Destination.RelativePath()
	root, ok := strings.CutSuffix(absolute, suffix)
	if !ok {
		return fmt.Errorf("resolve HookAsset %q: path does not end at its portable destination", key.Subject)
	}
	if root == "" {
		root = "/"
	}
	if assets.byScope[scope] == nil {
		assets.byScope[scope] = make(map[realization.HookAssetAddress]recordedHookAsset)
	}
	assets.byScope[scope][key] = recordedHookAsset{key, root, suffix}
	return nil
}

func (assets recordedHookPaths) includeRequests(locked lock.LockedSection) (map[topology.SubjectID]realization.HookAssetAddress, error) {
	requests := make(map[topology.SubjectID]realization.HookAssetAddress)
	for _, c := range locked.Subjects() {
		if c.EntityID().Kind() != entity.KindHookAsset {
			continue
		}
		spec, ok := c.Realization()
		if !ok {
			continue
		}
		path, ok := spec.ManagedPathProjection()
		if !ok {
			continue
		}
		address := realization.HookAssetAddress{Subject: c.SubjectID(), Destination: path.Destination()}
		if err := assets.add(path.Scope(), address); err != nil {
			return nil, err
		}
		requests[address.Subject] = address
	}
	return requests, nil
}

func (assets recordedHookPaths) directory(path string) os.FileInfo {
	if dir, ok := assets.roots[path]; ok {
		return dir
	}
	dir, _ := os.Stat(path)
	if dir != nil && !dir.IsDir() {
		dir = nil
	}
	assets.roots[path] = dir
	return dir
}

// Compare the scope roots; the script itself may no longer exist.
func (assets recordedHookPaths) reference(asset recordedHookAsset, paths, opaque []string) (reconcile.HookEvidence, []string) {
	var matches []string
	answer := reconcile.HookNo
	for _, path := range paths {
		root, whole := strings.CutSuffix(path, asset.suffix)
		if !whole {
			continue
		}
		if root == "" {
			root = "/"
		}
		if root == asset.root {
			return reconcile.HookYes, nil
		}
		actual, expected := assets.directory(root), assets.directory(asset.root)
		if actual != nil && expected != nil && os.SameFile(actual, expected) {
			return reconcile.HookYes, nil
		}
		matches = append(matches, path)
		if actual == nil || expected == nil {
			answer = reconcile.HookUnknown
		}
	}
	if slices.ContainsFunc(opaque, func(text string) bool { return strings.Contains(text, asset.suffix) }) {
		answer = reconcile.HookUnknown
	}
	return answer, matches
}

type hookCommandReader interface {
	RecordedHookCommand(string) (string, error)
	RecordedHookOperands(string) ([]string, []string, error)
}

type hookCommand struct {
	command       string
	paths, opaque []string
	possible      []realization.HookAssetAddress
}

func readHookCommand(c aggregate.ManagedContribution, codecs aggregate.CodecCatalog) (hookCommand, error) {
	codec, _ := codecs.Lookup(c.CodecContractID())
	reader, ok := codec.(hookCommandReader)
	if !ok {
		return hookCommand{}, fmt.Errorf("hook codec %q cannot read script evidence", c.CodecContractID())
	}
	text, err := reader.RecordedHookCommand(c.CanonicalContribution())
	if err != nil {
		return hookCommand{}, err
	}
	paths, opaque, err := reader.RecordedHookOperands(c.CanonicalContribution())
	return hookCommand{text, paths, opaque, profile.PossibleHookInputs(text, c.Scope())}, err
}

func (assets recordedHookPaths) observe(uses reconcile.HookAssetUses, subject topology.SubjectID, c aggregate.ManagedContribution, cmd hookCommand, inputs durable.HookInputs) {
	for key, asset := range assets.byScope[c.Scope()] {
		sub := reconcile.HookNo
		if inputs.Contains(key) {
			sub = reconcile.HookYes
		} else if !inputs.Complete() && slices.Contains(cmd.possible, key) {
			sub = reconcile.HookUnknown
		}
		ref, paths := assets.reference(asset, cmd.paths, cmd.opaque)
		if ref == reconcile.HookNo && sub == reconcile.HookNo && len(paths) == 0 {
			continue
		}
		uses[key.Subject] = append(uses[key.Subject], reconcile.HookAssetUse{
			Hook: subject, Target: c.Target(), Destination: key.Destination,
			HookRelationship: reconcile.HookRelationship{Substitution: sub, Reference: ref},
			UnmatchedPaths:   paths,
		})
	}
}

func (assets recordedHookPaths) installedUses(states []durable.ManagedAggregateState, codecs aggregate.CodecCatalog) (reconcile.HookAssetUses, error) {
	uses := make(reconcile.HookAssetUses)
	for _, group := range assets.byScope {
		for addr := range group {
			uses[addr.Subject] = nil
		}
	}
	for _, row := range states {
		for _, address := range row.HookInputs().Substitutions() {
			if err := assets.add(row.Contribution().Scope(), address); err != nil {
				return nil, err
			}
		}
	}
	for _, row := range states {
		c := row.Contribution()
		if _, ok := aggregate.HookPlacementForCodec(c.CodecContractID()); !ok {
			continue
		}
		cmd, err := readHookCommand(c, codecs)
		if err != nil {
			return nil, fmt.Errorf("read managed hook %q: %w", row.Subject(), err)
		}
		assets.commands[row.Subject()] = cmd.command
		assets.observe(uses, row.Subject(), c, cmd, row.HookInputs())
	}
	return uses, nil
}

func (assets recordedHookPaths) proposedUses(plan managedAggregatePlanningInputs, codecs aggregate.CodecCatalog, addresses map[topology.SubjectID]realization.HookAssetAddress, selected reconcile.SelectedProjections) (reconcile.HookAssetUses, setting.HookProposals, error) {
	uses := make(reconcile.HookAssetUses)
	proposals := make(setting.HookProposals)
	history := make(map[topology.SubjectID]durable.HookInputs)
	var previous, desired []aggregate.SubjectContribution
	for _, row := range plan.states {
		c := row.Contribution()
		if _, hook := aggregate.HookPlacementForCodec(c.CodecContractID()); !hook || !selected.Includes(row.Subject()) {
			continue
		}
		item, err := aggregate.NewSubjectContribution(row.Subject(), c)
		if err != nil {
			return nil, nil, err
		}
		history[row.Subject()] = row.HookInputs()
		previous = append(previous, item)
	}

	for _, item := range plan.desired {
		if _, hook := aggregate.HookPlacementForCodec(item.Contribution().CodecContractID()); hook && selected.Includes(item.SubjectID()) {
			desired = append(desired, item)
		}
	}
	predecessors := commandhook.HandlerPredecessors(previous, desired)

items:
	for _, item := range desired {
		subject, c := item.SubjectID(), item.Contribution()
		cmd, err := readHookCommand(c, codecs)
		if err != nil {
			return nil, nil, err
		}
		var requests []realization.HookAssetAddress
		for _, asset := range plan.hooks.AssetSubjectsOf(subject) {
			// A blocked or unselected request can still have an unexpanded contribution.
			if _, resolved := plan.resolvedAssets[asset]; !resolved {
				continue items
			}
			if address, ok := addresses[asset]; ok && !slices.Contains(requests, address) {
				requests = append(requests, address)
			}
		}

		predecessor, found := predecessors[subject]
		continuing := found && assets.commands[predecessor] == cmd.command
		prior := history[predecessor]
		inputs, err := prior.Settle(cmd.possible, requests, continuing)
		if err != nil {
			return nil, nil, err
		}
		pending := slices.ContainsFunc(requests, func(a realization.HookAssetAddress) bool {
			prepared, installed := assets.prepared[a]
			return !installed || prepared
		})
		proposals[subject] = setting.HookProposal{Inputs: inputs, VerifiedAddition: continuing && prior.Complete() && !prior.Equal(inputs), PendingAsset: pending}
		assets.observe(uses, subject, c, cmd, inputs)
	}
	return uses, proposals, nil
}
