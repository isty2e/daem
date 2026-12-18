package observe

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// SettingRelease contains the logical bindings and complete own claim sets
// observed for a handoff. An absent map entry means the lookup was not made.
type SettingRelease struct {
	Bindings map[output.Destination]ownership.DocumentBindingValue
	Claims   map[pathauthority.Exact][]ownership.Claim
}

type settingFootprint struct {
	document  aggregate.DocumentAddress
	footprint output.Footprint
}

// SettingClaims retains competing claims, not grants. An observed empty set
// differs from a placement whose physical address could not be determined.
type SettingClaims struct {
	checked           map[settingFootprint][]ownership.Claim
	history           map[settingFootprint]SettingHistory
	records           map[aggregate.DocumentAddress]map[output.Footprint]topology.SubjectID
	global            []globalPlacement
	placementFailures map[output.Destination]string
	StateMissing      bool
}

// SettingHistory separates one record's claim from the location binding and
// the complete membership required to write or publish this document.
type SettingHistory struct {
	RegistrationRequired bool
	Registration         ownership.ManagedAddress
	BindingConflict      bool
	InvalidBaseline      bool
}

func (h SettingHistory) Registered() bool {
	return h.Registration != (ownership.ManagedAddress{})
}

func (p *SettingClaims) Record(document aggregate.DocumentAddress, unit output.Footprint, history SettingHistory) {
	if p.history == nil {
		p.history = make(map[settingFootprint]SettingHistory)
	}
	p.history[settingFootprint{document, unit}] = history
}

func (p SettingClaims) History(document aggregate.DocumentAddress, unit output.Footprint) SettingHistory {
	return p.history[settingFootprint{document, unit}]
}

// The whole-document subject identifies a declaration across changes of unit.
// A recorded key does not, by itself, establish control over its parent.
func (p *SettingClaims) NoteConfiguration(document aggregate.DocumentAddress, unit output.Footprint, declaration topology.SubjectID) {
	if p.records == nil {
		p.records = make(map[aggregate.DocumentAddress]map[output.Footprint]topology.SubjectID)
	}
	if p.records[document] == nil {
		p.records[document] = make(map[output.Footprint]topology.SubjectID)
	}
	p.records[document][unit] = declaration
}

func (p SettingClaims) Configuration(document aggregate.DocumentAddress, unit output.Footprint) topology.SubjectID {
	return p.records[document][unit]
}

func (p SettingClaims) OverlapsConfiguration(document aggregate.DocumentAddress, unit output.Footprint, declaration topology.SubjectID) bool {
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
	Owner    stateauthority.Authority
	Registry ownership.Registry
	Document aggregate.DocumentAddress
	Unit     output.Footprint
	Location interface {
		settingLocation
		MatchesRetainedExact(pathauthority.Exact) bool
	}
	RegistrationRequired bool
	Declaration          topology.SubjectID
	BindingConflict      bool
	InvalidBaseline      bool
}

type settingLocation interface {
	Exact() (pathauthority.Exact, bool)
	Provisional() (pathauthority.Provisional, bool)
}

// SettingOverlaps compares all claims against one observed location. Only a
// confirmed historical match allows us to exclude a disjoint provisional key.
func SettingOverlaps(footprint output.Footprint, location settingLocation, registry ownership.Registry) ([]ownership.Claim, error) {
	if exact, ok := location.Exact(); ok {
		address, err := ownership.NewManagedAddress(exact, footprint)
		if err != nil {
			return nil, err
		}
		return registry.Overlapping(address)
	}
	missing, ok := location.Provisional()
	if !ok {
		return nil, fmt.Errorf("setting interference requires a physical observation")
	}
	claims, err := registry.ProvisionalAncestorClaims(missing)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(claims, func(claim ownership.Claim) bool {
		return missing.MatchesMissingExact(claim.Address().PathAuthority()) && !claim.Address().Footprint().Overlaps(footprint)
	}), nil
}

// NoteGlobal compares physical placements independently of registry claims.
// A single document may be changing its own units; Control relates those
// records to the requesting declaration before treating them as competitors.
func (p *SettingClaims) NoteGlobal(destination output.Destination, unit output.Footprint, location settingLocation) error {
	entry := globalPlacement{destination: destination, footprint: unit}
	if exact, ok := location.Exact(); ok {
		address, err := ownership.NewManagedAddress(exact, unit)
		if err != nil {
			return err
		}
		entry.address = address
	} else if missing, ok := location.Provisional(); ok {
		entry.provisional = missing
	} else {
		return fmt.Errorf("global placement has no physical location")
	}
	p.global = append(p.global, entry)
	return nil
}

func (p *SettingClaims) BlockPlacement(destination output.Destination, detail string) {
	if p.placementFailures == nil {
		p.placementFailures = make(map[output.Destination]string)
	}
	p.placementFailures[destination] = detail
}

func (p SettingClaims) MatchesGlobal(destination output.Destination, address ownership.ManagedAddress) bool {
	return slices.ContainsFunc(p.global, func(entry globalPlacement) bool {
		return entry.destination == destination && entry.address.Equal(address)
	})
}

func (p SettingClaims) PlacementFailure(document aggregate.DocumentAddress, unit output.Footprint, configuration bool) string {
	if document.Scope() != target.ScopeGlobal {
		return ""
	}
	destination := document.AggregateRoot()
	if detail := p.placementFailures[destination]; detail != "" {
		return detail
	}
	for _, entry := range p.global {
		if entry.destination != destination || entry.footprint != unit {
			continue
		}
		for _, peer := range p.global {
			if peer.destination == destination && (configuration || peer.footprint == unit) {
				continue
			}
			if entry.overlaps(peer) {
				return "global setting overlaps another managed address"
			}
		}
		break
	}
	return ""
}

func (p *SettingClaims) Check(document aggregate.DocumentAddress, footprint output.Footprint, location settingLocation, registry ownership.Registry) error {
	claims, err := SettingOverlaps(footprint, location, registry)
	if err != nil {
		return err
	}
	if p.checked == nil {
		p.checked = make(map[settingFootprint][]ownership.Claim)
	}
	p.checked[settingFootprint{document, footprint}] = claims
	if document.Scope() == target.ScopeGlobal {
		return p.NoteGlobal(document.AggregateRoot(), footprint, location)
	}
	return nil
}

func (p SettingClaims) Competing(document aggregate.DocumentAddress, footprint output.Footprint) ([]ownership.Claim, bool) {
	claims, checked := p.checked[settingFootprint{document, footprint}]
	return slices.Clone(claims), checked
}
