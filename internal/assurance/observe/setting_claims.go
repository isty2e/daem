package observe

import (
	"fmt"
	"iter"
	"slices"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// RoleEntry retains the route to a host role and its canonical directory
// entry. A route can be known even when its comparison key is unavailable.
type RoleEntry struct {
	Path string
	Key  string
}

// SettingRelease contains the logical bindings and complete own claim sets
// observed for a handoff. An absent map entry means the lookup was not made.
type SettingRelease struct {
	Bindings map[output.Destination]ownership.DocumentBindingValue
	Claims   map[pathauthority.Exact][]ownership.Claim
}

// RegistrationHistory groups local participants by the exact unit they register.
// A missing key means the lookup was not made. A checked unit can have no records.
type RegistrationHistory map[output.Footprint][]RegistrationRecord

// RegistrationRecord keeps the current placement distinct from the binding
// required by this participant. A zero placement means the route was unavailable.
// Ordinary installations are always global here and can have several consumers.
type RegistrationRecord struct {
	Unit            ControlUnit
	Subject         topology.SubjectID
	Consumers       []target.Target
	Current         ownership.Placement
	RequiresBinding bool
	Binding         pathauthority.Exact
}

// ExactActiveUnits limits additional location observations to claims that
// could be attributed. A reservation or an ancestor does not qualify.
func (p ClaimChecks) ExactActiveUnits(owner stateauthority.Authority) iter.Seq[ControlUnit] {
	return func(yield func(ControlUnit) bool) {
		for unit, check := range p.checked {
			for _, claim := range check.Claims.Confirmed {
				if claim.State() == ownership.ClaimActive && claim.OwnedBy(owner) && check.Placement.Matches(claim.Address()) {
					if !yield(unit) {
						return
					}
					break
				}
			}
		}
	}
}

type settingFootprint struct {
	document  aggregate.DocumentAddress
	footprint output.Footprint
}

// ClaimChecks keeps the complete result per installation or document unit.
// A missing unit cannot stand in for a checked, unclaimed location.
type ClaimChecks struct {
	checked map[ControlUnit]ClaimCheck
}

// ControlFacts retains competing claims, not grants. An observed empty set
// differs from a placement whose physical address could not be determined.
type ControlFacts struct {
	Entries map[aggregate.DocumentAddress]RoleEntry
	ClaimChecks
	history           map[settingFootprint]SettingHistory
	records           map[aggregate.DocumentAddress]map[output.Footprint]topology.SubjectID
	placementFailures map[output.Destination]string
	Registrations     RegistrationHistory
	StateMissing      bool
}

func (facts ControlFacts) Unlocated(document aggregate.DocumentAddress) bool {
	entry, attempted := facts.Entries[document]
	return attempted && entry.Key == ""
}

// SettingHistory separates one record's claim from the location binding and
// the complete membership required to write or publish this document.
type SettingHistory struct {
	RegistrationRequired bool
	Registration         ownership.ManagedAddress
	BindingConflict      bool
	InvalidBaseline      bool
	// AbsentRecordOnly means this alias has a proved missing document
	// and no requested installation. Its registration still participates.
	AbsentRecordOnly bool
}

func (h SettingHistory) Registered() bool {
	return h.Registration != (ownership.ManagedAddress{})
}

func (p *ControlFacts) Record(document aggregate.DocumentAddress, unit output.Footprint, history SettingHistory) {
	if p.history == nil {
		p.history = make(map[settingFootprint]SettingHistory)
	}
	p.history[settingFootprint{document, unit}] = history
}

func (p ControlFacts) History(document aggregate.DocumentAddress, unit output.Footprint) SettingHistory {
	return p.history[settingFootprint{document, unit}]
}

// The whole-document subject identifies a declaration across changes of unit.
// A recorded key does not, by itself, establish control over its parent.
func (p *ControlFacts) NoteConfiguration(document aggregate.DocumentAddress, unit output.Footprint, declaration topology.SubjectID) {
	if p.records == nil {
		p.records = make(map[aggregate.DocumentAddress]map[output.Footprint]topology.SubjectID)
	}
	if p.records[document] == nil {
		p.records[document] = make(map[output.Footprint]topology.SubjectID)
	}
	p.records[document][unit] = declaration
}

func (p ControlFacts) Configuration(document aggregate.DocumentAddress, unit output.Footprint) topology.SubjectID {
	return p.records[document][unit]
}

func (p ControlFacts) OverlapsConfiguration(document aggregate.DocumentAddress, unit output.Footprint, declaration topology.SubjectID) bool {
	for other, prior := range p.records[document] {
		if prior == declaration && other != unit && other.Overlaps(unit) {
			return true
		}
	}
	return false
}

// SettingLookup is a reader's qualified input to registry comparison.
// Its location remains provisional when the entry could not be resolved.
type SettingLookup struct {
	Owner                stateauthority.Authority
	Registry             ownership.Registry
	Document             aggregate.DocumentAddress
	Unit                 output.Footprint
	Location             ownership.PhysicalLocation
	RegistrationRequired bool
	Declaration          topology.SubjectID
	BindingConflict      bool
	InvalidBaseline      bool
}

// ControlUnit distinguishes an ordinary installation from a document unit
// even when both resolve to the same entry.
type ControlUnit struct {
	destination output.Destination
	document    aggregate.DocumentAddress
	unit        output.Footprint
}

func PathUnit(destination output.Destination) ControlUnit {
	return ControlUnit{destination: destination, unit: output.WholePathFootprint()}
}

func DocumentUnit(document aggregate.DocumentAddress, unit output.Footprint) ControlUnit {
	return ControlUnit{destination: document.AggregateRoot(), document: document, unit: unit}
}

func (u ControlUnit) Destination() output.Destination     { return u.destination }
func (u ControlUnit) Footprint() output.Footprint         { return u.unit }
func (u ControlUnit) Document() aggregate.DocumentAddress { return u.document }

type ClaimCheck struct {
	Placement ownership.Placement
	Claims    ownership.Intersections
}

func (p *ControlFacts) AddCheck(unit ControlUnit, check ClaimCheck) error {
	if unit.unit != check.Placement.Unit() || unit.destination.Validate() != nil {
		return fmt.Errorf("invalid coverage for ownership comparison")
	}
	if p.checked == nil {
		p.checked = make(map[ControlUnit]ClaimCheck)
	}
	if _, exists := p.checked[unit]; exists {
		return fmt.Errorf("duplicate ownership comparison for %q", unit.destination)
	}
	p.checked[unit] = check
	return nil
}

// CheckedPlacement returns zero if the unit has no selected observation.
func (p ClaimChecks) CheckedPlacement(unit ControlUnit) ownership.Placement {
	return p.checked[unit].Placement
}

func (p ClaimChecks) CheckFor(unit ControlUnit) (ClaimCheck, bool) {
	check, ok := p.checked[unit]
	check.Claims.Confirmed = slices.Clone(check.Claims.Confirmed)
	check.Claims.Possible = slices.Clone(check.Claims.Possible)
	return check, ok
}

func (p ControlFacts) Peers(unit ControlUnit) iter.Seq2[ControlUnit, ownership.Intersection] {
	return func(yield func(ControlUnit, ownership.Intersection) bool) {
		entry, ok := p.checked[unit]
		if !ok {
			return
		}
		for peer, other := range p.checked {
			if peer != unit {
				relation := entry.Placement.Intersection(other.Placement)
				if relation != ownership.Disjoint && !yield(peer, relation) {
					return
				}
			}
		}
	}
}

func (p *ControlFacts) BlockPlacement(destination output.Destination, detail string) {
	if p.placementFailures == nil {
		p.placementFailures = make(map[output.Destination]string)
	}
	p.placementFailures[destination] = detail
}

func (p ControlFacts) PlacementFailure(destination output.Destination) string {
	return p.placementFailures[destination]
}
