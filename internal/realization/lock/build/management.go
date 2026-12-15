package build

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/hookasset"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
)

// PolicyLock binds the original recipes and the exact prior expansion. No
// installed output or local ownership record participates in this match.
type PolicyLock struct {
	before   desired.Environment
	expanded desired.Environment
	prior    lock.File
	options  Options
}

// MatchPolicyLock qualifies the entire input before any rows can be dropped.
// Rebuilding just the derived relations also catches stale order and provider
// choices without reading the sources of surviving recipes.
func MatchPolicyLock(ctx context.Context, before desired.Environment, prior lock.File, options Options) (PolicyLock, error) {
	if prior.Version != lock.CurrentVersion {
		return PolicyLock{}, fmt.Errorf("policy edits require current discovery evidence; run daem lock")
	}
	docs, err := nativeDocumentInputs(ctx, before)
	if err != nil {
		return PolicyLock{}, err
	}
	hooks, err := lowerManagedHooks(before)
	if err != nil {
		return PolicyLock{}, err
	}
	expanded, err := matchSourceRecipes(before, prior, docs, hooks.topology)
	if err != nil {
		return PolicyLock{}, err
	}
	base := PolicyLock{before: before, expanded: expanded, prior: prior, options: options}
	current, err := base.assemble(before, hooks, nil, nil)
	if err != nil {
		return PolicyLock{}, err
	}
	if lock.BuildDelta(prior, current).HasChanges() {
		return PolicyLock{}, fmt.Errorf("locked relations differ from the recipes; run daem lock")
	}
	if err := ctx.Err(); err != nil {
		return PolicyLock{}, err
	}
	return base, nil
}

// Recipes includes active and inactive members at the recorded listing.
func (base PolicyLock) Recipes() desired.Environment { return base.expanded }

func editFamily(selected desired.UnmanagedSet) (entity.ID, bool, error) {
	units := selected.Units()
	if len(units) == 0 {
		return entity.ID{}, false, fmt.Errorf("empty management selection")
	}
	id := units[0].Resource()
	key := !units[0].Key().IsRoot()
	for _, unit := range units[1:] {
		isKey := !unit.Key().IsRoot()
		if unit.Resource().Kind() != id.Kind() || isKey != key || key && unit.Resource() != id {
			return entity.ID{}, false, fmt.Errorf("select one resource kind or keys of one configuration")
		}
	}
	return id, key, nil
}

// Contract never acquires sources. A nil snapshot means the exclusion is
// valid but would require a new choice, so the prior lock must be retained.
func (base PolicyLock) Contract(ctx context.Context, selected desired.UnmanagedSet) (*lock.File, error) {
	id, key, err := editFamily(selected)
	if err != nil {
		return nil, err
	}

	var next lock.File
	switch {
	case realization.HasDirectPathUses(id):
		next, err = ContractPathLock(base.before, base.prior, selected)
	case key:
		next, err = ContractKeyLock(base.before, base.prior, selected)
	default:
		next, err = base.contractRelations(ctx, selected)
	}
	if err != nil {
		return nil, err
	}
	if id.Kind() == entity.KindExtension {
		// Dropping a provider may make a different provider eligible for
		// a surviving binding. Only removal and order restriction are safe.
		for _, row := range next.Locked.Subjects() {
			if prior, ok := base.prior.Locked.Subject(row.SubjectID()); !ok || !prior.Equal(row) {
				return nil, nil
			}
		}
	}
	return &next, nil
}

func (base PolicyLock) contractRelations(ctx context.Context, selected desired.UnmanagedSet) (lock.File, error) {
	policy, err := desired.NewUnmanagedSet(append(base.before.Unmanaged().Units(), selected.Units()...))
	if err != nil {
		return lock.File{}, err
	}
	after, err := base.before.WithUnmanaged(policy)
	if err != nil {
		return lock.File{}, err
	}
	hooks, err := lowerManagedHooks(after)
	if err != nil {
		return lock.File{}, err
	}
	if err := ctx.Err(); err != nil {
		return lock.File{}, err
	}
	return base.assemble(after, hooks, nil, nil)
}

// Restore acquires only the selected returning inputs. Already active sources
// are checked by the family-specific restoration rules, never by a full relock.
func (base PolicyLock) Restore(ctx context.Context, selected desired.UnmanagedSet, resolver acquisition.Resolver, limits configdocument.Limits) (lock.File, error) {
	id, key, err := editFamily(selected)
	if err != nil {
		return lock.File{}, err
	}
	if realization.HasDirectPathUses(id) {
		return RestorePathLock(ctx, base.before, base.prior, selected, resolver, base.options)
	}
	if key {
		return RestoreKeyLock(ctx, base.before, base.prior, selected, resolver, base.options, limits)
	}
	policy, err := base.before.Unmanaged().Lift(selected, base.before.RecipeUnits())
	if err != nil {
		return lock.File{}, err
	}
	after, err := base.before.WithUnmanaged(policy)
	if err != nil {
		return lock.File{}, err
	}
	hooks, err := lowerManagedHooks(after)
	if err != nil {
		return lock.File{}, err
	}
	docs, err := nativeDocumentInputs(ctx, after)
	if err != nil {
		return lock.File{}, err
	}
	retained := func(id entity.ID) bool {
		_, ok := base.prior.Locked.ExactSupplySubject(id)
		return ok
	}
	assets := slices.DeleteFunc(slices.Clone(hooks.assets), func(asset hookasset.HookAsset) bool { return retained(asset.ID()) })
	docs = slices.DeleteFunc(docs, func(doc nativeDocumentInput) bool { return retained(doc.config.ID()) })
	if len(docs)+len(assets) == 0 {
		return base.assemble(after, hooks, nil, nil)
	}
	resolver, err = resolutionSession(resolver)
	if err != nil {
		return lock.File{}, err
	}
	options := base.options
	options.Discovery = &DiscoveryRequest{Previous: &base.prior}
	results, err := resolveConcreteSources(ctx, nil, assets, nil, docs, resolver, options)
	if err != nil {
		return lock.File{}, err
	}
	inputs, err := newHookAssetLockAssemblyInputs(assets, results.hookAssets)
	if err != nil {
		return lock.File{}, err
	}
	lockedAssets, err := lockResolvedHookAssets(ctx, inputs, options)
	if err != nil {
		return lock.File{}, err
	}
	lockedDocs, err := lockResolvedNativeDocuments(ctx, docs, results.documents, limits, options)
	if err != nil {
		return lock.File{}, err
	}
	return base.assemble(after, hooks, lockedDocs, lockedAssets)
}

func (base PolicyLock) assemble(env desired.Environment, hooks managedHooks, rows, assets []lock.LockedSubjectContract) (lock.File, error) {
	keep := make(map[entity.ID]bool)
	for _, asset := range hooks.assets {
		keep[asset.ID()] = true
	}
	for _, config := range env.AgentConfigs() {
		keep[config.ID()] = !env.Unmanaged().ExcludesResource(config.ID(), config.Scope(), config.Target())
	}

	section := base.prior.Locked
	for _, row := range section.Subjects() {
		id := row.EntityID()
		switch id.Kind() {
		case entity.KindSkill, entity.KindInstructions:
			rows = append(rows, row)
		case entity.KindAgentConfig:
			if keep[id] {
				rows = append(rows, row)
			}
		case entity.KindHookAsset:
			if _, exact := row.ExactSupply(); exact && keep[id] {
				assets = append(assets, row)
			}
		}
	}
	return assembleSnapshot(env, hooks, rows, assets, section.InactiveSkills(), section.SkillListings(), base.options)
}
