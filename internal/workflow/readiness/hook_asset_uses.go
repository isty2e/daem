package readiness

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/assurance/durable"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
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
	byScope  map[target.Scope]map[realization.HookAssetAddress]recordedHookAsset
	roots    map[string]os.FileInfo
	resolve  liveobserve.DestinationResolver
	commands map[topology.SubjectID]string
}

func recordedHookAssets(states []durable.ManagedPathState, resolve liveobserve.DestinationResolver) (recordedHookPaths, error) {
	assets := recordedHookPaths{byScope: make(map[target.Scope]map[realization.HookAssetAddress]recordedHookAsset), roots: make(map[string]os.FileInfo), resolve: resolve, commands: make(map[topology.SubjectID]string)}
	for _, state := range states {
		if !state.IsHookAsset() {
			continue
		}
		if err := assets.add(state.Scope(), realization.HookAssetAddress{Subject: state.Subject(), Destination: state.Destination()}); err != nil {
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

func (assets recordedHookPaths) proposedUses(plan managedAggregatePlanningInputs, codecs aggregate.CodecCatalog, addresses map[topology.SubjectID]realization.HookAssetAddress, before durable.Snapshot) (reconcile.HookAssetUses, map[topology.SubjectID]reconcile.HookProposal, error) {
	uses := make(reconcile.HookAssetUses)
	proposals := make(map[topology.SubjectID]reconcile.HookProposal)
	old := make(map[topology.SubjectID]durable.ManagedAggregateState)
	// The merge identifies one continuing occurrence by its full contribution
	// within this document. A command string alone cannot identify a rename.
	type occurrence struct {
		address   aggregate.ProjectionAddress
		canonical string
	}
	priorOccurrence := make(map[occurrence][]topology.SubjectID)
	present := make(map[topology.SubjectID]bool)
	for _, item := range plan.desired {
		present[item.SubjectID()] = true
	}
	for _, row := range before.ManagedAggregates() {
		old[row.Subject()] = row
		c := row.Contribution()
		if _, hook := aggregate.HookPlacementForCodec(c.CodecContractID()); hook && !present[row.Subject()] {
			key := occurrence{c.Address(), c.CanonicalContribution()}
			priorOccurrence[key] = append(priorOccurrence[key], row.Subject())
		}
	}
items:
	for _, item := range plan.desired {
		subject, c := item.SubjectID(), item.Contribution()
		if _, ok := aggregate.HookPlacementForCodec(c.CodecContractID()); !ok {
			continue
		}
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
		previous, found := old[subject]
		if !found {
			if candidates := priorOccurrence[occurrence{c.Address(), c.CanonicalContribution()}]; len(candidates) == 1 {
				previous, found = old[candidates[0]]
			}
		}
		continuing := found && previous.Contribution().Address() == c.Address() && assets.commands[previous.Subject()] == cmd.command
		prior := previous.HookInputs()
		inputs, err := prior.Settle(cmd.possible, requests, continuing)
		if err != nil {
			return nil, nil, err
		}
		proposals[subject] = reconcile.HookProposal{Inputs: inputs, VerifiedAddition: continuing && prior.Complete() && !prior.Equal(inputs), Requests: requests}
		assets.observe(uses, subject, c, cmd, inputs)
	}
	return uses, proposals, nil
}
