package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func excludedSetting(policy desired.UnmanagedSet, state durable.ManagedAggregateState) bool {
	value := state.Contribution()
	if name, ok := topologymcp.ServerID(state.Subject()); ok {
		id, err := entity.New(entity.KindMCPServer, name)
		return err == nil && policy.ExcludesResource(id, value.Scope(), value.Target())
	}
	if id, key, ok := topologyprojection.AgentConfigKeyIdentity(state.Subject()); ok {
		return policy.ExcludesKey(id, value.Scope(), value.Target(), key)
	}
	id, ok := topologyprojection.EntityID(state.Subject())
	return ok && id.Kind() == entity.KindHook && policy.ExcludesResource(id, value.Scope(), value.Target())
}

func nativeReleaseAddress(registry ownership.Registry, selected reconcileprojection.ManagedPathReleaseInput, subject topology.SubjectID, destination output.Destination, footprint output.Footprint) (ownership.ManagedAddress, error) {
	binding, found := registry.DocumentBinding(selected.Owner.Key(), destination)
	if !found {
		return ownership.ManagedAddress{}, fmt.Errorf("cannot release %q without its document binding", subject)
	}
	return ownership.NewManagedAddress(binding.PathAuthority(), footprint)
}

// Select from recorded contributions, not the remaining lock. Partition
// claims only after all selected departures from a document are known.
func includeSettingReleases(ctx context.Context, input Input, selected reconcileprojection.ManagedPathReleaseInput, registry ownership.Registry, plan *reconcileprojection.ManagedPathRelease) error {
	var subjects []topology.SubjectID
	type documentGroup struct {
		destination output.Destination
		removed     []ownership.ManagedAddress
	}
	groups := make(map[pathauthority.Exact]documentGroup)
	for _, state := range selected.Before.ManagedPaths() {
		subject := state.Subject()
		if !aggregate.IsAgentConfigDocumentSubject(subject) || !selected.SelectedProjections.Includes(subject) {
			continue
		}
		consumers := state.ConsumerTargets()
		if len(consumers) != 1 {
			return fmt.Errorf("dedicated configuration %q requires one recorded target", subject)
		}
		id, _ := topologyprojection.EntityID(subject)
		if !selected.SelectedTargets.Contains(consumers[0]) || !input.Environment.Unmanaged().ExcludesResource(id, state.Scope(), consumers[0]) {
			continue
		}
		if _, present := input.Lockfile.Locked.Subject(subject); present {
			return fmt.Errorf("excluded document %q is still active in the lock; run daem lock", subject)
		}

		address, err := nativeReleaseAddress(registry, selected, subject, state.Destination(), output.WholePathFootprint())
		if err != nil {
			return err
		}
		if _, overlap := groups[address.PathAuthority()]; overlap {
			return fmt.Errorf("dedicated configuration %q overlaps another document", subject)
		}
		groups[address.PathAuthority()] = documentGroup{destination: state.Destination(), removed: []ownership.ManagedAddress{address}}
		plan.Retiring = append(plan.Retiring, reconcile.NewPathRelease(state, nil))
		subjects = append(subjects, subject)
	}

	rows := selected.Before.ManagedAggregates()
	remaining := make(map[aggregate.ProjectionAddress]int)
	for _, state := range rows {
		remaining[state.Contribution().Address()]++
	}
	for _, state := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		value := state.Contribution()
		if !selected.SelectedTargets.Contains(value.Target()) || !selected.SelectedProjections.Includes(state.Subject()) || !excludedSetting(input.Environment.Unmanaged(), state) {
			continue
		}
		if _, present := input.Lockfile.Locked.Subject(state.Subject()); present {
			return fmt.Errorf("excluded setting %q is still active in the lock; run daem lock", state.Subject())
		}
		plan.Retiring = append(plan.Retiring, reconcile.NewSettingRelease(state))
		subjects = append(subjects, state.Subject())
		destination := value.AggregateRoot()
		var address ownership.ManagedAddress
		_, native := aggregate.AgentConfigSyntaxForCodec(value.CodecContractID())
		if native {
			var err error
			address, err = nativeReleaseAddress(registry, selected, state.Subject(), destination, value.Footprint())
			if err != nil {
				return err
			}
		} else if value.Scope() == target.ScopeGlobal {
			claim, err := settingClaim(selected, state)
			if err != nil {
				return err
			}
			remaining[value.Address()]--
			if remaining[value.Address()] != 0 {
				continue
			}
			address = claim.Address()
		} else {
			continue
		}

		// Codex MCP and native keys can address one file through distinct
		// logical roots. Settle its claims once, using the native binding.
		group := groups[address.PathAuthority()]
		if len(group.removed) != 0 && group.removed[0].Footprint() == output.WholePathFootprint() {
			return fmt.Errorf("setting %q overlaps a dedicated configuration", state.Subject())
		}
		if len(group.removed) != 0 && group.destination != destination && native {
			if _, bound := registry.DocumentBinding(selected.Owner.Key(), group.destination); bound {
				return fmt.Errorf("release would combine distinct bindings at one document")
			}
		}
		if len(group.removed) == 0 || native {
			group.destination = destination
		}
		group.removed = append(group.removed, address)
		groups[address.PathAuthority()] = group
	}
	if len(subjects) == 0 {
		return nil
	}
	after, err := plan.After.WithoutManagedProjections(subjects)
	if err != nil {
		return err
	}
	plan.After = after

	var claims []ownership.Claim
	if plan.Outputs != nil {
		claims = plan.Outputs.UnboundClaims()
	}
	var documents []ownership.OwnDocumentRelease
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return err
		}
		document, err := settingDocumentRelease(registry, group.destination, selected, after, group.removed)
		if err != nil {
			return err
		}
		documents = append(documents, document)
	}
	if len(claims)+len(documents) == 0 {
		return nil
	}
	release, err := ownership.NewOwnOutputRelease(selected.Owner, claims, documents)
	if err != nil {
		return err
	}
	plan.Outputs = &release
	return nil
}

