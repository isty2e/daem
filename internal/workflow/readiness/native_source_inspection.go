package readiness

import (
	"context"
	"errors"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// Inspection can report a failed source on its dependent outputs. The lock
// identifies those keys but cannot stand in for a verified source.
type nativeSourceInspection struct {
	blocked     map[entity.ID]bool
	failed      []nativeConfiguration
	constraints []projection.AggregateSubjectConstraint
}

func (inspection nativeSourceInspection) verifiable(configs []agentconfig.Config) []agentconfig.Config {
	if len(inspection.blocked) == 0 {
		return configs
	}
	return slices.DeleteFunc(configs, func(config agentconfig.Config) bool {
		return inspection.blocked[config.ID()]
	})
}

func inspectNativeSources(ctx context.Context, input Input, epoch lockobserve.SourceEpoch, before durable.Snapshot, supplies []observe.ExactSupplyObservation) (nativeSourceInspection, error) {
	var inspection nativeSourceInspection
	if input.Context != reconcile.ContextInspect || !input.Lockfile.ContainsAgentConfig() {
		return inspection, nil
	}

	observed := make(map[topology.SubjectID]observe.ExactSupplyObservation, len(supplies))
	for _, supply := range supplies {
		observed[supply.Subject()] = supply
	}

	failures := make(map[entity.ID]reconcile.ActionReason)
	staleKeys := make(map[entity.ID]lockobserve.NativeSourceStaleError)
	for _, config := range input.Environment.ManagedAgentConfigs() {
		source, locked := input.Lockfile.Locked.ExactSupplySubject(config.ID())
		placement, placed := source.AgentConfigPlacement()
		if !locked || !placed || placement.Target() != config.Target() || !input.Selection.Includes(config.Target()) {
			continue
		}
		if placement.UsesKeyOwnership() {
			_, err := epoch.NativeSource(ctx, config)
			var stale lockobserve.NativeSourceStaleError
			switch {
			case ctx.Err() != nil:
				return nativeSourceInspection{}, ctx.Err()
			case errors.As(err, &stale):
				staleKeys[config.ID()] = stale
				failures[config.ID()] = reconcile.ReasonStaleLock
			case err != nil:
				failures[config.ID()] = reconcile.ReasonMissingLiveObservation
			}
			continue
		}
		if fact, ok := observed[source.SubjectID()]; !ok {
			failures[config.ID()] = reconcile.ReasonMissingLiveObservation
		} else if fact.Stale() {
			failures[config.ID()] = reconcile.ReasonStaleLock
		}
	}
	if len(failures) == 0 {
		return inspection, nil
	}

	// A key about to be removed may exist only in State. A new key may
	// exist only in the lock. Neither may be planned from a failed check.
	inspection.blocked = make(map[entity.ID]bool)
	keys := make(map[entity.ID][]lock.LockedSubjectContract)
	subjects := make(map[topology.SubjectID]entity.ID)
	for _, contract := range input.Lockfile.Locked.Subjects() {
		id := contract.EntityID()
		if failures[id] == "" || !input.SelectedProjections.Includes(contract.SubjectID()) {
			continue
		}
		if aggregate.IsAgentConfigDocumentSubject(contract.SubjectID()) {
			inspection.blocked[id] = true
		} else if _, _, key := topologyprojection.AgentConfigKeyIdentity(contract.SubjectID()); key {
			keys[id] = append(keys[id], contract)
			subjects[contract.SubjectID()] = id
		}
	}
	for _, state := range before.ManagedAggregates() {
		id, _, key := topologyprojection.AgentConfigKeyIdentity(state.Subject())
		if key && failures[id] != "" && input.Selection.Includes(state.Contribution().Target()) && input.SelectedProjections.Includes(state.Subject()) {
			subjects[state.Subject()] = id
		}
	}

	for subject, id := range subjects {
		if stale, ok := staleKeys[id]; ok && !stale.AffectsKey(subject) {
			continue
		}
		failure := sourceFailure(failures[id])
		constraint, err := projection.NewAggregateSubjectConstraint(subject, failure.Reason, failure.Detail)
		if err != nil {
			return nativeSourceInspection{}, err
		}
		inspection.constraints = append(inspection.constraints, constraint)
		inspection.blocked[id] = true
	}

	// Only set aside a failed check if a selected output carries it.
	// A previous whole-file baseline can be the last such output.
	for _, state := range before.ManagedPaths() {
		id, ok := topologyprojection.EntityID(state.Subject())
		if ok && failures[id] != "" && input.Selection.IncludesAny(state.ConsumerTargets()) && input.SelectedProjections.Includes(state.Subject()) {
			inspection.blocked[id] = true
		}
	}
	for id := range inspection.blocked {
		source, _ := input.Lockfile.Locked.ExactSupplySubject(id)
		config, err := configurationRequest(source, keys[id])
		if err != nil {
			return nativeSourceInspection{}, err
		}
		config.failure = sourceFailure(failures[id])
		inspection.failed = append(inspection.failed, config)
	}
	return inspection, nil
}

func sourceFailure(reason reconcile.ActionReason) setting.Finding {
	detail := "cannot verify the configuration source"
	if reason == reconcile.ReasonStaleLock {
		detail = "configuration source differs from the lock"
	}
	return setting.Finding{Reason: reason, Detail: detail}
}
