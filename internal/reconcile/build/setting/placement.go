package setting

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// Placements reports checks on individual claims. A different subject in
// the same document may be eligible, and the same subject can be retiring
// at an old address while requesting a new one.
type Placements map[placementUnit]placementBlock

type placementBlock struct {
	Finding
	linked []observe.ControlUnit
}

type placementUnit struct {
	subject  topology.SubjectID
	document aggregate.DocumentAddress
}

func (p Placements) Refuse(subject topology.SubjectID, doc aggregate.DocumentAddress, finding Finding) {
	key := placementUnit{subject, doc}
	if current := p[key]; current.Reason == "" || current.Reason == reconcile.ReasonMissingLiveObservation {
		current.Finding = finding
		p[key] = current
	}
}

// RefuseDocument applies a failed address check to every participant, including
// a record whose declaration has been removed.
func (p Placements) RefuseDocument(address aggregate.DocumentAddress, reason observe.DocumentReadUnavailable) {
	f := Finding{Reason: reconcile.ReasonMissingLiveObservation, Detail: reason.Error()}
	if reason == observe.DocumentLocationProtected || reason == observe.DocumentOutsideAuthority {
		f.Reason = reconcile.ReasonDestinationConflict
	}
	p.Refuse(topology.SubjectID{}, address, f)
}

func (p Placements) check(subject topology.SubjectID, document aggregate.DocumentAddress) placementBlock {
	unit := p[placementUnit{subject, document}]
	all := p[placementUnit{document: document}]
	if unit.Reason == "" || all.Reason == reconcile.ReasonDestinationConflict {
		unit.Finding = all.Finding
	}
	return unit
}

// CheckSeparation compares the selected route to its configured role, then
// the two directory entries. Absence of the file does not imply separation.
func CheckSeparation(selectedPath string, own, peer observe.RoleEntry) Finding {
	if own.Path != "" && selectedPath != "" && own.Path != selectedPath {
		return Finding{Reason: reconcile.ReasonDestinationConflict, Detail: "MCP destination differs from the configured root for this scope"}
	}
	if selectedPath == "" || own.Key == "" || peer.Key == "" {
		return Finding{Reason: reconcile.ReasonMissingLiveObservation, Detail: "cannot establish separate global and project MCP addresses"}
	}
	if own.Key == peer.Key {
		return Finding{Reason: reconcile.ReasonDestinationConflict, Detail: "global and project MCP configuration must use distinct paths"}
	}
	return Finding{}
}

type NativeClaimRefusalKind = configuration.NativeClaimRefusalKind

const (
	NativeClaimProjectGlobal = configuration.NativeClaimProjectGlobal
	NativeClaimPhysicalRole  = configuration.NativeClaimPhysicalRole
	NativeClaimScopeTransfer = configuration.NativeClaimScopeTransfer
)

// NativeClaimRefusal describes new planning intent, never frozen recovery or
// retirement of a recorded claim. Its fields contain no resolved host paths.
type NativeClaimRefusal struct {
	kind     NativeClaimRefusalKind
	resource string
	address  aggregate.DocumentAddress
	global   output.RootReference
	role     configuration.DocumentSpec
	previous target.Scope
	cause    error
}

func (failure *NativeClaimRefusal) Kind() NativeClaimRefusalKind       { return failure.kind }
func (failure *NativeClaimRefusal) Resource() string                   { return failure.resource }
func (failure *NativeClaimRefusal) Address() aggregate.DocumentAddress { return failure.address }
func (failure *NativeClaimRefusal) GlobalLocation() (output.RootReference, bool) {
	return failure.global, failure.global.Validate() == nil
}
func (failure *NativeClaimRefusal) PhysicalRole() configuration.DocumentSpec { return failure.role }
func (failure *NativeClaimRefusal) Unwrap() error                            { return failure.cause }

