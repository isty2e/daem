package statefile

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	assurancepostcondition "github.com/isty2e/daem/internal/assurance/postcondition"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired/entity"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	pathreferencecodec "github.com/isty2e/daem/internal/encoding/pathreference"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	realizationdelegate "github.com/isty2e/daem/internal/realization/delegate"
	"github.com/isty2e/daem/internal/realization/effectpostcondition"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func (persisted snapshotDocumentDTO[Aggregate]) canonical(version int, codec snapshotCodec) (durable.Snapshot, error) {
	var hookSettings durable.ClaudeHookSettings
	withEvidence := version == hookEvidenceVersion || version == physicalStateVersion
	withRetention := version == retainedAssetSnapshotVersion || withEvidence
	withCodexHome := version == codexHomeSnapshotVersion || withRetention
	withMembers := version == treeMembersSnapshotVersion || withCodexHome
	installed := version == installedSnapshotVersion || withMembers
	if installed {
		version = snapshotV10
		if len(persisted.ClaudeHookSettings) != 0 {
			version = hookPlacementSnapshotVersion
		}
	}
	if version == hookPlacementSnapshotVersion {
		var path string
		if err := json.Unmarshal(persisted.ClaudeHookSettings, &path); err != nil {
			return durable.Snapshot{}, fmt.Errorf("claude_hook_settings: %w", err)
		}
		var err error
		hookSettings, err = durable.NewClaudeHookSettings(path)
		if err != nil {
			return durable.Snapshot{}, err
		}
		version = snapshotV10 // All other fact families retain their v10 grammar.
	} else if len(persisted.ClaudeHookSettings) != 0 {
		return durable.Snapshot{}, fmt.Errorf("statefile v%d cannot select a Claude hook settings file", persisted.Version)
	}
	if persisted.ManagedPaths == nil ||
		persisted.ManagedAggregateBaselines == nil ||
		persisted.PendingCarrierInstalls == nil ||
		persisted.PendingCarrierRemovals == nil ||
		persisted.ManagedCarrierClaims == nil ||
		persisted.DelegateAttempts == nil ||
		persisted.HostRouteAttempts == nil {
		return durable.Snapshot{}, fmt.Errorf(
			"statefile v%d requires every durable fact-family array",
			version,
		)
	}
	if len(persisted.NativeDocumentCommit) != 0 && version != snapshotV10 {
		return durable.Snapshot{}, fmt.Errorf("native document commit requires the current state schema")
	}
	input := durable.SnapshotInput{
		ClaudeHookSettings:     hookSettings,
		ManagedPaths:           make([]durable.ManagedPathState, 0, len(persisted.ManagedPaths)),
		ManagedAggregates:      make([]durable.ManagedAggregateState, 0, len(persisted.ManagedAggregateBaselines)),
		PendingCarrierInstalls: make([]durablecarrier.PendingCarrierInstall, 0, len(persisted.PendingCarrierInstalls)),
		PendingCarrierRemovals: make([]durablecarrier.PendingCarrierRemoval, 0, len(persisted.PendingCarrierRemovals)),
		ManagedCarrierClaims:   make([]durablecarrier.ManagedCarrierClaim, 0, len(persisted.ManagedCarrierClaims)),
		DelegateAttempts:       make([]durableattempt.DelegateAttempt, 0, len(persisted.DelegateAttempts)),
		HostRouteAttempts:      make([]durableattempt.HostRouteAttempt, 0, len(persisted.HostRouteAttempts)),
	}
	if len(persisted.NativeDocumentCommit) != 0 {
		if string(persisted.NativeDocumentCommit) == "null" {
			return durable.Snapshot{}, fmt.Errorf("native document commit must be an unsigned integer")
		}
		if err := json.Unmarshal(persisted.NativeDocumentCommit, &input.NativeDocumentCommit); err != nil {
			return durable.Snapshot{}, fmt.Errorf("native document commit: %w", err)
		}
	}
	retained := false
	for index, row := range persisted.ManagedPaths {
		if row.RetainInstallation != nil {
			if !withRetention || string(row.RetainInstallation) != "true" {
				return durable.Snapshot{}, fmt.Errorf("invalid managed_paths[%d] installation retention for statefile v%d", index, persisted.Version)
			}
			retained = true
		}
		if row.TreeMembers != nil && !withMembers {
			return durable.Snapshot{}, fmt.Errorf("statefile v%d cannot carry installed tree members", persisted.Version)
		}
		if !installed && artifact.ContentHash(row.ContentHash).IsInstalled() {
			return durable.Snapshot{}, fmt.Errorf("statefile v%d cannot carry an installed content hash", persisted.Version)
		}
		state, err := row.canonical()
		if err != nil {
			return durable.Snapshot{}, fmt.Errorf("managed_paths[%d]: %w", index, err)
		}
		input.ManagedPaths = append(input.ManagedPaths, state)
	}
	if withRetention && !withEvidence && !retained {
		return durable.Snapshot{}, fmt.Errorf("statefile v%d requires a retained installation", persisted.Version)
	}
	for index, row := range persisted.ManagedAggregateBaselines {
		state, err := row.canonical()
		if err != nil {
			return durable.Snapshot{}, fmt.Errorf("managed_aggregate_contributions[%d]: %w", index, err)
		}
		if current, ok := any(row).(managedAggregateV10DTO); ok && current.HookAssetEvidence != nil {
			state, err = codec.decodeHookInputs(current.HookAssetEvidence, state)
			if err != nil {
				return durable.Snapshot{}, fmt.Errorf("managed_aggregate_contributions[%d].hook_asset_evidence: %w", index, err)
			}
		}
		input.ManagedAggregates = append(input.ManagedAggregates, state)
	}
	if persisted.OrdinaryCodexHome != nil {
		if !withCodexHome {
			return durable.Snapshot{}, fmt.Errorf("statefile v%d cannot contain an ordinary Codex home", persisted.Version)
		}
		home, err := pathreferencecodec.Decode(*persisted.OrdinaryCodexHome)
		if err != nil {
			return durable.Snapshot{}, fmt.Errorf("ordinary_codex_home: %w", err)
		}
		input.OrdinaryCodexHome = home
	}

	for index, row := range persisted.PendingCarrierInstalls {
		if row.CodexHome != nil && !withCodexHome {
			return durable.Snapshot{}, fmt.Errorf("statefile v%d cannot contain a pending Codex install home", persisted.Version)
		}
		pending, err := row.canonical()
		if err != nil {
			return durable.Snapshot{}, fmt.Errorf("pending_carrier_installs[%d]: %w", index, err)
		}
		input.PendingCarrierInstalls = append(input.PendingCarrierInstalls, pending)
	}
	for index, row := range persisted.PendingCarrierRemovals {
		if row.Claim.CodexHome != nil && !withCodexHome {
			return durable.Snapshot{}, fmt.Errorf("statefile v%d cannot contain a pending Codex removal home", persisted.Version)
		}
		pending, err := row.canonical()
		if err != nil {
			return durable.Snapshot{}, fmt.Errorf("pending_carrier_removals[%d]: %w", index, err)
		}
		input.PendingCarrierRemovals = append(input.PendingCarrierRemovals, pending)
	}
	for index, row := range persisted.ManagedCarrierClaims {
		if row.CodexHome != nil && !withCodexHome {
			return durable.Snapshot{}, fmt.Errorf("statefile v%d cannot contain a Codex claim home", persisted.Version)
		}
		claim, err := row.canonical()
		if err != nil {
			return durable.Snapshot{}, fmt.Errorf("managed_carrier_claims[%d]: %w", index, err)
		}
		input.ManagedCarrierClaims = append(input.ManagedCarrierClaims, claim)
	}
	for index, row := range persisted.DelegateAttempts {
		attempt, err := row.canonical(version)
		if err != nil {
			return durable.Snapshot{}, fmt.Errorf("delegate_attempts[%d]: %w", index, err)
		}
		input.DelegateAttempts = append(input.DelegateAttempts, attempt)
	}
	for index, row := range persisted.HostRouteAttempts {
		attempt, err := row.canonical(version)
		if err != nil {
			return durable.Snapshot{}, fmt.Errorf("host_route_attempts[%d]: %w", index, err)
		}
		input.HostRouteAttempts = append(input.HostRouteAttempts, attempt)
	}
	snapshot, err := durable.NewSnapshot(input)
	if err != nil {
		return durable.Snapshot{}, err
	}
	if persisted.Version != physicalStateVersion && withEvidence != snapshot.HasHookAssetEvidence() {
		return durable.Snapshot{}, fmt.Errorf("hook evidence does not match statefile v%d", persisted.Version)
	}
	if err := codec.validateSnapshotForPersistence(snapshot); err != nil {
		return durable.Snapshot{}, err
	}
	return snapshot, nil
}