func settingClaim(selected reconcileprojection.ManagedPathReleaseInput, state durable.ManagedAggregateState) (ownership.Claim, error) {
	value := state.Contribution()
	for _, observation := range selected.Ownership {
		if observation.Destination() != value.AggregateRoot() || observation.Footprint() != value.Footprint() {
			continue
		}
		if reason := observation.PlacementFailure(); reason != "" {
			return ownership.Claim{}, fmt.Errorf("cannot release %q: %s", state.Subject(), reason)
		}
		claim, present := observation.Claim().Get()
		if present && observation.CorrelatesClaimAddress() && claim.OwnedBy(selected.Owner) && claim.State() == ownership.ClaimActive {
			return claim, nil
		}
	}
	return ownership.Claim{}, fmt.Errorf("cannot release %q without its own active claim", state.Subject())
}

// Use the qualified claim for the physical scope. A native binding in the same
// file can have a different logical destination and is not ours to release.
func settingDocumentRelease(registry ownership.Registry, destination output.Destination, selected reconcileprojection.ManagedPathReleaseInput, after durable.Snapshot, removed []ownership.ManagedAddress) (ownership.OwnDocumentRelease, error) {
	scope, err := ownership.NewDocumentScope([]pathauthority.Exact{removed[0].PathAuthority()}, nil)
	if err != nil {
		return ownership.OwnDocumentRelease{}, err
	}
	before, err := scope.OwnClaims(registry, selected.Owner)
	if err != nil {
		return ownership.OwnDocumentRelease{}, err
	}
	value := ownership.NoDocumentBinding()
	binding, bound := registry.DocumentBinding(selected.Owner.Key(), destination)
	if bound {
		value, err = ownership.PresentDocumentBinding(binding)
		if err != nil {
			return ownership.OwnDocumentRelease{}, err
		}
	}
	return ownership.NewOwnDocumentRelease(ownership.OwnDocumentReleaseInput{
		Owner: selected.Owner, Scope: scope, BeforeClaims: before, RemovalAddresses: removed,
		BindingDestination: destination, BindingBefore: value,
		RetainBinding: bound && requiresSettingBinding(after, destination),
	})
}

func requiresSettingBinding(snapshot durable.Snapshot, destination output.Destination) bool {
	for _, row := range snapshot.ManagedAggregates() {
		value := row.Contribution()
		if value.AggregateRoot() == destination {
			_, native := aggregate.AgentConfigSyntaxForCodec(value.CodecContractID())
			if native || aggregate.MCPPlacementID(value.PlacementID()) == aggregate.MCPPlacementClaudeGlobal {
				return true
			}
		}
	}
	return false
}
