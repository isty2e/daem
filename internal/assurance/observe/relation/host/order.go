package relationhost

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	observeopencode "github.com/isty2e/daem/internal/assurance/observe/opencodeplugin"
	observepipackage "github.com/isty2e/daem/internal/assurance/observe/pipackage"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/observe/relation/opencodeorder"
	"github.com/isty2e/daem/internal/assurance/observe/relation/piorder"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/target"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

// OrderBinding pins the complete class, correlations and candidate namespaces
// at assessment. A physical decision may cover only a subset of these members.
type OrderBinding struct {
	admission  profile.ExtensionOrderAdmission
	authority  []relationobserve.AuthorityPath
	constraint *hostrelation.RelationOrderConstraint
	shared     aggregate.DocumentAddress
	settings   observepipackage.SettingsInput
	pi         piorder.LoadedOrderInput
	openCode   observeopencode.OrderInput
}

func (binding OrderBinding) Admission() profile.ExtensionOrderAdmission { return binding.admission }

func (binding OrderBinding) Constraint() (hostrelation.RelationOrderConstraint, bool) {
	if binding.constraint == nil {
		return hostrelation.RelationOrderConstraint{}, false
	}
	return *binding.constraint, true
}

func (binding OrderBinding) SharedDocument() (aggregate.DocumentAddress, bool) {
	return binding.shared, binding.admission.UsesSettingsImage()
}

func (binding OrderBinding) AuthorityPaths() []relationobserve.AuthorityPath {
	return slices.Clone(binding.authority)
}

// PhysicalOrderObservation owns one canonical current physical sequence.
type PhysicalOrderObservation struct {
	sequence relationobserve.ObservedRelationSequence
}

// Sequence returns the canonical current physical order.
func (observation PhysicalOrderObservation) Sequence() relationobserve.ObservedRelationSequence {
	return observation.sequence
}

// OrderObservation contains every independently mutable physical sequence for
// one admitted logical order class. Host-native document values do not escape
// this specialization owner.
type OrderObservation struct {
	physical []PhysicalOrderObservation
	pi       *piorder.OrderObservation
	openCode *opencodeorder.OrderObservation
}

// Physical returns defensive copies in canonical physical-sequence order.
func (observation OrderObservation) Physical() []PhysicalOrderObservation {
	return append([]PhysicalOrderObservation(nil), observation.physical...)
}

// BindOrder translates the lock once, before any per-document projection.
func BindOrder(paths daempaths.Paths, locked lock.File, admission profile.ExtensionOrderAdmission, constraint hostrelation.RelationOrderConstraint) (OrderBinding, error) {
	if err := constraint.Validate(); err != nil {
		return OrderBinding{}, fmt.Errorf("extension order constraint: %w", err)
	}
	if err := relationobserve.ValidateOrderConstraintBudget(constraint); err != nil {
		return OrderBinding{}, err
	}
	capability := admission.Capability()
	if capability.ClassID() != constraint.ClassID() {
		return OrderBinding{}, fmt.Errorf("extension order constraint has a different owner")
	}
	binding, err := bindOrderScope(paths, admission)
	if err != nil {
		return OrderBinding{}, err
	}
	binding.constraint = &constraint
	switch admission.Target() {
	case target.TargetPi:
		binding.pi, err = bindPiOrder(paths, locked, binding.authority[0].Path(), capability, constraint)
	case target.TargetOpenCode:
		binding.openCode.Constraint = constraint
		binding.openCode.Relations, err = openCodeOrderRelations(locked, capability, constraint)
	}
	if err != nil {
		return OrderBinding{}, err
	}
	return binding, nil
}