func (persisted managedPathDTO) canonical() (durable.ManagedPathState, error) {
	subject, err := persisted.Subject.canonical()
	if err != nil {
		return durable.ManagedPathState{}, err
	}
	current := persisted.PreparedTargets != nil || persisted.LegacyTargets != nil
	if current && (persisted.PreparedTargets == nil || persisted.LegacyTargets == nil || persisted.ConsumerTargets != nil) || !current && len(persisted.ConsumerTargets) == 0 {
		return durable.ManagedPathState{}, fmt.Errorf("expected consumer_targets or both script work arrays")
	}
	if err := requireCanonicalStrings(persisted.ConsumerTargets, "consumer_targets"); err != nil {
		return durable.ManagedPathState{}, err
	}
	consumerTargets := make([]target.Target, 0, len(persisted.ConsumerTargets))
	for _, value := range persisted.ConsumerTargets {
		parsed, err := target.ParseTarget(value)
		if err != nil {
			return durable.ManagedPathState{}, err
		}
		consumerTargets = append(consumerTargets, parsed)
	}
	scope, err := target.ParseScope(persisted.Scope)
	if err != nil {
		return durable.ManagedPathState{}, err
	}
	var fileMode os.FileMode
	if persisted.FileMode != nil {
		fileMode = os.FileMode(*persisted.FileMode)
	}
	destination, err := output.Parse(persisted.Destination)
	if err != nil {
		return durable.ManagedPathState{}, err
	}
	state, err := durable.NewManagedPathState(
		subject,
		consumerTargets,
		scope,
		destination,
		artifact.ContentHash(persisted.ContentHash),
		realization.PathProjectionContentKind(persisted.ContentKind),
		realization.PathPermissionPolicy(persisted.PermissionPolicy),
		fileMode,
	)
	if err != nil {
		return durable.ManagedPathState{}, err
	}
	if current {
		state, err = state.WithHookAssetWork(persisted.PreparedTargets.targets(), persisted.LegacyTargets.targets())
		if err != nil {
			return durable.ManagedPathState{}, err
		}
	}
	if persisted.RetainInstallation != nil {
		state, err = state.RetainInstallation()
		if err != nil {
			return durable.ManagedPathState{}, err
		}
	}
	members, err := artifact.NewTreeMembers(persisted.TreeMembers)
	if err != nil {
		return durable.ManagedPathState{}, err
	}
	return state.WithTreeMembers(members)
}

