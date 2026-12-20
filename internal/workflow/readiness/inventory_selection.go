package readiness

import (
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// InventoryDocuments identifies native reads and the ordinary uses that
// might alias them. An empty selection requires no native observation.
type InventoryDocuments struct {
	Native   []aggregate.DocumentAddress
	Ordinary []aggregate.ManagedContribution
}

type inventoryPaths struct {
	whole  map[topology.SubjectID]lock.LockedSubjectContract
	native map[aggregate.DocumentAddress]struct{}
}

func (paths inventoryPaths) include(contribution aggregate.ManagedContribution, documents *InventoryDocuments) {
	if _, native := aggregate.AgentConfigSyntaxForCodec(contribution.CodecContractID()); native {
		paths.native[contribution.Address().Document()] = struct{}{}
	} else {
		documents.Ordinary = append(documents.Ordinary, contribution)
	}
}

func (input OutputInventoryInput) selectInventoryPaths(plan *outputInventoryPlanInput) (inventoryPaths, error) {
	contracts, err := lockrefine.ExpectedManagedPaths(input.Environment, input.Lockfile.Locked)
	if err != nil {
		return inventoryPaths{}, err
	}
	plan.expectations, err = pathExpectationsFromContracts(contracts)
	if err != nil {
		return inventoryPaths{}, err
	}

	paths := inventoryPaths{
		whole:  make(map[topology.SubjectID]lock.LockedSubjectContract),
		native: make(map[aggregate.DocumentAddress]struct{}),
	}
	for _, contract := range contracts {
		if !aggregate.IsAgentConfigDocumentSubject(contract.SubjectID()) {
			continue
		}
		spec, _ := contract.Realization()
		file, _ := spec.ManagedPathProjection()
		if !input.Selection.IncludesAny(file.ConsumerTargets()) {
			continue
		}
		address, err := aggregate.NewDocumentAddress(file.ConsumerTargets()[0], file.Scope(), file.Destination())
		if err != nil {
			return inventoryPaths{}, err
		}
		paths.whole[contract.SubjectID()] = contract
		paths.native[address] = struct{}{}
	}

	plan.managedInputs, err = buildManagedPathPlanningInputs(input.Lockfile, plan.currentState.ManagedPaths(), input.Selection, plan.installedHookUses, &paths)
	if err != nil {
		return inventoryPaths{}, err
	}
	plan.managedInputs.inventoryWhole = slices.Collect(maps.Keys(paths.native))
	for index, request := range plan.managedInputs.requests {
		if !aggregate.IsAgentConfigDocumentSubject(request.Subject) {
			continue
		}
		owner := plan.managedInputs.ownership[index]
		if len(owner.ConsumerTargets) != 1 {
			return inventoryPaths{}, fmt.Errorf("native whole history requires one canonical consumer")
		}
		address, err := aggregate.NewDocumentAddress(owner.ConsumerTargets[0], owner.Scope, request.Destination)
		if err != nil {
			return inventoryPaths{}, err
		}
		paths.native[address] = struct{}{}
	}
	return paths, nil
}

// A declaration identifies the source of frozen keys, not the keys themselves.
// Do not transfer a lock's keys across a placement or ownership change.
func (input OutputInventoryInput) inventoryKeys() ([]lock.LockedSubjectContract, error) {
	active := make(map[entity.ID]configuration.Placement)
	for _, config := range input.Environment.ManagedAgentConfigs() {
		if !input.Selection.Includes(config.Target()) {
			continue
		}
		source, found := input.Lockfile.Locked.ExactSupplySubject(config.ID())
		if !found {
			continue
		}
		frozen, ok := source.AgentConfigPlacement()
		if !ok || !frozen.UsesKeyOwnership() {
			continue
		}
		current, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{
			Target: config.Target(), Scope: config.Scope(), Path: config.Path(), Ownership: config.Ownership(), Syntax: config.Syntax(),
		})
		if err != nil {
			return nil, err
		}
		if current.UsesKeyOwnership() && current.Document() == frozen.Document() {
			active[config.ID()] = current
		}
	}

	var keys []lock.LockedSubjectContract
	for _, contract := range input.Lockfile.Locked.Subjects() {
		placement, ok := active[contract.EntityID()]
		if !ok {
			continue
		}
		id, key, native := topologyprojection.AgentConfigKeyIdentity(contract.SubjectID())
		if native && !input.Environment.Unmanaged().ExcludesKey(id, placement.Scope(), placement.Target(), key) {
			keys = append(keys, contract)
		}
	}
	return keys, nil
}

func (input OutputInventoryInput) selectInventoryAggregates(paths inventoryPaths, plan *outputInventoryPlanInput) (InventoryDocuments, error) {
	uses, err := lowerManagedAggregates(input.Resolver, input.Environment, input.Lockfile.Locked, plan.currentState, input.Selection,
		input.HookContributionEncoder, input.MCPContributionEncoder, reconcile.SelectedProjections{})
	if err != nil {
		return InventoryDocuments{}, err
	}

	keys, err := input.inventoryKeys()
	if err != nil {
		return InventoryDocuments{}, err
	}
	values, err := aggregateContributionsFromContracts(keys)
	if err != nil {
		return InventoryDocuments{}, err
	}
	uses.desired = slices.DeleteFunc(uses.desired, func(item aggregate.SubjectContribution) bool {
		return !input.Selection.Includes(item.Contribution().Target())
	})
	uses.desired = append(uses.desired, values...)
	uses.states = slices.DeleteFunc(uses.states, func(row durable.ManagedAggregateState) bool {
		return !input.Selection.Includes(row.Contribution().Target())
	})

	supply := make(map[topology.SubjectID]setting.InventorySupply)
	for _, key := range keys {
		supply[key.SubjectID()] = setting.InventorySupplied
	}
	for _, wanted := range uses.expected {
		if actual, ok := input.Lockfile.Locked.Subject(wanted.SubjectID()); ok && actual.Equal(wanted) {
			supply[wanted.SubjectID()] = setting.InventorySupplied
		}
	}
	for _, constraint := range uses.hookAssetConstraints {
		supply[constraint.Subject()] = setting.InventoryUnexpanded
	}

	plan.inventory, err = projection.NewAggregateInventory(uses.desired, uses.states, supply)
	if err != nil {
		return InventoryDocuments{}, err
	}
	plan.aggregateInputs = uses

	var documents InventoryDocuments
	for _, item := range uses.desired {
		paths.include(item.Contribution(), &documents)
	}
	for _, row := range uses.states {
		paths.include(row.Contribution(), &documents)
	}
	documents.Native = slices.Collect(maps.Keys(paths.native))
	if len(documents.Native) == 0 {
		return InventoryDocuments{}, nil
	}

	// Extension placements can alias a native document without being
	// inventory requests for individual settings.
	extensions := make(map[entity.ID]bool)
	for _, extension := range input.Environment.ManagedExtensions() {
		extensions[extension.ID()] = true
	}
	if len(extensions) == 0 {
		return documents, nil
	}
	for _, contract := range input.Lockfile.Locked.Subjects() {
		if !extensions[contract.EntityID()] {
			continue
		}
		item, present, err := contract.ManagedAggregateContribution()
		if err != nil {
			return InventoryDocuments{}, err
		}
		if present && input.Selection.Includes(item.Contribution().Target()) {
			documents.Ordinary = append(documents.Ordinary, item.Contribution())
		}
	}
	return documents, nil
}
