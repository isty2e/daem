package reconcile

import (
	"slices"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// OutputConflict is an ordinary live conflict or an output that must stay
// unchanged with it. It does not select or authorize a write.
type OutputConflict struct {
	Decision  Decision
	Dependent bool
}

// OutputConflicts returns the decisions that cannot be separated from an
// ordinary output conflict, in the result's display order.
func (result Result) OutputConflicts(
	failures []observe.AggregateObservationFailure,
	desiredHooks topologyhook.Model,
	installedAssetUses HookAssetUses,
) []OutputConflict {
	decisions := result.Decisions()
	unavailable := unavailableConflictDocuments(failures)
	held := make(map[topology.SubjectID]struct{})
	var pending []topology.SubjectID
	for _, decision := range decisions {
		subject := decision.Subject()
		if _, present := held[subject]; !present && decision.hasOrdinaryConflict(unavailable) {
			held[subject] = struct{}{}
			pending = append(pending, subject)
		}
	}
	if len(pending) == 0 {
		return nil
	}

	dependencies := result.conflictDependencies(decisions, desiredHooks, installedAssetUses)
	for index := 0; index < len(pending); index++ {
		for _, dependent := range dependencies[pending[index]] {
			if _, present := held[dependent]; !present {
				held[dependent] = struct{}{}
				pending = append(pending, dependent)
			}
		}
	}
	var conflicts []OutputConflict
	for _, decision := range decisions {
		if _, present := held[decision.Subject()]; present {
			conflicts = append(conflicts, OutputConflict{Decision: decision, Dependent: !decision.hasOrdinaryConflict(unavailable)})
		}
	}
	return conflicts
}

func (result Result) conflictDependencies(
	decisions []Decision,
	desiredHooks topologyhook.Model,
	installedAssetUses HookAssetUses,
) map[topology.SubjectID][]topology.SubjectID {
	dependencies := make(map[topology.SubjectID][]topology.SubjectID)
	link := func(prerequisite, dependent topology.SubjectID) {
		dependencies[prerequisite] = append(dependencies[prerequisite], dependent)
	}
	couple := func(subjects []topology.SubjectID) {
		for index := 1; index < len(subjects); index++ {
			link(subjects[0], subjects[index])
			link(subjects[index], subjects[0])
		}
	}

	for _, document := range result.aggregates {
		_, native := aggregate.AgentConfigSyntaxForCodec(document.CodecContractID())
		var byKey map[output.KeyPath]topology.SubjectID
		if native {
			byKey = make(map[output.KeyPath]topology.SubjectID, len(document.projections))
		}
		for _, projection := range document.projections {
			subjects := projection.Subjects()
			couple(subjects)
			if native {
				byKey[projection.contract.Address().KeyPath()] = subjects[0]
			}
		}
		// An overlapping key transition is one change. Siblings that merely
		// share a document, or an unselected parent, are still independent.
		for key, subject := range byKey {
			for parent, present := key.Parent(); present; parent, present = parent.Parent() {
				if ancestor, selected := byKey[parent]; selected {
					couple([]topology.SubjectID{subject, ancestor})
					break
				}
			}
		}
	}

	type configurationWork struct {
		placement configurationPlacement
		moving    bool
		subjects  []topology.SubjectID
	}
	configs := make(map[string]configurationWork)
	for _, decision := range decisions {
		name, placement, config := decision.configurationPlacement()
		if !config {
			continue
		}
		work := configs[name]
		if len(work.subjects) == 0 {
			work.placement = placement
		}
		work.moving = work.moving || work.placement != placement
		work.subjects = append(work.subjects, decision.Subject())
		configs[name] = work
	}
	for _, work := range configs {
		if work.moving {
			couple(work.subjects)
		}
	}

	// Retirement and dropping a consumer both depend on releasing the
	// installed use. A record-only change does not publish a prerequisite.
	consumerRecords := make(map[topology.SubjectID]struct{})
	for _, path := range result.managedPaths {
		previous, _ := path.PreviousState()
		installed, asset := installedAssetUses[previous.Subject()]
		if !asset {
			continue
		}
		if path.recordsOnlyConsumers() {
			consumerRecords[path.Subject()] = struct{}{}
			consumers := path.ConsumerTargets()
			for _, reference := range installed {
				if !slices.Contains(consumers, reference.Target) {
					link(reference.Hook, path.Subject())
				}
			}
		} else if path.RetiresLivePath() || path.Kind() == ManagedPathRetireAbsent {
			for _, reference := range installed {
				link(reference.Hook, path.Subject())
			}
		}
	}
	for _, decision := range decisions {
		hook, present := decision.Aggregate()
		if !present || hook.IsNoOp() || hook.Kind() == AggregateRemove {
			continue
		}
		for _, asset := range desiredHooks.AssetSubjectsOf(hook.Subject()) {
			if _, recordOnly := consumerRecords[asset]; !recordOnly {
				link(asset, hook.Subject())
			}
		}
	}
	return dependencies
}

type configurationPlacement struct {
	target target.Target
	scope  target.Scope
	path   output.Destination
	whole  bool
}

// configurationPlacement identifies a declaration by its name within the
// agent-config family, independently of its projection's target and mode.
func (decision Decision) configurationPlacement() (string, configurationPlacement, bool) {
	if path, present := decision.ManagedPath(); present {
		if aggregate.IsAgentConfigDocumentSubject(path.Subject()) {
			consumers := path.PlacementConsumers()
			if len(consumers) == 1 {
				id, _ := topologyprojection.EntityID(path.Subject())
				return id.Name(), configurationPlacement{consumers[0], path.Scope(), path.Destination(), true}, true
			}
		}
	} else if value, present := decision.Aggregate(); present {
		if id, _, native := topologyprojection.AgentConfigKeyIdentity(value.Subject()); native {
			return id.Name(), configurationPlacement{value.Target(), value.Scope(), value.Destination(), false}, true
		}
	}
	return "", configurationPlacement{}, false
}

func unavailableConflictDocuments(failures []observe.AggregateObservationFailure) map[aggregate.DocumentCodecKey]struct{} {
	unavailable := make(map[aggregate.DocumentCodecKey]struct{})
	for _, failure := range failures {
		switch failure.Reason() {
		case aggregate.CodecFailureDocumentMalformed, aggregate.CodecFailureDuplicateKey,
			aggregate.CodecFailureSelectedShapeUnsupported, aggregate.CodecFailurePreservationUndefined:
		default:
			if !failure.ReadUnavailable() {
				continue
			}
		}
		unavailable[failure.DocumentCodecKey()] = struct{}{}
	}
	return unavailable
}

func (decision Decision) hasOrdinaryConflict(unavailable map[aggregate.DocumentCodecKey]struct{}) bool {
	if path, present := decision.ManagedPath(); present {
		return path.IsBlocked() && path.Reason().isOrdinaryOutputConflict()
	}
	value, present := decision.Aggregate()
	if !present || !value.IsBlocked() {
		return false
	}
	if value.Reason().isOrdinaryOutputConflict() {
		return true
	}
	if value.Reason() != ReasonMissingLiveObservation && value.Reason() != ReasonInvalidDesiredState {
		return false
	}
	contract := value.delta.contract
	key, err := aggregate.NewDocumentCodecKey(contract.Address().Document(), contract.CodecContractID())
	if err != nil {
		return false
	}
	_, blocked := unavailable[key]
	return blocked
}

func (reason ActionReason) isOrdinaryOutputConflict() bool {
	switch reason {
	case ReasonDriftedOutput, ReasonMissingOutput, ReasonUnmanagedOutputExists, ReasonWrongOutputKind, ReasonHookAssetInUse:
		return true
	default:
		return false
	}
}