func (persisted legacyManagedAggregateDTO) canonical() (durable.ManagedAggregateState, error) {
	if _, native := aggregate.AgentConfigSyntaxForCodec(aggregate.CodecContractID(persisted.CodecContractID)); native {
		return durable.ManagedAggregateState{}, fmt.Errorf("native agent-config family requires statefile v10")
	}
	subject, err := persisted.Subject.canonical()
	if err != nil {
		return durable.ManagedAggregateState{}, err
	}
	if err := requireCanonicalStrings(persisted.ComparedFields, "compared_fields"); err != nil {
		return durable.ManagedAggregateState{}, err
	}
	aggregateRoot, err := output.Parse(persisted.AggregateRoot)
	if err != nil {
		return durable.ManagedAggregateState{}, err
	}
	contribution, err := aggregate.NewManagedContributionFromLegacy(aggregate.LegacyManagedContributionInput{
		PlacementID:           persisted.PlacementID,
		Target:                target.Target(persisted.Target),
		Scope:                 target.Scope(persisted.Scope),
		AggregateRoot:         aggregateRoot,
		ContentPath:           persisted.ContentPath,
		MergeUnit:             aggregate.MergeUnit(persisted.MergeUnit),
		Cardinality:           aggregate.ContributionCardinality(persisted.Cardinality),
		SiblingRetention:      aggregate.SiblingRetention(persisted.SiblingRetention),
		SiblingPreservation:   aggregate.SiblingPreservation(persisted.SiblingPreservation),
		Equivalence:           aggregate.Equivalence(persisted.Equivalence),
		CanonicalContribution: persisted.CanonicalContribution,
		CodecContractID:       aggregate.CodecContractID(persisted.CodecContractID),
		ComparedFields:        persisted.ComparedFields,
	})
	if err != nil {
		return durable.ManagedAggregateState{}, err
	}
	return durable.NewManagedAggregateState(subject, contribution)
}

