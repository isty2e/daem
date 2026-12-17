package reconcile

import (
	"fmt"
	"os"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

// ManagedPathDecisionKind is the closed reconciliation result for one physical
// managed path occupancy.
type ManagedPathDecisionKind string

const (
	ManagedPathCreate       ManagedPathDecisionKind = "create"
	ManagedPathReplace      ManagedPathDecisionKind = "replace"
	ManagedPathRemove       ManagedPathDecisionKind = "remove"
	ManagedPathHandoff      ManagedPathDecisionKind = "handoff"
	ManagedPathRetireAbsent ManagedPathDecisionKind = "retire_absent"
	ManagedPathRecord       ManagedPathDecisionKind = "record"
	ManagedPathNoOp         ManagedPathDecisionKind = "noop"
	ManagedPathBlocked      ManagedPathDecisionKind = "blocked"
)

type managedPathDecisionClassification struct {
	actionKind   ActionKind
	mutatesHost  bool
	mutatesState bool
}

func (kind ManagedPathDecisionKind) classification() managedPathDecisionClassification {
	switch kind {
	case ManagedPathCreate:
		return managedPathDecisionClassification{
			actionKind: ActionKindCreate, mutatesHost: true, mutatesState: true,
		}
	case ManagedPathReplace:
		return managedPathDecisionClassification{
			actionKind: ActionKindUpdate, mutatesHost: true, mutatesState: true,
		}
	case ManagedPathRemove:
		return managedPathDecisionClassification{
			actionKind: ActionKindDelete, mutatesHost: true, mutatesState: true,
		}
	case ManagedPathHandoff, ManagedPathRecord, ManagedPathRetireAbsent:
		return managedPathDecisionClassification{
			actionKind: ActionKindRecord, mutatesState: true,
		}
	case ManagedPathNoOp:
		return managedPathDecisionClassification{actionKind: ActionKindNoOp}
	case ManagedPathBlocked:
		return managedPathDecisionClassification{actionKind: ActionKindError}
	default:
		panic(fmt.Sprintf("managed path decision kind %q has no classification", kind))
	}
}

// MutatesHost reports whether this decision kind changes host state.
// It panics for unsupported kinds, which must not escape canonical construction.
func (kind ManagedPathDecisionKind) MutatesHost() bool {
	return kind.classification().mutatesHost
}

// MutatesState reports whether this decision kind changes durable managed state.
// It panics for unsupported kinds, which must not escape canonical construction.
func (kind ManagedPathDecisionKind) MutatesState() bool {
	return kind.classification().mutatesState
}

func (kind ManagedPathDecisionKind) actionKind() ActionKind {
	return kind.classification().actionKind
}

// PathUse describes one target at an instruction or copied skill placement.
// Selection, active requests and the installed record are independent.
type PathUse struct {
	Target    target.Target
	Selected  bool
	Requested bool
	Recorded  bool
	Exclusion PathExclusion
}

type PathExclusion string

const (
	ExcludedHere     PathExclusion = "here"     // The excluded recipe resolves here.
	ExcludedRecorded PathExclusion = "recorded" // Only the old association matches.
	ExcludedPossible PathExclusion = "possible" // No recipe rules out this placement.
)

// PathRelease identifies the whole installation or individual setting
// relinquished at a path. It carries no live value or write permission.
type PathRelease struct {
	subject     topology.SubjectID
	scope       target.Scope
	destination output.Destination
	consumers   []target.Target
	hash        artifact.ContentHash
	kind        realization.PathProjectionContentKind
	uses        []PathUse
	setting     *aggregate.ProjectionAddress
}

func NewPathRelease(state durable.ManagedPathState, uses []PathUse) PathRelease {
	return PathRelease{
		subject: state.Subject(), scope: state.Scope(), destination: state.Destination(),
		consumers: state.ConsumerTargets(), hash: state.ContentHash(), kind: state.ContentKind(),
		uses: slices.Clone(uses),
	}
}

func NewSettingRelease(state durable.ManagedAggregateState) PathRelease {
	value := state.Contribution()
	address := value.Address()
	return PathRelease{
		subject: state.Subject(), scope: value.Scope(), destination: value.AggregateRoot(),
		consumers: []target.Target{value.Target()}, setting: &address,
		hash: artifact.HashFileContent([]byte(value.CanonicalContribution())),
	}
}

func (release PathRelease) Subject() topology.SubjectID { return release.subject }

func (release PathRelease) Scope() target.Scope { return release.scope }

func (release PathRelease) Destination() output.Destination { return release.destination }

func (release PathRelease) ConsumerTargets() []target.Target { return slices.Clone(release.consumers) }

func (release PathRelease) ContentHash() artifact.ContentHash { return release.hash }

func (release PathRelease) ContentKind() realization.PathProjectionContentKind { return release.kind }

func (release PathRelease) Uses() []PathUse { return slices.Clone(release.uses) }

func (release PathRelease) Setting() (aggregate.ProjectionAddress, bool) {
	if release.setting == nil {
		return aggregate.ProjectionAddress{}, false
	}
	return *release.setting, true
}

type managedPathDecisionFacts struct {
	script                   *ScriptDecision
	desiredMembers           artifact.TreeMembers
	previousMembers          artifact.TreeMembers
	subject                  topology.SubjectID
	consumerTargets          []target.Target
	moveSources              []topology.SubjectID
	uses, previousUses       []PathUse
	requiresExplicitAdoption bool
	scope                    target.Scope
	destination              output.Destination
	desiredHash              artifact.ContentHash
	liveHash                 artifact.ContentHash
	previousLiveHash         artifact.ContentHash
	contentKind              realization.PathProjectionContentKind
	placementMode            realization.PathProjectionMode
	permissionPolicy         realization.PathPermissionPolicy
	desiredFileMode          os.FileMode
	liveFileMode             os.FileMode
	previous                 *durable.ManagedPathState
	reason                   ActionReason
	detail                   string
}

// ManagedPathDecisionInput carries the facts used to construct one managed-path
// decision. Callers may assemble it incrementally; only successful construction
// admits a canonical decision.
type ManagedPathDecisionInput struct {
	Script                   *ScriptDecision
	DesiredMembers           artifact.TreeMembers
	Kind                     ManagedPathDecisionKind
	Subject                  topology.SubjectID
	ConsumerTargets          []target.Target
	MoveSources              []topology.SubjectID
	Uses, PreviousUses       []PathUse
	RequiresExplicitAdoption bool
	Scope                    target.Scope
	Destination              output.Destination
	DesiredHash              artifact.ContentHash
	LiveHash                 artifact.ContentHash
	ContentKind              realization.PathProjectionContentKind
	PlacementMode            realization.PathProjectionMode
	PermissionPolicy         realization.PathPermissionPolicy
	DesiredFileMode          os.FileMode
	LiveFileMode             os.FileMode
	Previous                 *durable.ManagedPathState
	PreviousObservation      observe.ManagedPathEvidence
	RetiresAbsentPrevious    bool
	Reason                   ActionReason
	Detail                   string
}

type (
	managedPathCreateDecision  struct{ facts managedPathDecisionFacts }
	managedPathReplaceDecision struct {
		facts                 managedPathDecisionFacts
		retiresAbsentPrevious bool
	}
	managedPathRemoveDecision       struct{ facts managedPathDecisionFacts }
	managedPathHandoffDecision      struct{ facts managedPathDecisionFacts }
	managedPathRetireAbsentDecision struct{ facts managedPathDecisionFacts }
	managedPathRecordDecision       struct{ facts managedPathDecisionFacts }
	managedPathNoOpDecision         struct{ facts managedPathDecisionFacts }
	managedPathBlockedDecision      struct{ facts managedPathDecisionFacts }
)

// ManagedPathDecision is a closed union. Exactly one private variant is present.
type ManagedPathDecision struct {
	create       *managedPathCreateDecision
	replace      *managedPathReplaceDecision
	remove       *managedPathRemoveDecision
	handoff      *managedPathHandoffDecision
	retireAbsent *managedPathRetireAbsentDecision
	record       *managedPathRecordDecision
	noOp         *managedPathNoOpDecision
	blocked      *managedPathBlockedDecision
}

// NewManagedPathDecision constructs one validated closed managed-path variant.
func NewManagedPathDecision(input ManagedPathDecisionInput) (ManagedPathDecision, error) {
	previous := input.Previous
	var previousLiveHash artifact.ContentHash
	var previousMembers artifact.TreeMembers
	if previous != nil {
		copy := *previous
		previous = &copy
		previousLiveHash = previous.ContentHash()
		previousMembers = previous.TreeMembers()
	}
	if observed := input.PreviousObservation; observed.Exists() {
		// A retained file is left as observed. Its contents never authorize deletion.
		leavesCopy := previous != nil && previous.RetainsInstallation() &&
			(input.Kind == ManagedPathHandoff || input.Kind == ManagedPathReplace && previous.Destination() != input.Destination)
		if previous == nil || observed.Subject() != previous.Subject() || observed.Destination() != previous.Destination() ||
			observed.WrongKind() != "" || !leavesCopy && !observed.MatchesBaseline(previous.ContentHash()) {
			return ManagedPathDecision{}, fmt.Errorf("previous path observation does not prove the recorded destination and content")
		}
		if leavesCopy {
			previousLiveHash = observed.ContentHash()
		}
		if realization.IsInstalledContentSubject(previous.Subject()) && observed.InstalledHash() != "" {
			previousLiveHash = observed.InstalledHash()
		}
		if members := observed.VerifiedMembers(previous.ContentHash()); members.Known() {
			previousMembers = members
		}
	}
	if input.Kind == ManagedPathRecord && input.ContentKind == realization.PathProjectionDirectory && input.LiveHash != input.DesiredHash {
		observed := input.PreviousObservation
		if previous == nil || !observed.VerifiedMembers(previous.ContentHash()).Known() || observed.InstalledBaseline(previous.ContentHash()) != input.DesiredHash || observed.InstalledHash() != input.LiveHash {
			return ManagedPathDecision{}, fmt.Errorf("recording a partial tree requires matching installed and whole-tree observations")
		}
	}
	facts := managedPathDecisionFacts{
		desiredMembers:  input.DesiredMembers,
		previousMembers: previousMembers,
		subject:         input.Subject,
		consumerTargets: append([]target.Target(nil), input.ConsumerTargets...),
		moveSources:     slices.Clone(input.MoveSources),
		uses:            slices.Clone(input.Uses), previousUses: slices.Clone(input.PreviousUses),
		requiresExplicitAdoption: input.RequiresExplicitAdoption && input.Reason == ReasonUnmanagedOutputExists,
		scope:                    input.Scope,
		destination:              input.Destination,
		desiredHash:              input.DesiredHash,
		liveHash:                 input.LiveHash,
		previousLiveHash:         previousLiveHash,
		contentKind:              input.ContentKind,
		placementMode:            input.PlacementMode,
		permissionPolicy:         input.PermissionPolicy,
		desiredFileMode:          input.DesiredFileMode,
		liveFileMode:             input.LiveFileMode,
		previous:                 previous,
		reason:                   input.Reason,
		detail:                   input.Detail,
	}

	if input.Script != nil {
		s := input.Script.clone()
		facts.script = &s
	}
	var decision ManagedPathDecision
	if input.RetiresAbsentPrevious && input.Kind != ManagedPathReplace {
		return ManagedPathDecision{}, fmt.Errorf("retiring an absent previous destination requires relocation")
	}
	switch input.Kind {
	case ManagedPathCreate:
		decision = ManagedPathDecision{create: &managedPathCreateDecision{facts: facts}}
	case ManagedPathReplace:
		decision = ManagedPathDecision{replace: &managedPathReplaceDecision{facts: facts, retiresAbsentPrevious: input.RetiresAbsentPrevious}}
	case ManagedPathRemove:
		decision = ManagedPathDecision{remove: &managedPathRemoveDecision{facts: facts}}
	case ManagedPathHandoff:
		decision = ManagedPathDecision{handoff: &managedPathHandoffDecision{facts: facts}}
	case ManagedPathRetireAbsent:
		decision = ManagedPathDecision{retireAbsent: &managedPathRetireAbsentDecision{facts: facts}}
	case ManagedPathRecord:
		decision = ManagedPathDecision{record: &managedPathRecordDecision{facts: facts}}
	case ManagedPathNoOp:
		decision = ManagedPathDecision{noOp: &managedPathNoOpDecision{facts: facts}}
	case ManagedPathBlocked:
		decision = ManagedPathDecision{blocked: &managedPathBlockedDecision{facts: facts}}
	default:
		return ManagedPathDecision{}, fmt.Errorf("managed path decision kind %q is unsupported", input.Kind)
	}
	_ = input.Kind.classification()
	if err := validateActionReason(input.Reason); err != nil {
		return ManagedPathDecision{}, fmt.Errorf("managed path decision: %w", err)
	}
	if err := validateManagedPathDecision(decision); err != nil {
		return ManagedPathDecision{}, err
	}
	return decision, nil
}

func newManagedPathCreate(facts managedPathDecisionFacts, reason ActionReason) ManagedPathDecision {
	facts.reason = reason
	return ManagedPathDecision{create: &managedPathCreateDecision{facts: facts}}
}

func newManagedPathRemove(facts managedPathDecisionFacts, reason ActionReason) ManagedPathDecision {
	facts.reason = reason
	return ManagedPathDecision{remove: &managedPathRemoveDecision{facts: facts}}
}

func newManagedPathRecord(facts managedPathDecisionFacts, reason ActionReason, detail string) ManagedPathDecision {
	facts.reason, facts.detail = reason, detail
	return ManagedPathDecision{record: &managedPathRecordDecision{facts: facts}}
}

func newManagedPathNoOp(facts managedPathDecisionFacts, reason ActionReason) ManagedPathDecision {
	facts.reason = reason
	return ManagedPathDecision{noOp: &managedPathNoOpDecision{facts: facts}}
}

func newManagedPathBlocked(facts managedPathDecisionFacts, reason ActionReason, detail string) ManagedPathDecision {
	facts.reason, facts.detail = reason, detail
	return ManagedPathDecision{blocked: &managedPathBlockedDecision{facts: facts}}
}

// BlockSkillRemoval preserves the recorded placement and participants when a
// live membership check contradicts removal or cannot establish absence.
func (decision ManagedPathDecision) BlockSkillRemoval(reason ActionReason) (ManagedPathDecision, error) {
	id, ok := topologyprojection.EntityID(decision.Subject())
	if decision.Kind() != ManagedPathRemove || decision.ContentKind() != realization.PathProjectionDirectory ||
		!ok || !realization.HasDirectPathUses(id) {
		return ManagedPathDecision{}, fmt.Errorf("membership check requires a skill removal")
	}
	switch reason {
	case ReasonStaleLock:
		return newManagedPathBlocked(decision.facts(), reason, "skill returned to a local group; run daem lock before applying"), nil
	case ReasonMissingLiveObservation:
		return newManagedPathBlocked(decision.facts(), reason, "cannot check whether the skill returned; check the local skill group directories"), nil
	default:
		return ManagedPathDecision{}, fmt.Errorf("invalid skill removal block reason %q", reason)
	}
}

func (decision ManagedPathDecision) facts() managedPathDecisionFacts {
	switch {
	case decision.create != nil:
		return decision.create.facts
	case decision.replace != nil:
		return decision.replace.facts
	case decision.remove != nil:
		return decision.remove.facts
	case decision.handoff != nil:
		return decision.handoff.facts
	case decision.retireAbsent != nil:
		return decision.retireAbsent.facts
	case decision.record != nil:
		return decision.record.facts
	case decision.noOp != nil:
		return decision.noOp.facts
	case decision.blocked != nil:
		return decision.blocked.facts
	default:
		return managedPathDecisionFacts{}
	}
}

func (decision ManagedPathDecision) Kind() ManagedPathDecisionKind {
	switch {
	case decision.create != nil:
		return ManagedPathCreate
	case decision.replace != nil:
		return ManagedPathReplace
	case decision.remove != nil:
		return ManagedPathRemove
	case decision.handoff != nil:
		return ManagedPathHandoff
	case decision.retireAbsent != nil:
		return ManagedPathRetireAbsent
	case decision.record != nil:
		return ManagedPathRecord
	case decision.noOp != nil:
		return ManagedPathNoOp
	case decision.blocked != nil:
		return ManagedPathBlocked
	default:
		return ""
	}
}

func (decision ManagedPathDecision) Subject() topology.SubjectID { return decision.facts().subject }
func (decision ManagedPathDecision) ConsumerTargets() []target.Target {
	return append([]target.Target(nil), decision.facts().consumerTargets...)
}

func (decision ManagedPathDecision) Uses() []PathUse { return slices.Clone(decision.facts().uses) }

// PreviousUses is set only for a move that subsumes the previous placement.
func (decision ManagedPathDecision) PreviousUses() []PathUse {
	return slices.Clone(decision.facts().previousUses)
}

func (decision ManagedPathDecision) MoveSources() []topology.SubjectID {
	return slices.Clone(decision.facts().moveSources)
}

func (decision ManagedPathDecision) RequiresExplicitAdoption() bool {
	return decision.facts().requiresExplicitAdoption
}

// PlacementConsumers identifies the consumers of this placement even when
// its last consumer is being retired.
func (decision ManagedPathDecision) PlacementConsumers() []target.Target {
	facts := decision.facts()
	if len(facts.consumerTargets) == 0 && facts.previous != nil {
		return facts.previous.ConsumerTargets()
	}
	return decision.ConsumerTargets()
}

func (decision ManagedPathDecision) Scope() target.Scope { return decision.facts().scope }
func (decision ManagedPathDecision) Destination() output.Destination {
	return decision.facts().destination
}

func (decision ManagedPathDecision) DesiredHash() artifact.ContentHash {
	return decision.facts().desiredHash
}

func (decision ManagedPathDecision) LiveHash() artifact.ContentHash { return decision.facts().liveHash }

func (decision ManagedPathDecision) PreviousLiveHash() artifact.ContentHash {
	return decision.facts().previousLiveHash
}

func (decision ManagedPathDecision) DesiredMembers() artifact.TreeMembers {
	return decision.facts().desiredMembers
}

func (decision ManagedPathDecision) PreviousMembers() artifact.TreeMembers {
	return decision.facts().previousMembers
}

func (decision ManagedPathDecision) ContentKind() realization.PathProjectionContentKind {
	return decision.facts().contentKind
}

func (decision ManagedPathDecision) PlacementMode() realization.PathProjectionMode {
	return decision.facts().placementMode
}

func (decision ManagedPathDecision) PermissionPolicy() realization.PathPermissionPolicy {
	return decision.facts().permissionPolicy
}

func (decision ManagedPathDecision) DesiredFileMode() os.FileMode {
	return decision.facts().desiredFileMode
}

func (decision ManagedPathDecision) LiveFileMode() os.FileMode {
	return decision.facts().liveFileMode
}
func (decision ManagedPathDecision) Reason() ActionReason { return decision.facts().reason }
func (decision ManagedPathDecision) RemovesAdditionalEntries() bool {
	return decision.ContentKind() == realization.PathProjectionDirectory &&
		(decision.Kind() == ManagedPathRemove || (decision.Kind() == ManagedPathReplace && decision.PlacementMode() == realization.PathProjectionCopy))
}

func (decision ManagedPathDecision) Detail() string { return decision.facts().detail }

func (decision ManagedPathDecision) RetiresAbsentPrevious() bool {
	return decision.replace != nil && decision.replace.retiresAbsentPrevious
}

// HandsOffPrevious is a non-deleting departure, including a move to a new script.
func (decision ManagedPathDecision) HandsOffPrevious() bool {
	if decision.Kind() == ManagedPathHandoff {
		return true
	}
	previous, ok := decision.PreviousState()
	return decision.Kind() == ManagedPathReplace && ok && !decision.RetiresAbsentPrevious() && previous.RetainsInstallation() &&
		(previous.Scope() != decision.Scope() || previous.Destination() != decision.Destination())
}

// RetiresLivePath reports when a managed destination will be removed, including
// the old side of a relocation. An absent retirement changes only the record.
func (decision ManagedPathDecision) RetiresLivePath() bool {
	switch decision.Kind() {
	case ManagedPathRemove:
		return true
	case ManagedPathReplace:
		previous, present := decision.PreviousState()
		return present && !previous.RetainsInstallation() && !decision.RetiresAbsentPrevious() &&
			(previous.Scope() != decision.Scope() || previous.Destination() != decision.Destination())
	default:
		return false
	}
}

func (decision ManagedPathDecision) PreviousState() (durable.ManagedPathState, bool) {
	previous := decision.facts().previous
	if previous == nil {
		return durable.ManagedPathState{}, false
	}
	return *previous, true
}

// InvolvesScope reports whether the decision's current or previous physical
// occupancy belongs to scope.
func (decision ManagedPathDecision) InvolvesScope(scope target.Scope) bool {
	if decision.Scope() == scope {
		return true
	}
	previous, present := decision.PreviousState()
	return present && previous.Scope() == scope
}

func (decision ManagedPathDecision) IsBlocked() bool { return decision.Kind() == ManagedPathBlocked }
func (decision ManagedPathDecision) IsNoOp() bool    { return decision.Kind() == ManagedPathNoOp }
func (decision ManagedPathDecision) IsPending() bool { return !decision.IsNoOp() }

func (decision ManagedPathDecision) MutatesHost() bool {
	return decision.Kind().MutatesHost()
}

func (decision ManagedPathDecision) MutatesState() bool {
	return decision.Kind().MutatesState()
}

func validateManagedPathDecision(decision ManagedPathDecision) error {
	variants := 0
	for _, present := range []bool{
		decision.create != nil,
		decision.replace != nil,
		decision.remove != nil,
		decision.handoff != nil,
		decision.retireAbsent != nil,
		decision.record != nil,
		decision.noOp != nil,
		decision.blocked != nil,
	} {
		if present {
			variants++
		}
	}
	if variants != 1 {
		return fmt.Errorf("requires exactly one variant, got %d", variants)
	}

	facts := decision.facts()
	if err := facts.subject.Validate(); err != nil {
		return fmt.Errorf("subject: %w", err)
	}
	if facts.subject.Kind() != topology.SubjectProjection {
		return fmt.Errorf("subject %q is not a projection", facts.subject)
	}
	if _, err := target.ParseScope(string(facts.scope)); err != nil {
		return fmt.Errorf("scope: %w", err)
	}
	if err := facts.destination.ValidateScope(facts.scope); err != nil {
		return fmt.Errorf("destination: %w", err)
	}
	if len(facts.consumerTargets) == 0 && facts.previous == nil {
		return fmt.Errorf("requires a current consumer target or previous managed state")
	}
	seenTargets := make(map[target.Target]struct{}, len(facts.consumerTargets))
	for index, consumer := range facts.consumerTargets {
		parsed, err := target.ParseTarget(string(consumer))
		if err != nil {
			return fmt.Errorf("consumer target[%d]: %w", index, err)
		}
		if _, duplicate := seenTargets[parsed]; duplicate {
			return fmt.Errorf("duplicate consumer target %q", parsed)
		}
		seenTargets[parsed] = struct{}{}
	}
	if facts.previous != nil && facts.previous.Subject() != facts.subject {
		if decision.Kind() != ManagedPathReplace && decision.Kind() != ManagedPathBlocked {
			return fmt.Errorf("cross-subject previous state requires a replace or blocked decision")
		}
		currentEntity, currentEntityBacked := topologyprojection.EntityID(facts.subject)
		previousEntity, previousEntityBacked := topologyprojection.EntityID(facts.previous.Subject())
		if !currentEntityBacked || !previousEntityBacked || currentEntity != previousEntity {
			return fmt.Errorf("cross-subject previous state must belong to the same entity")
		}
		if facts.previous.Scope() == facts.scope && facts.previous.Destination() == facts.destination {
			return fmt.Errorf("cross-subject previous state requires a physical relocation")
		}
		if facts.previous.ContentKind() != facts.contentKind {
			return fmt.Errorf("cross-subject previous state content kind does not match")
		}
		if !slices.Equal(facts.previous.ConsumerTargets(), facts.consumerTargets) {
			return fmt.Errorf("cross-subject previous state consumers do not match")
		}
	}
	if decision.RetiresAbsentPrevious() {
		previous := facts.previous
		script := previous != nil && previous.IsHookAsset() && previous.Subject() == facts.subject && previous.Scope() == facts.scope
		native := previous != nil && aggregate.IsAgentConfigDocumentSubject(facts.subject) &&
			previous.PermissionPolicy() == realization.PathPermissionsExact && len(facts.consumerTargets) == 1 &&
			slices.Equal(previous.ConsumerTargets(), facts.consumerTargets)
		if previous == nil || !native && !script ||
			previous.Scope() == facts.scope && previous.Destination() == facts.destination ||
			previous.ContentKind() != realization.PathProjectionFile || facts.contentKind != previous.ContentKind() ||
			facts.permissionPolicy != previous.PermissionPolicy() || facts.liveHash != "" || facts.liveFileMode != 0 {
			return fmt.Errorf("absent previous destination requires a script or dedicated agent configuration moving to an absent destination")
		}
	}
	if decision.Kind() == ManagedPathHandoff {
		previous := facts.previous
		if previous == nil || !previous.RetainsInstallation() || previous.Scope() != facts.scope || previous.Destination() != facts.destination ||
			len(facts.consumerTargets) != 0 || facts.liveHash != facts.previousLiveHash || facts.contentKind != previous.ContentKind() {
			return fmt.Errorf("handoff requires a retained installation losing its last managed use")
		}
	}
	if decision.Kind() == ManagedPathRemove && facts.previous != nil && facts.previous.RetainsInstallation() {
		return fmt.Errorf("cannot remove a retained installation")
	}
	if decision.Kind() == ManagedPathRetireAbsent {
		previous := facts.previous
		if previous == nil || previous.Subject() != facts.subject ||
			previous.Scope() != facts.scope || previous.Destination() != facts.destination ||
			previous.ContentKind() != facts.contentKind || previous.PermissionPolicy() != facts.permissionPolicy ||
			len(facts.consumerTargets) != 0 ||
			(facts.reason != ReasonRemovedFromManifest && facts.reason != ReasonStateStale) || facts.placementMode != "" ||
			facts.desiredHash != "" || facts.liveHash != "" || facts.desiredFileMode != 0 || facts.liveFileMode != 0 {
			return fmt.Errorf("absent retirement requires a previously managed path and no live or desired image")
		}
	}
	return nil
}
