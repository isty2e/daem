package readiness

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ConfigurationMode normalizes the locked placement for both named selection
// and reconciliation, including a key declaration with no projections.
func ConfigurationMode(source lock.LockedSubjectContract) (setting.ModeRequest, error) {
	placement, ok := source.AgentConfigPlacement()
	if !ok {
		return setting.ModeRequest{}, fmt.Errorf("configuration source lacks a placement")
	}
	return configurationPlacementRequest(source.EntityID(), placement)
}

func configurationPlacementRequest(id entity.ID, placement configuration.Placement) (setting.ModeRequest, error) {
	doc, err := aggregate.NewDocumentAddress(placement.Target(), placement.Scope(), placement.Destination())
	if err != nil {
		return setting.ModeRequest{}, err
	}
	file, err := aggregate.AgentConfigDocumentSubject(id, doc.Target(), doc.Scope())
	if err != nil {
		return setting.ModeRequest{}, err
	}
	return setting.ModeRequest{File: file, Document: doc, Grammar: placement.Grammar(), Whole: !placement.UsesKeyOwnership()}, nil
}

type nativeConfiguration struct {
	request setting.ModeRequest
	failure setting.Finding
	source  lockobserve.NativeSourceObservation
	keys    []lock.LockedSubjectContract
	values  []aggregate.SubjectContribution
}

func configurationRequest(source lock.LockedSubjectContract, projections []lock.LockedSubjectContract) (nativeConfiguration, error) {
	request, err := ConfigurationMode(source)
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

// Only the declaration establishes a request. Selected source observations
// contribute the locked units and their verification outcome, not membership.
func modeRequests(declarations []agentconfig.Config, configs []nativeConfiguration) ([]setting.ModeRequest, error) {
	observed := make(map[topology.SubjectID]nativeConfiguration, len(configs))
	for _, config := range configs {
		observed[config.request.File] = config
	}
	requests := make([]setting.ModeRequest, 0, len(declarations))
	for _, config := range declarations {
		placement, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{
			Target: config.Target(), Scope: config.Scope(), Path: config.Path(), Ownership: config.Ownership(), Syntax: config.Syntax(),
		})
		if err != nil {
			return nil, err
		}
		request, err := configurationPlacementRequest(config.ID(), placement)
		if err != nil {
			return nil, err
		}
		if facts, ok := observed[request.File]; ok {
			if facts.request.Whole == request.Whole && facts.request.Document == request.Document && facts.request.Grammar == request.Grammar {
				request.Keys = facts.request.Keys
				request.SourceFailure = facts.failure
			} else {
				request.SourceFailure = sourceFailure(reconcile.ReasonStaleLock)
			}
		}
		requests = append(requests, request)
	}
	return requests, nil
}

type nativeModes struct {
	plan       setting.ModePlan
	narrowings map[topology.SubjectID]NativeNarrowingActionInput
}

func (facts nativeAssessmentSources) observeModes(ctx context.Context, before durable.Snapshot, targets reconcile.SelectedTargets, selected reconcile.SelectedProjections, live map[pathRequestKey]observe.ManagedPathEvidence, codecs aggregate.CodecCatalog) (nativeModes, error) {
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

	plan, err := history.Plan(facts.requests, targets, selected)
	if err != nil {
		return nativeModes{}, err
	}
	modes := nativeModes{plan: plan, narrowings: make(map[topology.SubjectID]NativeNarrowingActionInput)}
	sources := make(map[topology.SubjectID]lockobserve.NativeSourceObservation, len(facts.configurations))
	for _, config := range facts.configurations {
		sources[config.request.File] = config.source
	}
	var locations map[aggregate.DocumentAddress]nativeClaimNamespace
	for i := range plan.Conversions {
		item := &plan.Conversions[i]
		if item.Move != nil && item.Move.NoUnits {
			if locations == nil {
				locations = nativeClaimNamespaces(facts.input.Documents)
			}
			if ns := locations[item.Move.Document]; ns != nil {
				item.RequestedGlobal = ns.GlobalLocations()
			}
		}
		if item.Move != nil || item.SourceFailure.Reason != "" {
			continue
		}
		source, present := sources[item.File]
		if !present {
			return nativeModes{}, fmt.Errorf("missing source check for configuration ownership change %q", item.File)
		}
		doc := item.Document
		batch := facts.input.Documents.Evidence()
		if _, unavailable := batch.UnavailableDocument(doc); unavailable || batch.Unlocated(doc) {
			item.Unavailable = true
			continue
		}
		if item.Widening {
			item.Participants, err = facts.ownership.Participants(ctx, doc)
			if err != nil {
				return nativeModes{}, err
			}
			whole, _ := source.WholeProjection()
			item.Desired, err = projection.WholeFileExpectation(source.SourceContract(), whole)
			if err != nil {
				return nativeModes{}, err
			}
			item.Current = live[pathRequestKey{item.File, doc.AggregateRoot()}]
		} else {
			current, _, observed := batch.Document(doc)
			if !observed {
				return nativeModes{}, fmt.Errorf("native narrowing has no retained document observation")
			}
			modes.narrowings[item.File] = NativeNarrowingActionInput{
				Source: source, Baseline: files[item.File], Current: current, DocumentLimits: batch.DocumentLimits(), Codecs: codecs,
			}
		}
	}
	return modes, ctx.Err()
}

func (m nativeModes) renderNarrowings(ctx context.Context, control setting.Control) ([]reconcile.NativeNarrowingAction, error) {
	var actions []reconcile.NativeNarrowingAction
	for _, item := range m.plan.Conversions {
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
	for _, change := range m.plan.Conversions {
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