func (persisted stateAuthorityDTO) canonical() (stateauthority.Authority, error) {
	exact, err := pathauthority.NewExact(
		persisted.StatefileAuthority.Key,
		persisted.StatefileAuthority.Witness,
	)
	if err != nil {
		return stateauthority.Authority{}, err
	}
	return stateauthority.New(exact, persisted.ManifestPath)
}

func (persisted managedCarrierIdentityDTO) canonical() (durablecarrier.ManagedCarrierIdentity, error) {
	persistedCarrierSubject, err := persisted.CarrierSubject.canonical()
	if err != nil {
		return durablecarrier.ManagedCarrierIdentity{}, fmt.Errorf("carrier_subject: %w", err)
	}
	carrierFamily, err := desiredextension.ParseCarrier(persisted.CarrierFamily)
	if err != nil {
		return durablecarrier.ManagedCarrierIdentity{}, fmt.Errorf("carrier_family: %w", err)
	}
	selectedTarget, err := target.ParseTarget(persisted.Target)
	if err != nil {
		return durablecarrier.ManagedCarrierIdentity{}, fmt.Errorf("target: %w", err)
	}
	scope, err := target.ParseScope(persisted.Scope)
	if err != nil {
		return durablecarrier.ManagedCarrierIdentity{}, fmt.Errorf("scope: %w", err)
	}
	source, err := desiredextension.NewSourceRef(
		desiredextension.SourceKind(persisted.SourceKind),
		persisted.SourceRef,
	)
	if err != nil {
		return durablecarrier.ManagedCarrierIdentity{}, fmt.Errorf("source: %w", err)
	}
	key, err := desiredextension.NewCarrierKey(
		carrierFamily,
		selectedTarget,
		scope,
		source,
	)
	if err != nil {
		return durablecarrier.ManagedCarrierIdentity{}, err
	}
	carrier, err := extensiontopology.NewCarrier(key)
	if err != nil {
		return durablecarrier.ManagedCarrierIdentity{}, err
	}
	if carrier.SubjectID() != persistedCarrierSubject {
		return durablecarrier.ManagedCarrierIdentity{}, fmt.Errorf(
			"carrier_subject does not match canonical carrier identity",
		)
	}
	relationSubject, err := persisted.RelationSubject.canonical()
	if err != nil {
		return durablecarrier.ManagedCarrierIdentity{}, fmt.Errorf("relation_subject: %w", err)
	}
	subjectKey, err := hostrelation.NewSubjectKey(persisted.RelationSubjectKey)
	if err != nil {
		return durablecarrier.ManagedCarrierIdentity{}, fmt.Errorf("relation_subject_key: %w", err)
	}
	managedKey, err := hostrelation.NewManagedInstanceKey(persisted.ManagedInstanceKey)
	if err != nil {
		return durablecarrier.ManagedCarrierIdentity{}, fmt.Errorf("managed_instance_key: %w", err)
	}
	expected, err := hostrelation.NewExpectedRelation(subjectKey, managedKey)
	if err != nil {
		return durablecarrier.ManagedCarrierIdentity{}, err
	}
	return durablecarrier.NewManagedCarrierIdentity(carrier, relationSubject, expected)
}

