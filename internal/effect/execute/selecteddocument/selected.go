// Package selecteddocument prepares and publishes a single qualified shared
// document splice. It owns no ordinary apply, state or journal transition.
package selecteddocument

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
)

const MaximumDocumentBytes int64 = 16 << 20

type (
	Patch   func(aggregate.Document) (aggregate.Document, json.RawMessage, error)
	Restore func(aggregate.Document, aggregate.ManagedContribution, aggregate.ManagedContribution, json.RawMessage) (aggregate.Document, error)
)

type Input struct {
	Namespace     journalnamespace.DocumentNamespace
	Owner         stateauthority.Authority
	Registry      ownership.Registry
	Before, After durable.ManagedAggregateState
	Patch         Patch
	Filesystem    mutationfs.RootedStore
	Budget        *physicalwork.Budget
	CreateMode    fs.FileMode
}

type Prepared struct {
	placement   journalrecord.SelectedPlacement
	publication *publication
}

func (p Prepared) Placement() journalrecord.SelectedPlacement { return p.placement }
func (p Prepared) Mutates() bool                              { return p.publication != nil }

func (p Prepared) Publish(ctx context.Context) error {
	if p.publication == nil {
		return nil
	}
	return p.publication.publish(ctx)
}

func Prepare(ctx context.Context, input Input) (Prepared, error) {
	if ctx == nil || input.Patch == nil || input.Filesystem == nil || input.Budget == nil {
		return Prepared{}, fmt.Errorf("selected document preparation requires a patch and rooted IO")
	}
	if err := RequireWrite(input.Namespace, input.Owner, input.Registry, input.Before.Contribution(), false); err != nil {
		return Prepared{}, err
	}
	before, mode, identity, err := input.Namespace.ReadReferent(ctx, MaximumDocumentBytes, input.Budget)
	if err != nil {
		return Prepared{}, err
	}
	after, proof, err := input.Patch(before)
	if err != nil {
		return Prepared{}, err
	}
	if len(proof) == 0 && !before.Equal(after) || len(proof) != 0 && (before.Equal(after) || !after.Exists()) {
		return Prepared{}, fmt.Errorf("selected document patch returned inconsistent recovery evidence")
	}
	placement, err := journalrecord.CaptureSelectedPlacement(ctx, input.Namespace, input.Before, input.After, proof, input.Budget)
	if err != nil {
		return Prepared{}, err
	}
	if before.Exists() != after.Exists() {
		if err := RequireWrite(input.Namespace, input.Owner, input.Registry, input.Before.Contribution(), true); err != nil {
			return Prepared{}, err
		}
	}
	p := Prepared{placement: placement}
	if len(proof) != 0 {
		selectedMode := input.CreateMode
		if mode != nil {
			selectedMode = mode.FileMode()
		}
		if selectedMode&^fs.ModePerm != 0 || !before.Exists() && (selectedMode == 0 || selectedMode&0o022 != 0) {
			return Prepared{}, fmt.Errorf("selected document creation mode is not qualified")
		}
		p.publication = &publication{input.Namespace, input.Filesystem, input.Budget, identity, after, selectedMode}
	}
	return p, nil
}

// RequireWrite corroborates every value write with current claims, and treats
// file existence changes separately from updates within a shared document.
func RequireWrite(namespace journalnamespace.DocumentNamespace, owner stateauthority.Authority, registry ownership.Registry, selected aggregate.ManagedContribution, changesExistence bool) error {
	if err := owner.Validate(); err != nil {
		return err
	}
	if err := namespace.RequireCompletePhysicalRules(); err != nil {
		return err
	}
	exact, ok := namespace.Observation().Exact()
	if !ok {
		return fmt.Errorf("selected document placement is not exact")
	}
	document := selected.Address().Document()
	if !slices.Contains(namespace.Addresses(), document) {
		return fmt.Errorf("selected contribution is outside the qualified document aliases")
	}
	if err := registry.RequireWritable(exact); err != nil {
		return err
	}
	if binding, found := registry.DocumentBinding(owner.Key(), document.AggregateRoot()); found && !binding.PathAuthority().Equal(exact) {
		return fmt.Errorf("selected document differs from the recorded binding")
	}
	address, err := ownership.NewManagedAddress(exact, selected.Address().Footprint())
	if err != nil {
		return err
	}
	if selected.Scope() == target.ScopeGlobal {
		claim, ok := registry.Exact(address)
		if !ok || !claim.OwnedBy(owner) || claim.State() != ownership.ClaimActive {
			return fmt.Errorf("selected shared contribution has no active owned claim at the recorded placement")
		}
	}
	var existence []pathauthority.Exact
	if changesExistence {
		existence = []pathauthority.Exact{exact}
	}
	return registry.RequireWriteExclusion(owner.Key(), []ownership.ManagedAddress{address}, existence, nil, nil)
}

type publication struct {
	namespace  journalnamespace.DocumentNamespace
	filesystem mutationfs.RootedStore
	budget     *physicalwork.Budget
	expected   mutationfs.EntryIdentity
	candidate  aggregate.Document
	mode       fs.FileMode
}

func (p publication) publish(ctx context.Context) error {
	capability, err := p.namespace.AcquireReferent(ctx, p.budget)
	if err != nil {
		return err
	}
	if !p.candidate.Exists() {
		return p.filesystem.RemoveRootedEntry(ctx, capability, p.expected)
	}
	_, err = p.filesystem.PublishRootedFile(ctx, capability, p.candidate.Content(), p.mode, p.expected)
	return err
}

// Compensation computes a guarded reverse edit on the fresh document. It
// returns a fact for recovery approval plus an action that cannot use stale
// bytes. The digest is only for the enclosing recovery fingerprint.
func Compensation(ctx context.Context, namespace journalnamespace.DocumentNamespace, placement journalrecord.SelectedPlacement, owner stateauthority.Authority, registry ownership.Registry, restore Restore, filesystem mutationfs.RootedStore, budget *physicalwork.Budget) (digest string, apply func(context.Context) error, err error) {
	if restore == nil || filesystem == nil || budget == nil {
		return "", nil, fmt.Errorf("selected compensation is not configured")
	}
	before, after, err := placement.Contributors()
	if err != nil {
		return "", nil, err
	}
	if len(placement.Proof) == 0 || string(placement.Proof) == "null" {
		return "", nil, nil
	}
	if err := RequireWrite(namespace, owner, registry, before.Contribution(), false); err != nil {
		return "", nil, err
	}
	current, mode, identity, err := namespace.ReadReferent(ctx, MaximumDocumentBytes, budget)
	if err != nil {
		return "", nil, err
	}
	candidate, err := restore(current, before.Contribution(), after.Contribution(), placement.Proof)
	if err != nil {
		return "", nil, err
	}
	if candidate.Exists() != current.Exists() {
		if err := RequireWrite(namespace, owner, registry, before.Contribution(), true); err != nil {
			return "", nil, err
		}
	}
	if current.Equal(candidate) {
		return "", nil, nil
	}
	if !current.Exists() || mode == nil || identity == nil {
		return "", nil, fmt.Errorf("selected compensation cannot prove the displaced document")
	}
	p := publication{namespace, filesystem, budget, identity, candidate, mode.FileMode()}
	// The wire identifies selected before/after (not unrelated document bytes).
	return journalrecord.Fingerprint(placement.Proof) + fmt.Sprintf(":exists=%t", candidate.Exists()), p.publish, nil
}