func bindOrderScope(paths daempaths.Paths, admission profile.ExtensionOrderAdmission) (OrderBinding, error) {
	capability := admission.Capability()
	if err := capability.Validate(); err != nil {
		return OrderBinding{}, err
	}
	binding := OrderBinding{admission: admission}
	scope := capability.Scope()
	var candidates []string
	switch admission.Target() {
	case target.TargetPi:
		binding.settings = observepipackage.SettingsInput{WorkDir: paths.ManifestRoot, ProjectRoot: paths.ManifestRoot, Scope: scope}
		path, err := observepipackage.SettingsPath(binding.settings)
		if err != nil {
			return OrderBinding{}, err
		}
		candidates = []string{path}
		if scope == target.ScopeGlobal {
			binding.settings.ConfigRoot = filepath.Dir(path)
		}
	case target.TargetOpenCode:
		input := observeopencode.InventoryInput{ManifestRoot: paths.ManifestRoot, Scope: scope}
		var err error
		candidates, err = observeopencode.OrderAuthorityPaths(input)
		if err != nil {
			return OrderBinding{}, err
		}
		if scope == target.ScopeGlobal && len(candidates) != 0 {
			input.ConfigRoot = filepath.Dir(candidates[0])
		}
		binding.openCode = observeopencode.OrderInput{Inventory: input, Capability: capability}
	default:
		return OrderBinding{}, fmt.Errorf("unsupported order target %q", admission.Target())
	}
	projections := capability.NativeSequences()
	if len(candidates) != len(projections) {
		return OrderBinding{}, fmt.Errorf("order authority does not cover the admitted sequences")
	}
	for _, path := range candidates {
		authority, err := relationobserve.NewAuthorityPath(path, admission.Target(), scope)
		if err != nil {
			return OrderBinding{}, err
		}
		binding.authority = append(binding.authority, authority)
	}
	if admission.UsesSettingsImage() {
		address, err := aggregate.NewDocumentAddress(admission.Target(), scope, projections[0].Destination())
		if err != nil {
			return OrderBinding{}, err
		}
		binding.shared = address
	}
	return binding, nil
}

// Observe reads the selected host again without selecting a new scope or
// rebuilding desired correlations. A shared image belongs to this generation.
func (binding OrderBinding) Observe(shared *aggregate.Document) (OrderObservation, error) {
	if binding.constraint == nil || (shared != nil && !binding.admission.UsesSettingsImage()) {
		return OrderObservation{}, fmt.Errorf("missing order constraint or unsupported shared observation")
	}
	capability := binding.admission.Capability()
	switch binding.admission.Target() {
	case target.TargetPi:
		input := binding.pi
		if shared != nil {
			input.Document = *shared
		} else {
			inventory, err := observepipackage.ReadSettings(binding.settings)
			if err != nil {
				return OrderObservation{}, err
			}
			input.Document = inventory.Document()
		}
		observation, err := piorder.ReconstructOrder(input)
		if err != nil {
			return OrderObservation{}, err
		}
		return newOrderObservation(capability, []PhysicalOrderObservation{{sequence: observation.Sequence()}}, &observation, nil)
	case target.TargetOpenCode:
		observation, err := observeopencode.ReadOrder(binding.openCode)
		if err != nil {
			return OrderObservation{}, err
		}
		var physical []PhysicalOrderObservation
		for _, document := range observation.Documents() {
			physical = append(physical, PhysicalOrderObservation{sequence: document.Sequence()})
		}
		return newOrderObservation(capability, physical, nil, &observation)
	default:
		return OrderObservation{}, fmt.Errorf("unsupported order target %q", binding.admission.Target())
	}
}

func bindPiOrder(paths daempaths.Paths, locked lock.File, path string, capability profile.ExtensionOrderCapability, constraint hostrelation.RelationOrderConstraint) (piorder.LoadedOrderInput, error) {
	home, err := paths.UserHomeDir()
	if err != nil {
		return piorder.LoadedOrderInput{}, err
	}
	settingsContext, err := extensiontopology.NewLocalSourceContext(filepath.Dir(path), home)
	if err != nil {
		return piorder.LoadedOrderInput{}, err
	}
	commandContext, err := extensiontopology.NewLocalSourceContext(paths.ManifestRoot, home)
	if err != nil {
		return piorder.LoadedOrderInput{}, err
	}
	input := piorder.LoadedOrderInput{
		Scope: capability.Scope(), Capability: capability, SettingsContext: settingsContext, Constraint: constraint,
	}
	for index, member := range constraint.Members() {
		key, err := lockedOrderCorrelation(locked, capability, member)
		if err != nil {
			return piorder.LoadedOrderInput{}, fmt.Errorf("Pi order member[%d]: %w", index, err)
		}
		relation, err := piorder.NewScopedRelation(key, capability.Scope(), commandContext)
		if err != nil {
			return piorder.LoadedOrderInput{}, err
		}
		input.Relations = append(input.Relations, relation)
	}
	return input, nil
}