func (persisted delegatedRequestDTO) canonical() (realizationdelegate.Request, error) {
	return realizationdelegate.NewRequest(
		persisted.RouteID,
		persisted.AdapterContractVersion,
		persisted.CanonicalRequestHash,
	)
}

func (persisted pendingCarrierInstallDTO) canonical() (durablecarrier.PendingCarrierInstall, error) {
	owner, err := persisted.Owner.canonical()
	if err != nil {
		return durablecarrier.PendingCarrierInstall{}, fmt.Errorf("owner: %w", err)
	}
	identity, err := persisted.Identity.canonical()
	if err != nil {
		return durablecarrier.PendingCarrierInstall{}, fmt.Errorf("identity: %w", err)
	}
	request, err := persisted.InstallRequest.canonical()
	if err != nil {
		return durablecarrier.PendingCarrierInstall{}, fmt.Errorf("install_request: %w", err)
	}
	pending, err := durablecarrier.NewPendingCarrierInstall(owner, identity, request)
	if err != nil || persisted.CodexHome == nil {
		return pending, err
	}
	home, err := pathreferencecodec.Decode(*persisted.CodexHome)
	if err != nil {
		return durablecarrier.PendingCarrierInstall{}, fmt.Errorf("codex_home: %w", err)
	}
	return pending.WithCodexHome(home)
}

func (persisted pendingCarrierRemovalDTO) canonical() (durablecarrier.PendingCarrierRemoval, error) {
	if persisted.EffectPostconditions == nil {
		return durablecarrier.PendingCarrierRemoval{}, fmt.Errorf("effect_postconditions is required")
	}
	if persisted.EffectBaselines == nil {
		return durablecarrier.PendingCarrierRemoval{}, fmt.Errorf("effect_baselines is required")
	}
	claim, err := persisted.Claim.canonical()
	if err != nil {
		return durablecarrier.PendingCarrierRemoval{}, fmt.Errorf("claim: %w", err)
	}
	request, err := persisted.RemoveRequest.canonical()
	if err != nil {
		return durablecarrier.PendingCarrierRemoval{}, fmt.Errorf("remove_request: %w", err)
	}
	effectPostconditions, err := canonicalEffectPostconditionRequirements(
		persisted.EffectPostconditions,
	)
	if err != nil {
		return durablecarrier.PendingCarrierRemoval{}, fmt.Errorf("effect_postconditions: %w", err)
	}
	effectBaselines, err := canonicalEffectBaselines(persisted.EffectBaselines)
	if err != nil {
		return durablecarrier.PendingCarrierRemoval{}, fmt.Errorf("effect_baselines: %w", err)
	}
	return durablecarrier.NewPendingCarrierRemoval(
		claim,
		request,
		effectPostconditions,
		effectBaselines,
	)
}

