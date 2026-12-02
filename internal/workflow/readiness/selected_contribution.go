package readiness

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/desired/entity"
	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// SelectedContribution supplies one qualified installed row and its locked
// successor. Peers are recorded Hook identities, never desired or host guesses.
// It is not a patch or authority to modify the observed document.
type SelectedContribution struct {
	Before, After durable.ManagedAggregateState
	Peers         []aggregate.ManagedContribution
	Assets        []ReferencedHookAsset
	Companion     string
}

type ReferencedHookAsset struct {
	Name, State string
}

// SelectedContributionAddresses derives the containing documents without host
// reads, asset resolution or provider probes. Their physical routes are still
// subject to qualification against retained observation.
func SelectedContributionAddresses(input Input) ([]aggregate.DocumentAddress, error) {
	if input.PersistenceEpoch == nil {
		return nil, fmt.Errorf("selected contribution requires an installed state observation")
	}
	before, err := input.PersistenceEpoch.Snapshot()
	if err != nil {
		return nil, err
	}
	var facts managedAggregatePlanningInputs
	switch s := input.NativeReplacement.(type) {
	case topologyprojection.HookReplacementSelection:
		facts, _, err = selectedHookFacts(input, s, false)
	case topologyprojection.MCPReplacementSelection:
		facts, err = selectedMCPFacts(input, s)
	default:
		return nil, fmt.Errorf("selection does not name a direct Hook or MCP contribution")
	}
	if err != nil {
		return nil, err
	}
	if _, err := selectedInstalledRows(input, before, facts); err != nil {
		return nil, err
	}
	addresses := make([]aggregate.DocumentAddress, 0, len(facts.desired))
	for _, desired := range facts.desired {
		address := desired.Contribution().Address().Document()
		if !slices.Contains(addresses, address) {
			addresses = append(addresses, address)
		}
	}
	slices.SortFunc(addresses, journaldocument.CompareAliases)
	return addresses, nil
}

func selectedInstalledRows(input Input, before durable.Snapshot, facts managedAggregatePlanningInputs) (map[topology.SubjectID]durable.ManagedAggregateState, error) {
	declaration := input.NativeReplacement.Declaration()
	wanted := make(map[topology.SubjectID]aggregate.ProjectionContract, len(facts.desired))
	for _, item := range facts.desired {
		wanted[item.SubjectID()] = item.Contribution().Contract()
	}
	rows := make(map[topology.SubjectID]durable.ManagedAggregateState, len(wanted))
	for _, state := range before.ManagedAggregates() {
		c := state.Contribution()
		contract, selected := wanted[state.Subject()]
		if selected {
			if _, duplicate := rows[state.Subject()]; duplicate || !contract.Equal(c.Contract()) {
				return nil, fmt.Errorf("selected contribution cannot move its installed placement or change its codec")
			}
			rows[state.Subject()] = state
			continue
		}
		if input.Selection.Includes(c.Target()) && selectedDeclarationOwnsSubject(declaration, state.Subject()) {
			return nil, fmt.Errorf("selected contribution cannot retire an installed placement")
		}
	}
	if len(rows) != len(wanted) {
		return nil, fmt.Errorf("selected contribution is not installed at every selected placement")
	}
	return rows, nil
}

func selectedDeclarationOwnsSubject(declaration entity.ID, subject topology.SubjectID) bool {
	if declaration.Kind() == entity.KindMCPServer {
		name, ok := topologymcp.ServerID(subject)
		return ok && name == declaration.Name()
	}
	id, ok := topologyprojection.EntityID(subject)
	return ok && id == declaration
}