func newOrderObservation(
	capability profile.ExtensionOrderCapability,
	values []PhysicalOrderObservation,
	piObservation *piorder.OrderObservation,
	openCodeObservation *opencodeorder.OrderObservation,
) (OrderObservation, error) {
	expectedIDs := capability.PhysicalSequenceIDs()
	switch capability.SequenceMembership() {
	case profile.CompleteClassMembership:
		if len(values) != len(expectedIDs) {
			return OrderObservation{}, fmt.Errorf(
				"extension order class %q observed %d physical sequences, want %d",
				capability.ClassID(),
				len(values),
				len(expectedIDs),
			)
		}
	case profile.LoadedClassSubset:
		if len(values) == 0 || len(values) > len(expectedIDs) {
			return OrderObservation{}, fmt.Errorf(
				"extension order class %q observed %d physical sequences outside candidate bound %d",
				capability.ClassID(),
				len(values),
				len(expectedIDs),
			)
		}
	default:
		return OrderObservation{}, fmt.Errorf(
			"extension order class %q has unsupported sequence membership contract %q",
			capability.ClassID(),
			capability.SequenceMembership(),
		)
	}
	physical := append([]PhysicalOrderObservation(nil), values...)
	slices.SortFunc(physical, func(left, right PhysicalOrderObservation) int {
		return cmp.Compare(left.sequence.SequenceID(), right.sequence.SequenceID())
	})
	allowedIDs := make(map[hostrelation.PhysicalSequenceID]struct{}, len(expectedIDs))
	for _, sequenceID := range expectedIDs {
		allowedIDs[sequenceID] = struct{}{}
	}
	for index, observation := range physical {
		if observation.sequence.ClassID() != capability.ClassID() {
			return OrderObservation{}, fmt.Errorf(
				"extension order sequence %q class %q does not match %q",
				observation.sequence.SequenceID(),
				observation.sequence.ClassID(),
				capability.ClassID(),
			)
		}
		if _, admitted := allowedIDs[observation.sequence.SequenceID()]; !admitted {
			return OrderObservation{}, fmt.Errorf(
				"extension order sequence[%d] %q is not an admitted physical candidate",
				index,
				observation.sequence.SequenceID(),
			)
		}
		if index != 0 &&
			physical[index-1].sequence.SequenceID() == observation.sequence.SequenceID() {
			return OrderObservation{}, fmt.Errorf(
				"extension order sequence %q appears more than once",
				observation.sequence.SequenceID(),
			)
		}
	}
	if capability.SequenceMembership() == profile.CompleteClassMembership {
		for index, observation := range physical {
			if observation.sequence.SequenceID() != expectedIDs[index] {
				return OrderObservation{}, fmt.Errorf(
					"extension order sequence[%d] is %q, want %q",
					index,
					observation.sequence.SequenceID(),
					expectedIDs[index],
				)
			}
		}
	}
	if (piObservation == nil) == (openCodeObservation == nil) {
		return OrderObservation{}, fmt.Errorf(
			"extension order class %q requires exactly one host-native observation",
			capability.ClassID(),
		)
	}
	return OrderObservation{
		physical: physical,
		pi:       piObservation,
		openCode: openCodeObservation,
	}, nil
}

func openCodeOrderRelations(
	locked lock.File,
	capability profile.ExtensionOrderCapability,
	constraint hostrelation.RelationOrderConstraint,
) ([]opencodeorder.ScopedRelation, error) {
	relations := make([]opencodeorder.ScopedRelation, 0, len(constraint.Members()))
	for index, member := range constraint.Members() {
		key, err := lockedOrderCorrelation(locked, capability, member)
		if err != nil {
			return nil, fmt.Errorf("OpenCode order member[%d]: %w", index, err)
		}
		relation, err := opencodeorder.NewScopedRelation(key, capability.Scope())
		if err != nil {
			return nil, fmt.Errorf("OpenCode order member[%d]: %w", index, err)
		}
		relations = append(relations, relation)
	}
	return relations, nil
}

func lockedOrderCorrelation(
	locked lock.File,
	capability profile.ExtensionOrderCapability,
	member hostrelation.RelationOrderMember,
) (relationobserve.CorrelationKey, error) {
	contract, present := locked.Locked.Subject(member.Subject())
	if !present {
		return relationobserve.CorrelationKey{}, fmt.Errorf(
			"locked order subject %q is missing",
			member.Subject(),
		)
	}
	identity, admitted, err := durablecarrier.ManagedCarrierIdentityFromLockedRecord(contract)
	if err != nil {
		return relationobserve.CorrelationKey{}, err
	}
	if !admitted {
		return relationobserve.CorrelationKey{}, fmt.Errorf(
			"locked order subject %q is not a managed carrier relation",
			member.Subject(),
		)
	}
	if identity.Carrier().Family() != capability.Carrier() ||
		identity.Scope() != capability.Scope() {
		return relationobserve.CorrelationKey{}, fmt.Errorf(
			"locked order subject %q does not match capability %q/%q",
			member.Subject(),
			capability.Carrier(),
			capability.Scope(),
		)
	}
	return relationobserve.NewCorrelationKey(member.Subject(), identity.ExpectedRelation())
}