func (persisted managedCarrierClaimDTO) canonical() (durablecarrier.ManagedCarrierClaim, error) {
	owner, err := persisted.Owner.canonical()
	if err != nil {
		return durablecarrier.ManagedCarrierClaim{}, fmt.Errorf("owner: %w", err)
	}
	identity, err := persisted.Identity.canonical()
	if err != nil {
		return durablecarrier.ManagedCarrierClaim{}, fmt.Errorf("identity: %w", err)
	}
	request, err := persisted.InstallRequest.canonical()
	if err != nil {
		return durablecarrier.ManagedCarrierClaim{}, fmt.Errorf("install_request: %w", err)
	}
	claim, err := durablecarrier.NewManagedCarrierClaim(owner, identity, request, durablecarrier.ClaimProvenance(persisted.Provenance))
	if err != nil {
		return durablecarrier.ManagedCarrierClaim{}, err
	}
	if persisted.CodexHome != nil {
		home, err := pathreferencecodec.Decode(*persisted.CodexHome)
		if err != nil {
			return durablecarrier.ManagedCarrierClaim{}, fmt.Errorf("codex_home: %w", err)
		}
		claim, err = claim.WithCodexHome(home)
		if err != nil {
			return durablecarrier.ManagedCarrierClaim{}, err
		}
	}
	if persisted.PendingPin == nil {
		return claim, nil
	}
	target, err := persisted.PendingPin.Identity.canonical()
	if err != nil {
		return durablecarrier.ManagedCarrierClaim{}, err
	}
	nextRequest, err := persisted.PendingPin.Request.canonical()
	if err != nil {
		return durablecarrier.ManagedCarrierClaim{}, err
	}
	transition, err := durablecarrier.NewPinTransition(claim, target, nextRequest)
	if err != nil {
		return durablecarrier.ManagedCarrierClaim{}, err
	}
	return transition.PendingClaim()
}

func (persisted delegateAttemptDTO) canonical(
	version int,
) (durableattempt.DelegateAttempt, error) {
	subject, err := persisted.Subject.canonical()
	if err != nil {
		return durableattempt.DelegateAttempt{}, err
	}
	selectedTarget, err := target.ParseTarget(persisted.Target)
	if err != nil {
		return durableattempt.DelegateAttempt{}, err
	}
	scope, err := target.ParseScope(persisted.Scope)
	if err != nil {
		return durableattempt.DelegateAttempt{}, err
	}
	observedAt, err := time.Parse(time.RFC3339Nano, persisted.ObservedAt)
	if err != nil {
		return durableattempt.DelegateAttempt{}, fmt.Errorf("observed_at: %w", err)
	}
	attemptObserved, processReason, err := persisted.attemptFacts(version)
	if err != nil {
		return durableattempt.DelegateAttempt{}, err
	}
	return durableattempt.NewDelegateAttempt(durableattempt.DelegateAttemptInput{
		Subject:         subject,
		Target:          selectedTarget,
		Scope:           scope,
		PlanIdentityKey: persisted.PlanIdentityKey,
		ObservedAt:      observedAt,
		Status:          durableattempt.DelegateAttemptStatus(persisted.Status),
		Reason:          durableattempt.DelegateAttemptReason(persisted.Reason),
		AttemptObserved: attemptObserved,
		ProcessReason:   processReason,
		Observation:     observerelation.ObservationSummary(persisted.Observation),
		Postcondition:   observerelation.PostconditionSummary(persisted.Postcondition),
		ExitCode:        cloneOptionalInt(persisted.ExitCode),
		TimedOut:        persisted.TimedOut,
		StdoutTruncated: persisted.StdoutTruncated,
		StderrTruncated: persisted.StderrTruncated,
		Redacted:        persisted.Redacted,
	})
}

func (persisted delegateAttemptDTO) attemptFacts(
	version int,
) (bool, durableattempt.DelegateProcessReason, error) {
	if version == snapshotV10 || version == previousSnapshotVersion {
		if persisted.AttemptObserved == nil {
			return false, "", fmt.Errorf("attempt_observed is required")
		}
		return *persisted.AttemptObserved,
			durableattempt.DelegateProcessReason(persisted.ProcessReason),
			nil
	}
	if version != legacySnapshotVersion {
		return false, "", unsupportedStatefileVersion(version)
	}
	if persisted.AttemptObserved != nil || persisted.ProcessReason != "" {
		return false, "", fmt.Errorf("v8 delegate attempt contains v9 process fields")
	}
	attemptObserved := persisted.Status != string(durableattempt.DelegateStatusBlocked)
	if persisted.Reason == string(durableattempt.DelegateReasonWorkDirAuthority) {
		switch {
		case persisted.TimedOut:
			return attemptObserved, durableattempt.DelegateProcessReasonTimeout, nil
		case persisted.ExitCode != nil && *persisted.ExitCode != 0:
			return attemptObserved, durableattempt.DelegateProcessReasonNonZeroExit, nil
		default:
			return attemptObserved, durableattempt.DelegateProcessReasonNone, nil
		}
	}
	if persisted.Reason == string(durableattempt.DelegateReasonPolicyBlocked) ||
		persisted.Reason == string(durableattempt.DelegateReasonNone) {
		return attemptObserved, durableattempt.DelegateProcessReasonNone, nil
	}
	return attemptObserved, durableattempt.DelegateProcessReason(persisted.Reason), nil
}

