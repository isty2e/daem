package observe

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/topology"
)

type settingFootprint struct {
	document  aggregate.DocumentAddress
	footprint output.Footprint
}

// SettingClaims retains competing claims, not grants. An observed empty set
// differs from a placement whose physical address could not be determined.
type SettingClaims struct {
	checked map[settingFootprint][]ownership.Claim
	history map[settingFootprint]SettingHistory
	records map[aggregate.DocumentAddress]map[output.Footprint]topology.SubjectID
	covered map[settingFootprint]topology.SubjectID
	held    map[topology.SubjectID]bool
}

type SettingRegistration uint8

const (
	NoSettingRecord SettingRegistration = iota
	MissingRegistration
	ActiveRegistration
)

// SettingHistory separates one record's claim from the location binding and
// the complete membership required to write or publish this document.
type SettingHistory struct {
	Registration    SettingRegistration
	BindingConflict bool
	InvalidBaseline bool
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

// CompareRequest pairs a non-executable request with prior coverage for
// inspection. Preserve its independent claim check but do not count it as a
// second global placement competing with the very record being inspected.
func (p *SettingClaims) CompareRequest(document aggregate.DocumentAddress, unit output.Footprint, subject, declaration topology.SubjectID) {
	if !p.Configuration(document, unit).IsZero() || p.History(document, unit).BindingConflict {
		return
	}
	for other, prior := range p.records[document] {
		if prior == declaration && other.Overlaps(unit) {
			if p.covered == nil {
				p.covered = make(map[settingFootprint]topology.SubjectID)
			}
			p.covered[settingFootprint{document, unit}] = subject
			return
		}
	}
}

func (p SettingClaims) CoveredRequest(document aggregate.DocumentAddress, unit output.Footprint) topology.SubjectID {
	return p.covered[settingFootprint{document, unit}]
}

func (p *SettingClaims) HoldConversion(subject topology.SubjectID) {
	if p.held == nil {
		p.held = make(map[topology.SubjectID]bool)
	}
	p.held[subject] = true
}

func (p SettingClaims) ConversionHeld(subject topology.SubjectID) bool {
	return p.held[subject]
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

func (p *SettingClaims) Check(document aggregate.DocumentAddress, footprint output.Footprint, location settingLocation, registry ownership.Registry) error {
	claims, err := SettingOverlaps(footprint, location, registry)
	if err != nil {
		return err
	}
	if p.checked == nil {
		p.checked = make(map[settingFootprint][]ownership.Claim)
	}
	p.checked[settingFootprint{document, footprint}] = claims
	return nil
}

// Forward transitions involving retiring local members are checked together by
// document admission. Never discount a grant solely because its owner matches.
func (p *SettingClaims) AccountForDeparture(document aggregate.DocumentAddress, unit output.Footprint, departing ownership.Claim) {
	key := settingFootprint{document, unit}
	p.checked[key] = slices.DeleteFunc(p.checked[key], departing.Equal)
}

func (p SettingClaims) Competing(document aggregate.DocumentAddress, footprint output.Footprint) ([]ownership.Claim, bool) {
	claims, checked := p.checked[settingFootprint{document, footprint}]
	return slices.Clone(claims), checked
}
