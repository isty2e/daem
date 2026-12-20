package setting

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/topology"
)

type ReleaseAuthority uint8

const (
	RecordOnly ReleaseAuthority = iota + 1
	RegisteredClaim
	RecordedBinding
)

// ReleaseMember describes one recorded contributor, including survivors.
// Keeping a binding for a sibling does not require that sibling to own it.
type ReleaseMember struct {
	Subject      topology.SubjectID
	Document     aggregate.DocumentAddress
	Unit         output.Footprint
	Authority    ReleaseAuthority
	Selected     bool
	KeepsBinding bool
}

type releaseGroup struct {
	destination output.Destination
	binding     ownership.DocumentBindingValue
	removed     []ownership.ManagedAddress
}

func (c Control) releaseAddress(member ReleaseMember, observed ownership.DocumentBindingValue) (ownership.ManagedAddress, error) {
	if member.Authority == RecordedBinding {
		binding, found := observed.Get()
		if !found {
			return ownership.ManagedAddress{}, fmt.Errorf("cannot release %q without its document binding", member.Subject)
		}
		return ownership.NewManagedAddress(binding.PathAuthority(), member.Unit)
	}
	if member.Authority != RegisteredClaim {
		return ownership.ManagedAddress{}, fmt.Errorf("missing release authority for %q", member.Subject)
	}
	if finding := c.Plan(member.Subject, member.Document, member.Unit, false); finding.Reason != "" {
		return ownership.ManagedAddress{}, fmt.Errorf("cannot release %q: %s", member.Subject, finding.Detail)
	}
	history := c.Physical.Facts.History(member.Document, member.Unit)
	if !history.Registered() {
		return ownership.ManagedAddress{}, fmt.Errorf("cannot release %q without its own active claim", member.Subject)
	}
	return history.Registration, nil
}

// Release settles each physical document once, but keeps the lifetime of
// a binding tied to its logical destination. No host edits are authorized.
func (c Control) Release(ctx context.Context, evidence observe.SettingRelease, members []ReleaseMember) ([]ownership.OwnDocumentRelease, error) {
	type contribution struct {
		document aggregate.DocumentAddress
		unit     output.Footprint
	}
	covered := make(map[contribution]bool)
	retained := make(map[output.Destination]bool)
	for _, member := range members {
		if member.Selected {
			continue
		}
		if member.Authority == RegisteredClaim {
			covered[contribution{member.Document, member.Unit}] = true
		}
		if member.Authority == RecordedBinding || member.KeepsBinding {
			retained[member.Document.AggregateRoot()] = true
		}
	}

	groups := make(map[pathauthority.Exact]releaseGroup)
	for _, member := range members {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !member.Selected || member.Authority == RecordOnly {
			continue
		}
		destination := member.Document.AggregateRoot()
		binding, checked := evidence.Bindings[destination]
		if !checked {
			return nil, fmt.Errorf("missing release binding observation for %q", destination)
		}
		address, err := c.releaseAddress(member, binding)
		if err != nil {
			return nil, err
		}
		if member.Authority == RegisteredClaim {
			key := contribution{member.Document, member.Unit}
			if covered[key] {
				continue
			}
			covered[key] = true
		}

		group := groups[address.PathAuthority()]
		if len(group.removed) != 0 && (member.Unit == output.WholePathFootprint() || group.removed[0].Footprint() == output.WholePathFootprint()) {
			return nil, fmt.Errorf("setting %q overlaps a dedicated configuration", member.Subject)
		}
		if _, bound := binding.Get(); bound {
			if _, present := group.binding.Get(); present && group.destination != destination {
				return nil, fmt.Errorf("release would combine distinct bindings at one document")
			}
			group.binding = binding
			group.destination = destination
		} else if len(group.removed) == 0 {
			group.destination = destination
		}
		group.removed = append(group.removed, address)
		groups[address.PathAuthority()] = group
	}

	var documents []ownership.OwnDocumentRelease
	for exact, group := range groups {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		scope, err := ownership.NewDocumentScope([]pathauthority.Exact{exact}, nil)
		if err != nil {
			return nil, err
		}
		before, checked := evidence.Claims[exact]
		if !checked {
			return nil, fmt.Errorf("missing release claims for %q", group.destination)
		}
		_, bound := group.binding.Get()
		document, err := ownership.NewOwnDocumentRelease(ownership.OwnDocumentReleaseInput{
			Owner: c.Physical.Owner, Scope: scope, BeforeClaims: before, RemovalAddresses: group.removed,
			BindingDestination: group.destination, BindingBefore: group.binding,
			RetainBinding: bound && retained[group.destination],
		})
		if err != nil {
			return nil, err
		}
		documents = append(documents, document)
	}
	return documents, ctx.Err()
}