func (persisted hostRouteAttemptDTO) canonical(
	version int,
) (durableattempt.HostRouteAttempt, error) {
	if persisted.EffectPostconditions == nil {
		return durableattempt.HostRouteAttempt{}, fmt.Errorf("effect_postconditions is required")
	}
	subject, err := persisted.Subject.canonical()
	if err != nil {
		return durableattempt.HostRouteAttempt{}, err
	}
	selectedTarget, err := target.ParseTarget(persisted.Target)
	if err != nil {
		return durableattempt.HostRouteAttempt{}, err
	}
	scope, err := target.ParseScope(persisted.Scope)
	if err != nil {
		return durableattempt.HostRouteAttempt{}, err
	}
	operation, err := lock.ParseOperationKind(persisted.Operation)
	if err != nil {
		return durableattempt.HostRouteAttempt{}, fmt.Errorf("operation: %w", err)
	}
	observedAt, err := time.Parse(time.RFC3339Nano, persisted.ObservedAt)
	if err != nil {
		return durableattempt.HostRouteAttempt{}, fmt.Errorf("observed_at: %w", err)
	}
	effectPostconditions, err := canonicalEffectPostconditionSummaries(
		persisted.EffectPostconditions,
	)
	if err != nil {
		return durableattempt.HostRouteAttempt{}, fmt.Errorf("effect_postconditions: %w", err)
	}
	return durableattempt.NewHostRouteAttempt(durableattempt.HostRouteAttemptInput{
		Subject:              subject,
		Target:               selectedTarget,
		Scope:                scope,
		Operation:            operation,
		RouteID:              persisted.RouteID,
		RouteRequestHash:     persisted.RouteRequestHash,
		ObservedAt:           observedAt,
		ResultClass:          durableattempt.HostRouteResultClass(persisted.ResultClass),
		Reason:               durableattempt.HostRouteResultReason(persisted.Reason),
		AttemptObserved:      persisted.AttemptObserved,
		AttemptReason:        persisted.canonicalAttemptReason(version),
		Observation:          observerelation.ObservationSummary(persisted.Observation),
		Postcondition:        observerelation.PostconditionSummary(persisted.Postcondition),
		EffectPostconditions: effectPostconditions,
		ExitCode:             cloneOptionalInt(persisted.ExitCode),
		TimedOut:             persisted.TimedOut,
		Redacted:             persisted.Redacted,
	})
}

func (persisted hostRouteAttemptDTO) canonicalAttemptReason(
	version int,
) durableattempt.HostRouteAttemptReason {
	if version == snapshotV10 || version == previousSnapshotVersion {
		return durableattempt.HostRouteAttemptReason(persisted.AttemptReason)
	}
	const retiredWorkDirAuthorityReason = "workdir_authority"
	if persisted.AttemptReason != retiredWorkDirAuthorityReason {
		return durableattempt.HostRouteAttemptReason(persisted.AttemptReason)
	}
	if persisted.TimedOut {
		return durableattempt.HostRouteAttemptReasonTimeout
	}
	if persisted.ExitCode != nil && *persisted.ExitCode != 0 {
		return durableattempt.HostRouteAttemptReasonNonZeroExit
	}
	return durableattempt.HostRouteAttemptReasonNone
}

func canonicalEffectPostconditionRequirements(
	values []string,
) (effectpostcondition.Set, error) {
	requirements := make([]effectpostcondition.Requirement, 0, len(values))
	for _, value := range values {
		requirements = append(
			requirements,
			effectpostcondition.Requirement(value),
		)
	}
	return effectpostcondition.NewSet(requirements)
}

