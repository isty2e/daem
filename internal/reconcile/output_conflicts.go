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
	approved HookAssetSettlements,
	paths []observe.ManagedPathEvidence,
) []OutputConflict {
	decisions := result.Decisions()
	if !approved.Empty() {
		decisions = withPendingHookAssetDecisions(decisions, approved, paths)
	}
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

	current := result.hookAssetSettlements(installedAssetUses, nil)
	dependencies := result.conflictDependencies(decisions, desiredHooks, current, approved)
	for index := 0; index < len(pending); index++ {
		for _, dependent := range dependencies[pending[index]] {
			if _, present := held[dependent]; !present {
				held[dependent] = struct{}{}
				pending = append(pending, dependent)
			}
		}
	}

	// A consumer registration is not a file prerequisite. Evaluate its
	// support after all dependent hook writes have been identified.
	withheld := make(map[topology.SubjectID]ManagedPathDecision)
	for _, settlement := range approved.effects {
		if settlement.enrollmentDeferred(held) {
			withheld[settlement.path.Subject()] = settlement.path
		}
	}

	var conflicts []OutputConflict
	for _, decision := range decisions {
		if _, present := held[decision.Subject()]; present {
			dependent := !decision.hasOrdinaryConflict(unavailable)
			if path, ok := decision.ManagedPath(); ok && dependent && path.IsBlocked() {
				// A linked drift cannot turn an ownership or lock failure
				// into a deferrable output conflict.
				return nil
			}
			conflicts = append(conflicts, OutputConflict{Decision: decision, Dependent: dependent})
		} else if path, found := withheld[decision.Subject()]; found {
			conflicts = append(conflicts, OutputConflict{Decision: Decision{managedPath: &path}, Dependent: true})
		}
	}
	return conflicts
}

func withPendingHookAssetDecisions(
	decisions []Decision,
	pending HookAssetSettlements,
	observations []observe.ManagedPathEvidence,
) []Decision {
	positions := make(map[topology.SubjectID]int, len(decisions))
	for index, decision := range decisions {
		positions[decision.Subject()] = index
	}
	bySubject := make(map[topology.SubjectID][]observe.ManagedPathEvidence, len(observations))
	for _, observation := range observations {
		bySubject[observation.Subject()] = append(bySubject[observation.Subject()], observation)
	}

	for _, settlement := range pending.effects {
		subject := settlement.path.Subject()
		index, found := positions[subject]
		if found {
			current, managedPath := decisions[index].ManagedPath()
			if !managedPath || current.IsBlocked() {
				continue
			}
		}
		if blocked, conflict := settlement.noLongerRecordable(bySubject[subject]); conflict {
			decision := Decision{managedPath: &blocked}
			if found {
				decisions[index] = decision
			} else {
				decisions = append(decisions, decision)
			}
		} else if !found {
			// Keep the approved effect available for the deferral report,
			// even when the fresh plan has no action for that path.
			path := settlement.path
			decisions = append(decisions, Decision{managedPath: &path})
		}
	}
	slices.SortStableFunc(decisions, compareDecision)
	return decisions
}

func (result Result) conflictDependencies(
	decisions []Decision,
	desiredHooks topologyhook.Model,
	current, approved HookAssetSettlements,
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

	for _, path := range result.managedPaths {
		for _, source := range path.facts().moveSources {
			couple([]topology.SubjectID{source, path.Subject()})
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
	for _, settlement := range current.effects {
		if settlement.path.recordsOnlyConsumers() {
			consumerRecords[settlement.path.Subject()] = struct{}{}
		}
	}
	for _, settlements := range []HookAssetSettlements{current, approved} {
		for _, settlement := range settlements.effects {
			for _, hook := range settlement.releasing {
				link(hook, settlement.path.Subject())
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
