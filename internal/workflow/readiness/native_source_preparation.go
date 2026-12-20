package readiness

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type nativeConfiguration struct {
	request setting.ModeRequest
	failure setting.Finding
	source  lockobserve.NativeSourceObservation
	keys    []lock.LockedSubjectContract
	values  []aggregate.SubjectContribution
}

func configurationRequest(source lock.LockedSubjectContract, projections []lock.LockedSubjectContract) (nativeConfiguration, error) {
	request, err := projection.ConfigurationMode(source)
	if err != nil {
		return nativeConfiguration{}, err
	}
	config := nativeConfiguration{request: request}
	if !config.request.Whole {
		config.keys = projections
		config.values, err = aggregateContributionsFromContracts(projections)
		if err != nil {
			return nativeConfiguration{}, err
		}
		for _, contract := range projections {
			config.request.Keys = append(config.request.Keys, contract.SubjectID())
		}
	}
	return config, nil
}

func nativeConfigurations(sources []lockobserve.NativeSourceObservation, inspection nativeSourceInspection) ([]nativeConfiguration, error) {
	var configs []nativeConfiguration
	for _, source := range sources {
		config, err := configurationRequest(source.SourceContract(), source.Projections())
		if err != nil {
			return nil, err
		}
		config.source = source
		configs = append(configs, config)
	}
	configs = append(configs, inspection.failed...)
	slices.SortFunc(configs, func(a, b nativeConfiguration) int {
		return topology.CompareSubjectID(a.request.File, b.request.File)
	})
	return configs, nil
}

type nativeModes struct {
	evidence   []setting.ModeEvidence
	narrowings map[topology.SubjectID]NativeNarrowingActionInput
}

func (facts nativeAssessmentSources) observeModes(ctx context.Context, selected reconcile.SelectedProjections, live map[pathRequestKey]observe.ManagedPathEvidence, codecs aggregate.CodecCatalog) (nativeModes, error) {
	batch := facts.input.Documents.Evidence()
	before := batch.BeforeState()
	history := make(setting.ModeHistory)
	files := make(map[topology.SubjectID]durable.ManagedPathState)
	for _, state := range before.ManagedPaths() {
		if !aggregate.IsAgentConfigDocumentSubject(state.Subject()) {
			continue
		}
		if len(state.ConsumerTargets()) != 1 {
			return nativeModes{}, fmt.Errorf("configuration file requires one recorded target")
		}
		doc, err := aggregate.NewDocumentAddress(state.ConsumerTargets()[0], state.Scope(), state.Destination())
		if err != nil {
			return nativeModes{}, err
		}
		history.Record(state.Subject(), doc)
		files[state.Subject()] = state
	}
	for _, state := range before.ManagedAggregates() {
		history.Record(state.Subject(), state.Contribution().Address().Document())
	}

	modes := nativeModes{narrowings: make(map[topology.SubjectID]NativeNarrowingActionInput)}
	for _, config := range facts.configurations {
		change, changing, err := history.Change(config.request, selected)
		if err != nil {
			return nativeModes{}, err
		}
		if !changing {
			continue
		}
		doc := change.Document
		_, unavailable := batch.UnavailableDocument(doc)
		item := setting.ModeEvidence{ModeChange: change, Unavailable: unavailable, SourceFailure: config.failure}
		if unavailable || config.failure.Reason != "" {
			modes.evidence = append(modes.evidence, item)
			continue
		}
		if change.Widening {
			item.Participants, err = facts.ownership.Participants(ctx, doc)
			if err != nil {
				return nativeModes{}, err
			}
			whole, _ := config.source.WholeProjection()
			item.Desired, err = projection.WholeFileExpectation(config.source.SourceContract(), whole)
			if err != nil {
				return nativeModes{}, err
			}
			item.Current = live[pathRequestKey{change.File, doc.AggregateRoot()}]
		} else {
			current, _, observed := batch.Document(doc)
			if !observed {
				return nativeModes{}, fmt.Errorf("native narrowing has no retained document observation")
			}
			modes.narrowings[change.File] = NativeNarrowingActionInput{
				Source: config.source, Baseline: files[change.File], Current: current, DocumentLimits: batch.DocumentLimits(), Codecs: codecs,
			}
		}
		modes.evidence = append(modes.evidence, item)
	}
	return modes, ctx.Err()
}

func (m nativeModes) renderNarrowings(ctx context.Context, control setting.Control) ([]reconcile.NativeNarrowingAction, error) {
	var actions []reconcile.NativeNarrowingAction
	for _, item := range m.evidence {
		if !control.Incorporated(item.File) {
			continue
		}
		action, err := BuildNativeNarrowingAction(ctx, m.narrowings[item.File])
		if err != nil {
			return nil, err
		}
		actions = append(actions, action)
	}
	return actions, ctx.Err()
}

// A converted unit still participates in the control comparison but has
// no ordinary operation in the historical approval fingerprint.
func (m nativeModes) ordinaryObservations(control setting.Control, observations []observe.OwnershipObservation) []observe.OwnershipObservation {
	type unit struct {
		destination output.Destination
		footprint   output.Footprint
	}
	converted := make(map[unit]bool)
	for _, change := range m.evidence {
		dest := change.Document.AggregateRoot()
		if control.Incorporated(change.File) {
			converted[unit{dest, output.WholePathFootprint()}] = true
		}
		for _, key := range change.Keys {
			if control.Incorporated(key.Subject) {
				_, path, _ := topologyprojection.AgentConfigKeyIdentity(key.Subject)
				footprint, _ := output.NewKeyFootprint(path)
				converted[unit{key.Document.AggregateRoot(), footprint}] = true
			}
		}
	}
	return slices.DeleteFunc(observations, func(item observe.OwnershipObservation) bool {
		return converted[unit{item.Destination(), item.Footprint()}]
	})
}