func (failure *NativeClaimRefusal) Error() string {
	if failure.kind == NativeClaimScopeTransfer {
		return fmt.Sprintf("native document %q is already managed at %s scope; resource %q cannot transfer that management to %s scope in the same apply", failure.address.AggregateRoot().String(), failure.previous, failure.resource, failure.address.Scope())
	}
	if failure.kind == NativeClaimPhysicalRole {
		name, directory := failure.role.Coordinate().DirectoryChild()
		if !directory {
			name = failure.role.Destination().String()
		}
		return fmt.Sprintf("host configuration resource %q cannot manage native document %q as declared: the same file is %s %q; %v", failure.resource, failure.address.AggregateRoot().String(), failure.role.Target(), name, failure.cause)
	}
	return fmt.Sprintf("project resource %q cannot manage native document %q: that document is also global host configuration in the %s; project claims do not grant global write authority", failure.resource, failure.address.AggregateRoot().String(), configuration.NativeRootDescription(failure.global))
}

type ClaimUnit struct {
	Subject   topology.SubjectID
	Document  aggregate.DocumentAddress
	Footprint output.Footprint
}

func (u ClaimUnit) crosses(v ClaimUnit) bool {
	return u.Document.Scope() != v.Document.Scope() && u.Footprint.Overlaps(v.Footprint)
}

// A prohibited change of scope has two endpoints. Neither can count as
// a separate competitor for the other, even when the old claim is active.
// Link only the same declaration at this qualified physical document.
func (p Placements) RefuseClaim(request ClaimUnit, prior []ClaimUnit, refusal *NativeClaimRefusal) {
	f := Finding{Reason: reconcile.ReasonDestinationConflict, Detail: refusal.Error()}
	p.Refuse(request.Subject, request.Document, f)
	id, ok := topologyprojection.EntityID(declarationFor(request.Subject, request.Document))
	if !ok {
		return
	}
	link := func(from, to ClaimUnit) {
		key := placementUnit{from.Subject, from.Document}
		block := p[key]
		block.linked = append(block.linked, observe.DocumentUnit(to.Document, to.Footprint))
		p[key] = block
	}
	for _, old := range prior {
		other, ok := topologyprojection.EntityID(declarationFor(old.Subject, old.Document))
		if ok && other == id && old.crosses(request) {
			p.Refuse(old.Subject, old.Document, f)
			link(old, request)
			link(request, old)
		}
	}
}

// ClaimRules is the set of roles and previously managed footprints at one
// physical document. A reader at another scope is not by itself a transfer.
type ClaimRules struct {
	Address  aggregate.DocumentAddress
	Global   []output.RootReference
	Roles    []configuration.DocumentSpec
	Previous []ClaimUnit
}

// CheckScope applies to new contributions, not retirement of a record.
func (r ClaimRules) CheckScope(resource string) *NativeClaimRefusal {
	if r.Address.Scope() == target.ScopeProject && len(r.Global) != 0 {
		return &NativeClaimRefusal{kind: NativeClaimProjectGlobal, resource: resource, address: r.Address, global: r.Global[0]}
	}
	return nil
}

func (r ClaimRules) CheckNative(resource string, grammar configuration.Grammar, footprint output.Footprint) *NativeClaimRefusal {
	for _, role := range r.Roles {
		err := role.RequireWriterGrammar(grammar)
		if err == nil {
			err = profile.ValidatePhysicalAgentConfigFootprint(role, footprint)
		}
		if err != nil {
			failure := &NativeClaimRefusal{kind: NativeClaimPhysicalRole, resource: resource, address: r.Address, role: role, cause: err}
			if len(r.Global) != 0 {
				failure.global = r.Global[0]
			}
			return failure
		}
	}
	if refusal := r.CheckScope(resource); refusal != nil {
		return refusal
	}
	for _, previous := range r.Previous {
		if previous.crosses(ClaimUnit{Document: r.Address, Footprint: footprint}) {
			return &NativeClaimRefusal{kind: NativeClaimScopeTransfer, resource: resource, address: r.Address, previous: previous.Document.Scope()}
		}
	}
	return nil
}