func qualifySelectedContributions(ctx context.Context, input Input, before durable.Snapshot, facts managedAggregatePlanningInputs) ([]SelectedContribution, []observe.OwnershipObservation, error) {
	if input.Native == nil {
		return nil, nil, fmt.Errorf("selected contributions require their retained document observation")
	}
	if err := input.Native.validatePersistenceEpoch(ctx, input.PersistenceEpoch, before); err != nil {
		return nil, nil, err
	}
	if err := requireNativeAggregatePermissions(facts.desired, input.Native.Documents); err != nil {
		return nil, nil, err
	}
	rows, err := selectedInstalledRows(input, before, facts)
	if err != nil {
		return nil, nil, err
	}
	batch := input.Native.Documents.Evidence()
	claims, err := batch.Ownership(ctx)
	if err != nil {
		return nil, nil, err
	}
	byAddress := make(map[aggregate.DocumentAddress]journalnamespace.DocumentNamespace)
	for _, namespace := range batch.Namespaces() {
		for _, address := range namespace.Addresses() {
			if _, duplicate := byAddress[address]; duplicate {
				return nil, nil, fmt.Errorf("selected document has multiple physical observations")
			}
			byAddress[address] = namespace
		}
	}
	used := make(map[pathauthority.Exact]struct{}, len(rows))
	var result []SelectedContribution
	var observations []observe.OwnershipObservation
	for _, item := range facts.desired {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		c := item.Contribution()
		address := c.Address().Document()
		namespace, ok := byAddress[address]
		if !ok {
			return nil, nil, fmt.Errorf("selected contribution has no qualified document observation")
		}
		physical, ok := namespace.Observation().Exact()
		if !ok {
			return nil, nil, fmt.Errorf("selected contribution has no exact installed document placement")
		}
		for earlier := range used {
			if physical.MayOverlap(earlier) {
				return nil, nil, fmt.Errorf("selected contributions overlap in one physical document")
			}
		}
		used[physical] = struct{}{}
		if err := namespace.RequireCompletePhysicalRules(); err != nil {
			return nil, nil, err
		}
		if err := input.Native.Registry.RequireWritable(physical); err != nil {
			return nil, nil, err
		}
		aliases := namespace.Addresses()
		for _, alias := range aliases {
			if binding, ok := input.Native.Registry.DocumentBinding(input.Native.Owner.Key(), alias.AggregateRoot()); ok && !binding.PathAuthority().Equal(physical) {
				return nil, nil, fmt.Errorf("selected document differs from its recorded alias binding")
			}
		}
		managed, err := ownership.NewManagedAddress(physical, c.Footprint())
		if err != nil {
			return nil, nil, err
		}
		document, _, ok := batch.Document(address)
		if !ok {
			return nil, nil, fmt.Errorf("selected document read is not available")
		}
		var existence []pathauthority.Exact
		if !document.Exists() {
			existence = []pathauthority.Exact{physical}
		}
		if err := input.Native.Registry.RequireWriteExclusion(input.Native.Owner.Key(), []ownership.ManagedAddress{managed}, existence, nil, nil); err != nil {
			return nil, nil, err
		}
		if c.Scope() == target.ScopeGlobal {
			obs, err := claims.Global(ctx, address, c.Footprint())
			if err != nil {
				return nil, nil, err
			}
			claim, ok := obs.Claim().Get()
			if !ok || !claim.OwnedBy(input.Native.Owner) || claim.State() != ownership.ClaimActive || !obs.CorrelatesClaimAddress() || obs.PlacementFailure() != "" {
				return nil, nil, fmt.Errorf("selected contribution has no active owned claim at its recorded placement")
			}
			if address.AggregateRoot().IsOrdinaryCodexOutput() {
				_, detail, err := assessOrdinaryCodexHome(ctx, input.Paths, before, input.Native.Budget)
				if err != nil {
					return nil, nil, err
				}
				if detail != "" {
					return nil, nil, fmt.Errorf("%s", detail)
				}
			}
			observations = append(observations, obs)
		}
		for _, state := range before.ManagedPaths() {
			for _, alias := range aliases {
				if state.Scope() == alias.Scope() && state.Destination() == alias.AggregateRoot() {
					return nil, nil, fmt.Errorf("selected contribution overlaps a recorded whole document")
				}
			}
		}
		after, err := durable.NewManagedAggregateState(item.SubjectID(), c)
		if err != nil {
			return nil, nil, err
		}
		entry := SelectedContribution{Before: rows[item.SubjectID()], After: after}
		_, isHook := aggregate.HookPlacementForCodec(c.CodecContractID())
		for _, state := range before.ManagedAggregates() {
			peer := state.Contribution()
			if state.Subject() == item.SubjectID() || !slices.Contains(aliases, peer.Address().Document()) {
				continue
			}
			if _, pi := profile.PiMCPContractForCodec(c.CodecContractID()); pi {
				if _, peerPi := profile.PiMCPContractForCodec(peer.CodecContractID()); peerPi && peer.CodecContractID() != c.CodecContractID() {
					return nil, nil, fmt.Errorf("selected document has mixed installed Pi binding forms")
				}
			}
			if !peer.Footprint().Overlaps(c.Footprint()) {
				continue
			}
			if !isHook || !peer.Contract().Equal(c.Contract()) {
				return nil, nil, fmt.Errorf("selected contribution overlaps another recorded subject")
			}
			entry.Peers = append(entry.Peers, peer)
		}
		result = append(result, entry)
	}
	return result, observations, nil
}

func selectedContributionAssessment(input Input, before durable.Snapshot, contributions []SelectedContribution) (Assessment, error) {
	targets, err := reconcile.NewSelectedTargets(input.Selection.Targets())
	if err != nil {
		return Assessment{}, err
	}
	carriers, err := input.PersistenceEpoch.CarrierClaims()
	if err != nil {
		return Assessment{}, err
	}
	result, err := reconcile.NewResult(reconcile.ResultInput{Context: input.Context})
	if err != nil {
		return Assessment{}, err
	}
	return Assessment{
		SelectedContributions: contributions, CurrentState: before, StatePath: input.Paths.StatefilePath, GlobalCarrierClaims: carriers,
		SelectedTargets: targets, Reconciliation: result, Owner: input.Native.Owner, OwnerReference: input.Native.OwnerReference, nativeRegistry: input.Native.Registry,
	}, nil
}