func canonicalEffectPostconditionSummaries(
	values []effectPostconditionSummaryDTO,
) (assurancepostcondition.SummarySet, error) {
	summaries := make([]assurancepostcondition.Summary, 0, len(values))
	for index, value := range values {
		summary, err := assurancepostcondition.NewSummary(
			effectpostcondition.Requirement(value.Requirement),
			assurancepostcondition.SummaryState(value.State),
		)
		if err != nil {
			return assurancepostcondition.SummarySet{}, fmt.Errorf(
				"summary[%d]: %w",
				index,
				err,
			)
		}
		summaries = append(summaries, summary)
	}
	return assurancepostcondition.NewSummarySet(summaries)
}

func (persisted subjectDTO) canonical() (topology.SubjectID, error) {
	return topology.NewSubjectID(
		topology.SubjectKind(persisted.Kind),
		persisted.Namespace,
		persisted.Name,
	)
}

func cloneOptionalInt(value *int) *int {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func requireCanonicalStrings(values []string, field string) error {
	if !sort.StringsAreSorted(values) {
		return fmt.Errorf("%s must be sorted and duplicate-free", field)
	}
	for index := 1; index < len(values); index++ {
		if values[index-1] == values[index] {
			return fmt.Errorf("%s must be sorted and duplicate-free", field)
		}
	}
	return nil
}

func (codec snapshotCodec) validateSnapshotForPersistence(snapshot durable.Snapshot) error {
	if err := codec.contributions.Validate(); err != nil {
		return err
	}
	for index, state := range snapshot.ManagedPaths() {
		entityID, entityBacked := topologyprojection.EntityID(state.Subject())
		if !entityBacked {
			return fmt.Errorf("managed_paths[%d]: managed path state requires entity-backed projection subject identity", index)
		}
		var err error
		if codec.nativeDocuments && entityID.Kind() == entity.KindAgentConfig {
			err = profile.ValidateAgentConfigDocumentOccupancy(state.Subject(), state.ConsumerTargets(), state.Scope(),
				state.Destination(), state.ContentKind(), state.PermissionPolicy(), state.FileMode())
		} else {
			err = profile.ValidateManagedPathOccupancy(entityID, state.Subject().Namespace(), state.ConsumerTargets(),
				state.Scope(), state.Destination().String(), state.ContentKind())
		}
		if err != nil {
			return fmt.Errorf("managed_paths[%d]: managed path occupancy: %w", index, err)
		}
	}
	aggregates := snapshot.ManagedAggregates()
	items := make([]aggregate.SubjectContribution, 0, len(aggregates))
	firstIndexByAddress := make(map[aggregate.ProjectionAddress]int)
	for index, state := range aggregates {
		if inputs := state.HookInputs(); inputs.Recorded() {
			possible, err := codec.possibleHookInputs(state.Contribution())
			if err != nil {
				return err
			}
			checked, err := inputs.Settle(possible, nil, true)
			if err != nil || !inputs.Equal(checked) {
				return fmt.Errorf("managed_aggregate_contributions[%d]: inconsistent hook inputs", index)
			}
		}
		item, err := aggregate.NewSubjectContribution(state.Subject(), state.Contribution())
		if err != nil {
			return fmt.Errorf("managed_aggregate_contributions[%d]: %w", index, err)
		}
		address := state.Contribution().Address()
		if _, exists := firstIndexByAddress[address]; !exists {
			firstIndexByAddress[address] = index
		}
		items = append(items, item)
	}
	sets, err := aggregate.PartitionContributionSets(items)
	if err != nil {
		return fmt.Errorf("managed_aggregate_contributions: %w", err)
	}
	for _, set := range sets {
		if err := codec.contributions.ValidateContributionSet(set); err != nil {
			return fmt.Errorf(
				"managed_aggregate_contributions[%d]: %w",
				firstIndexByAddress[set.Address()],
				err,
			)
		}
	}
	return nil
}
