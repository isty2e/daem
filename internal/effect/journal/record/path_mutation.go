package record

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

type CaptureKind string

const (
	CaptureCreate       CaptureKind = "create"
	CaptureReplace      CaptureKind = "replace"
	CaptureRemove       CaptureKind = "remove"
	CaptureHandoff      CaptureKind = "handoff"
	CaptureRecord       CaptureKind = "record"
	CaptureRetireAbsent CaptureKind = "retire_absent"
)

type previousPathState struct {
	Subject         topology.SubjectID
	Target          target.Target
	ConsumerTargets []target.Target
	Scope           target.Scope
	Destination     output.Destination
	ContentPath     output.ContentPath
	ContentHash     artifact.ContentHash
	ContentKind     realization.PathProjectionContentKind
}

// pathMutation is journal-private normalized capture input. It is not a
// planner or execution authority and cannot escape this package.
type pathMutation struct {
	Kind               CaptureKind
	Subject            topology.SubjectID
	Target             target.Target
	ConsumerTargets    []target.Target
	HookHostTargets    []target.Target
	Scope              target.Scope
	Destination        output.Destination
	ContentPath        output.ContentPath
	DesiredHash        artifact.ContentHash
	ExpectedExists     bool
	ExpectedPathExists bool
	ExpectedPathMode   os.FileMode
	LiveExists         bool
	LiveHash           artifact.ContentHash
	LivePathExists     bool
	LivePathHash       artifact.ContentHash
	LivePathMode       os.FileMode
	ExpectedPathHash   artifact.ContentHash
	ContentKind        realization.PathProjectionContentKind
	PreviousState      *previousPathState
	AggregateContract  *aggregate.ProjectionContract
	StateIndependent   bool
}

// CaptureMutation is an immutable normalized input projection, not host authority.
type CaptureMutation struct {
	facts       pathMutation
	source      aggregate.Document
	initialized bool
}

var errUninitializedCaptureMutation = errors.New("normalized capture mutation is required")

func (mutation CaptureMutation) Validate() error {
	if !mutation.initialized {
		return errUninitializedCaptureMutation
	}
	return nil
}

func ValidateCaptureMutations(mutations []CaptureMutation) error {
	for index, mutation := range mutations {
		if err := mutation.Validate(); err != nil {
			return fmt.Errorf("capture mutation[%d]: %w", index, err)
		}
	}
	return nil
}

func (mutation CaptureMutation) Kind() CaptureKind               { return mutation.facts.Kind }
func (mutation CaptureMutation) Subject() topology.SubjectID     { return mutation.facts.Subject }
func (mutation CaptureMutation) Scope() target.Scope             { return mutation.facts.Scope }
func (mutation CaptureMutation) Destination() output.Destination { return mutation.facts.Destination }

func (mutation CaptureMutation) ContentPath() output.ContentPath { return mutation.facts.ContentPath }

func (mutation CaptureMutation) ContentKind() realization.PathProjectionContentKind {
	return mutation.facts.ContentKind
}

func (mutation CaptureMutation) DesiredHash() artifact.ContentHash { return mutation.facts.DesiredHash }

func (mutation CaptureMutation) ExpectedPathMode() os.FileMode {
	return mutation.facts.ExpectedPathMode
}

func (mutation CaptureMutation) LiveExists() bool               { return mutation.facts.LiveExists }
func (mutation CaptureMutation) LiveHash() artifact.ContentHash { return mutation.facts.LiveHash }
func (mutation CaptureMutation) LivePathExists() bool           { return mutation.facts.LivePathExists }

func (mutation CaptureMutation) LivePathHash() artifact.ContentHash {
	return mutation.facts.LivePathHash
}

func (mutation CaptureMutation) ConsumerTargets() []target.Target {
	return slices.Clone(mutation.facts.ConsumerTargets)
}

func (mutation CaptureMutation) AggregateContract() (aggregate.ProjectionContract, bool) {
	if mutation.facts.AggregateContract == nil {
		return aggregate.ProjectionContract{}, false
	}
	return mutation.facts.AggregateContract.Clone(), true
}

// RetainsAggregateContent identifies a state-only record with an unchanged
// projection, document and mode on both sides of the ordinary journal row.
func (mutation CaptureMutation) RetainsAggregateContent() bool {
	facts := mutation.facts
	return facts.AggregateContract != nil && facts.Kind == CaptureRecord &&
		facts.LiveExists && facts.ExpectedExists && facts.LiveHash == facts.DesiredHash &&
		facts.LivePathExists && facts.ExpectedPathExists && facts.LivePathHash == facts.ExpectedPathHash &&
		facts.LivePathMode == facts.ExpectedPathMode
}

func (mutation CaptureMutation) PreviousSubject() (topology.SubjectID, bool) {
	if mutation.facts.PreviousState == nil {
		return topology.SubjectID{}, false
	}
	return mutation.facts.PreviousState.Subject, true
}

type managedPathMutationFacts struct {
	subject         topology.SubjectID
	consumerTargets []target.Target
	scope           target.Scope
	destination     output.Destination
	desiredHash     artifact.ContentHash
	liveHash        artifact.ContentHash
	contentKind     realization.PathProjectionContentKind
	expectedMode    os.FileMode
	previous        *durable.ManagedPathState
}

type (
	managedPathCreateMutation       struct{ facts managedPathMutationFacts }
	managedPathReplaceMutation      struct{ facts managedPathMutationFacts }
	managedPathRemoveMutation       struct{ facts managedPathMutationFacts }
	managedPathHandoffMutation      struct{ facts managedPathMutationFacts }
	managedPathRetireAbsentMutation struct{ facts managedPathMutationFacts }
	managedPathRecordMutation       struct{ facts managedPathMutationFacts }
)

// ManagedPathMutation is a closed journal-capture request. It describes
// before/expected-after facts; it grants no host mutation authority.
type ManagedPathMutation struct {
	create       *managedPathCreateMutation
	replace      *managedPathReplaceMutation
	remove       *managedPathRemoveMutation
	handoff      *managedPathHandoffMutation
	retireAbsent *managedPathRetireAbsentMutation
	record       *managedPathRecordMutation
	hookHosts    []target.Target
}

func (mutation ManagedPathMutation) Validate() error { return mutation.validate() }

func (mutation ManagedPathMutation) Kind() CaptureKind { return mutation.kind() }

func (mutation ManagedPathMutation) Subject() topology.SubjectID { return mutation.facts().subject }

func (mutation ManagedPathMutation) ConsumerTargets() []target.Target {
	return slices.Clone(mutation.facts().consumerTargets)
}

// WithHookHosts binds the related host conflicts for this script installation.
// An explicit empty set means path-only protection, not a legacy entry.
func (mutation ManagedPathMutation) WithHookHosts(hosts []target.Target) (ManagedPathMutation, error) {
	canonical, err := target.CanonicalSet(hosts)
	if err != nil {
		return ManagedPathMutation{}, err
	}
	facts := mutation.facts()
	if err := validateHookHostTargets(facts.subject, facts.scope, facts.destination.String(), facts.contentKind, canonical); err != nil {
		return ManagedPathMutation{}, err
	}
	mutation.hookHosts = canonical
	return mutation, nil
}

func (mutation ManagedPathMutation) validateForCapture() error {
	if err := mutation.validate(); err != nil {
		return err
	}
	if mutation.hookHosts == nil && isHookAsset(mutation.Subject()) {
		return fmt.Errorf("script journal mutation requires explicit hook hosts")
	}
	return nil
}

func (mutation ManagedPathMutation) Scope() target.Scope { return mutation.facts().scope }

func (mutation ManagedPathMutation) Destination() output.Destination {
	return mutation.facts().destination
}

func (mutation ManagedPathMutation) ContentKind() realization.PathProjectionContentKind {
	return mutation.facts().contentKind
}

func (mutation ManagedPathMutation) ExpectedMode() os.FileMode { return mutation.facts().expectedMode }

func (mutation ManagedPathMutation) DesiredHash() artifact.ContentHash {
	return mutation.facts().desiredHash
}

func (mutation ManagedPathMutation) LiveHash() artifact.ContentHash { return mutation.facts().liveHash }

func (mutation ManagedPathMutation) PreviousState() (durable.ManagedPathState, bool) {
	previous := mutation.facts().previous
	if previous == nil {
		return durable.ManagedPathState{}, false
	}
	return *previous, true
}

func NewManagedPathCreateMutation(
	subject topology.SubjectID,
	consumers []target.Target,
	scope target.Scope,
	destination output.Destination,
	desiredHash artifact.ContentHash,
	contentKind realization.PathProjectionContentKind,
	expectedMode os.FileMode,
	previous *durable.ManagedPathState,
) (ManagedPathMutation, error) {
	facts := newManagedPathMutationFacts(subject, consumers, scope, destination, desiredHash, "", contentKind, expectedMode, previous)
	mutation := ManagedPathMutation{create: &managedPathCreateMutation{facts: facts}}
	return mutation, mutation.validate()
}

func NewManagedPathReplaceMutation(
	subject topology.SubjectID,
	consumers []target.Target,
	scope target.Scope,
	destination output.Destination,
	desiredHash artifact.ContentHash,
	liveHash artifact.ContentHash,
	contentKind realization.PathProjectionContentKind,
	expectedMode os.FileMode,
	previous durable.ManagedPathState,
) (ManagedPathMutation, error) {
	facts := newManagedPathMutationFacts(subject, consumers, scope, destination, desiredHash, liveHash, contentKind, expectedMode, &previous)
	mutation := ManagedPathMutation{replace: &managedPathReplaceMutation{facts: facts}}
	return mutation, mutation.validate()
}

// NewManagedPathDeparture preserves the selected host image when only the
// management record and claim are leaving.
func NewManagedPathDeparture(previous durable.ManagedPathState, liveHash artifact.ContentHash) (ManagedPathMutation, error) {
	if !previous.RetainsInstallation() {
		return NewManagedPathRemoveMutation(previous, liveHash)
	}
	facts := newManagedPathMutationFacts(
		previous.Subject(), previous.ConsumerTargets(), previous.Scope(), previous.Destination(),
		liveHash, liveHash, previous.ContentKind(), 0, &previous,
	)
	mutation := ManagedPathMutation{handoff: &managedPathHandoffMutation{facts: facts}}
	return mutation, mutation.validate()
}

func NewManagedPathRemoveMutation(
	previous durable.ManagedPathState,
	liveHash artifact.ContentHash,
) (ManagedPathMutation, error) {
	facts := newManagedPathMutationFacts(
		previous.Subject(),
		previous.ConsumerTargets(),
		previous.Scope(),
		previous.Destination(),
		previous.ContentHash(),
		liveHash,
		previous.ContentKind(),
		0,
		&previous,
	)
	mutation := ManagedPathMutation{remove: &managedPathRemoveMutation{facts: facts}}
	return mutation, mutation.validate()
}

func NewManagedPathAbsentRetirement(previous durable.ManagedPathState) (ManagedPathMutation, error) {
	facts := newManagedPathMutationFacts(
		previous.Subject(), previous.ConsumerTargets(), previous.Scope(), previous.Destination(),
		"", "", previous.ContentKind(), 0, &previous,
	)
	mutation := ManagedPathMutation{retireAbsent: &managedPathRetireAbsentMutation{facts: facts}}
	return mutation, mutation.validate()
}

func NewManagedPathRecordMutation(
	subject topology.SubjectID,
	consumers []target.Target,
	scope target.Scope,
	destination output.Destination,
	desiredHash artifact.ContentHash,
	liveHash artifact.ContentHash,
	contentKind realization.PathProjectionContentKind,
	expectedMode os.FileMode,
	previous *durable.ManagedPathState,
) (ManagedPathMutation, error) {
	facts := newManagedPathMutationFacts(subject, consumers, scope, destination, desiredHash, liveHash, contentKind, expectedMode, previous)
	mutation := ManagedPathMutation{record: &managedPathRecordMutation{facts: facts}}
	return mutation, mutation.validate()
}

func newManagedPathMutationFacts(
	subject topology.SubjectID,
	consumers []target.Target,
	scope target.Scope,
	destination output.Destination,
	desiredHash artifact.ContentHash,
	liveHash artifact.ContentHash,
	contentKind realization.PathProjectionContentKind,
	expectedMode os.FileMode,
	previous *durable.ManagedPathState,
) managedPathMutationFacts {
	canonical := append([]target.Target(nil), consumers...)
	slices.Sort(canonical)
	var previousCopy *durable.ManagedPathState
	if previous != nil {
		copy := *previous
		previousCopy = &copy
	}
	return managedPathMutationFacts{
		subject: subject, consumerTargets: canonical, scope: scope, destination: destination,
		desiredHash: desiredHash, liveHash: liveHash, contentKind: contentKind,
		expectedMode: expectedMode.Perm(), previous: previousCopy,
	}
}

func (mutation ManagedPathMutation) facts() managedPathMutationFacts {
	switch {
	case mutation.create != nil:
		return mutation.create.facts
	case mutation.replace != nil:
		return mutation.replace.facts
	case mutation.remove != nil:
		return mutation.remove.facts
	case mutation.handoff != nil:
		return mutation.handoff.facts
	case mutation.retireAbsent != nil:
		return mutation.retireAbsent.facts
	case mutation.record != nil:
		return mutation.record.facts
	default:
		return managedPathMutationFacts{}
	}
}

func (mutation ManagedPathMutation) kind() CaptureKind {
	switch {
	case mutation.create != nil:
		return CaptureCreate
	case mutation.replace != nil:
		return CaptureReplace
	case mutation.remove != nil:
		return CaptureRemove
	case mutation.handoff != nil:
		return CaptureHandoff
	case mutation.retireAbsent != nil:
		return CaptureRetireAbsent
	case mutation.record != nil:
		return CaptureRecord
	default:
		return ""
	}
}

func (mutation ManagedPathMutation) validate() error {
	facts := mutation.facts()
	if err := facts.subject.Validate(); err != nil {
		return err
	}
	if facts.subject.Kind() != topology.SubjectProjection {
		return fmt.Errorf("managed path journal mutation requires projection subject")
	}
	if _, err := target.ParseScope(string(facts.scope)); err != nil {
		return err
	}
	if err := facts.destination.ValidateScope(facts.scope); err != nil {
		return fmt.Errorf("managed path journal mutation destination: %w", err)
	}
	if mutation.kind() != CaptureRetireAbsent {
		if err := facts.desiredHash.ValidateManaged(); err != nil {
			return fmt.Errorf("managed path journal mutation desired hash: %w", err)
		}
	}
	if facts.contentKind != realization.PathProjectionFile && facts.contentKind != realization.PathProjectionDirectory {
		return fmt.Errorf("managed path journal mutation content kind %q is not implemented", facts.contentKind)
	}
	if facts.contentKind == realization.PathProjectionDirectory && facts.expectedMode != 0 {
		return fmt.Errorf("managed directory journal mutation must not carry expected file mode")
	}
	if facts.contentKind == realization.PathProjectionFile {
		if mutation.kind() == CaptureRemove && facts.expectedMode != 0 {
			return fmt.Errorf("managed file removal must not carry expected file mode")
		}
		if (mutation.kind() == CaptureCreate || mutation.kind() == CaptureReplace && !facts.desiredHash.IsInstalled()) && facts.expectedMode == 0 {
			return fmt.Errorf("managed file journal mutation requires expected file mode")
		}
	}
	if len(facts.consumerTargets) == 0 {
		if err := validateHookHostTargets(facts.subject, facts.scope, facts.destination.String(), facts.contentKind, nil); err != nil {
			return fmt.Errorf("managed path journal mutation requires consumer targets outside a script placement: %w", err)
		}
	}
	previous := target.Target("")
	for index, consumer := range facts.consumerTargets {
		if _, err := target.ParseTarget(string(consumer)); err != nil {
			return err
		}
		if index > 0 && consumer <= previous {
			return fmt.Errorf("managed path journal mutation consumers must be sorted and duplicate-free")
		}
		previous = consumer
	}
	switch mutation.kind() {
	case CaptureCreate:
		return nil
	case CaptureReplace:
		if facts.previous == nil {
			return fmt.Errorf("managed path replace journal mutation requires previous state and live hash")
		}
		if facts.liveHash == "" {
			return fmt.Errorf("managed path replace journal mutation requires previous state and live hash")
		}
		if err := facts.liveHash.ValidateManaged(); err != nil {
			return fmt.Errorf("managed path replace journal mutation live hash: %w", err)
		}
	case CaptureHandoff:
		if facts.previous == nil || !facts.previous.RetainsInstallation() || facts.liveHash != facts.desiredHash {
			return fmt.Errorf("script handoff requires its retained live baseline")
		}
	case CaptureRemove:
		if facts.previous != nil && facts.previous.RetainsInstallation() {
			return fmt.Errorf("cannot journal deletion of a retained installation")
		}
		if facts.previous == nil {
			return fmt.Errorf("managed path remove journal mutation requires previous state and live hash")
		}
		if facts.liveHash == "" {
			return fmt.Errorf("managed path remove journal mutation requires previous state and live hash")
		}
		if err := facts.liveHash.ValidateManaged(); err != nil {
			return fmt.Errorf("managed path remove journal mutation live hash: %w", err)
		}
	case CaptureRetireAbsent:
		if facts.previous == nil || facts.liveHash != "" || facts.desiredHash != "" || facts.expectedMode != 0 {
			return fmt.Errorf("absent path retirement requires prior management and no live or desired image")
		}
	case CaptureRecord:
		if facts.liveHash == "" {
			return fmt.Errorf("managed path record journal mutation requires live hash")
		}
		if err := facts.liveHash.ValidateManaged(); err != nil {
			return fmt.Errorf("managed path record journal mutation live hash: %w", err)
		}
	default:
		return fmt.Errorf("managed path journal mutation is invalid")
	}
	return nil
}

func pathMutationFromManaged(
	mutation ManagedPathMutation,
	evidence observe.ManagedPathEvidence,
) pathMutation {
	facts := mutation.facts()
	result := pathMutation{
		Kind: mutation.kind(), Subject: facts.subject, ConsumerTargets: slices.Clone(facts.consumerTargets),
		HookHostTargets: slices.Clone(mutation.hookHosts),
		Scope:           facts.scope, Destination: facts.destination, DesiredHash: facts.desiredHash,
		ExpectedExists:   mutation.kind() != CaptureRemove && mutation.kind() != CaptureRetireAbsent,
		ExpectedPathMode: facts.expectedMode,
		LiveExists:       evidence.Exists(), LiveHash: facts.liveHash,
		LivePathExists: evidence.Exists(), LivePathHash: facts.liveHash,
		LivePathMode: evidence.FileMode(),
		ContentKind:  facts.contentKind,
	}
	if mutation.kind() == CaptureHandoff {
		result.ExpectedPathMode = evidence.FileMode()
	}
	if facts.previous != nil {
		result.PreviousState = previousPathStateFromManaged(*facts.previous)
	}
	return result
}

func previousPathStateFromManaged(previous durable.ManagedPathState) *previousPathState {
	return &previousPathState{
		Subject: previous.Subject(), ConsumerTargets: previous.ConsumerTargets(), Scope: previous.Scope(),
		Destination: previous.Destination(), ContentHash: previous.ContentHash(), ContentKind: previous.ContentKind(),
	}
}

func NormalizeCaptureMutations(
	managed []ManagedPathMutation,
	aggregates []ManagedAggregateMutation,
	evidence []observe.ManagedPathEvidence,
) ([]CaptureMutation, error) {
	indexedEvidence, err := managedPathEvidenceByKey(managed, evidence)
	if err != nil {
		return nil, err
	}
	result := make([]CaptureMutation, 0, len(managed)+len(aggregates))
	for _, mutation := range managed {
		facts := mutation.facts()
		result = append(result, CaptureMutation{facts: pathMutationFromManaged(
			mutation,
			indexedEvidence[managedPathEvidenceKey{subject: facts.subject, destination: facts.destination}],
		), initialized: true})
	}
	for index, mutation := range aggregates {
		if err := mutation.validate(); err != nil {
			return nil, fmt.Errorf("managed aggregate journal mutation[%d]: %w", index, err)
		}
		path, err := pathMutationFromAggregate(mutation)
		if err != nil {
			return nil, err
		}
		result = append(result, CaptureMutation{facts: path, source: mutation.before, initialized: true})
	}
	return result, nil
}

type managedPathEvidenceKey struct {
	subject     topology.SubjectID
	destination output.Destination
}

func managedPathEvidenceByKey(
	mutations []ManagedPathMutation,
	evidence []observe.ManagedPathEvidence,
) (map[managedPathEvidenceKey]observe.ManagedPathEvidence, error) {
	indexed := make(map[managedPathEvidenceKey]observe.ManagedPathEvidence, len(evidence))
	for index, item := range evidence {
		key := managedPathEvidenceKey{subject: item.Subject(), destination: item.Destination()}
		if _, duplicate := indexed[key]; duplicate {
			return nil, fmt.Errorf("managed path evidence[%d] duplicates subject/address %q", index, item.Destination())
		}
		indexed[key] = item
	}
	for index, mutation := range mutations {
		if err := mutation.validateForCapture(); err != nil {
			return nil, fmt.Errorf("managed path journal mutation[%d]: %w", index, err)
		}
		facts := mutation.facts()
		item, ok := indexed[managedPathEvidenceKey{subject: facts.subject, destination: facts.destination}]
		if !ok {
			return nil, fmt.Errorf("managed path mutation[%d] lacks exact subject/address evidence for %q", index, facts.destination)
		}
		switch mutation.kind() {
		case CaptureCreate, CaptureRetireAbsent:
			if item.Exists() {
				return nil, fmt.Errorf("managed path mutation[%d] %s expected absent evidence for %q", index, mutation.kind(), facts.destination)
			}
		case CaptureHandoff, CaptureReplace, CaptureRemove, CaptureRecord:
			if !item.Matches(facts.liveHash) {
				return nil, fmt.Errorf(
					"managed path mutation[%d] evidence for %q does not match live hash %q",
					index,
					facts.destination,
					facts.liveHash,
				)
			}
		default:
			return nil, fmt.Errorf("managed path mutation[%d] has invalid kind %q", index, mutation.kind())
		}
	}
	return indexed, nil
}

func targetStrings(values []target.Target) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, string(value))
	}
	return result
}

func captureRecoveryExpectedAfter(
	action pathMutation,
) (recovery.ExpectedPathState, recoveryManagedMembership, error) {
	if action.StateIndependent {
		expected, err := expectedPathStateFromMutation(action)
		return expected, recoveryManagedMembership{Managed: false}, err
	}
	switch action.Kind {
	case CaptureCreate, CaptureReplace, CaptureRecord:
		if action.DesiredHash == "" {
			return recovery.ExpectedPathState{}, recoveryManagedMembership{}, fmt.Errorf("action %q desired hash is required", action.Destination)
		}
		expected, err := expectedPathStateFromMutation(action)
		if err != nil {
			return recovery.ExpectedPathState{}, recoveryManagedMembership{}, err
		}
		return expected, recoveryManagedMembership{
			Managed:     true,
			ContentHash: string(action.DesiredHash),
		}, nil
	case CaptureHandoff, CaptureRemove, CaptureRetireAbsent:
		expected, err := expectedPathStateFromMutation(action)
		if err != nil {
			return recovery.ExpectedPathState{}, recoveryManagedMembership{}, err
		}
		return expected, recoveryManagedMembership{Managed: false}, nil
	default:
		return recovery.ExpectedPathState{}, recoveryManagedMembership{}, fmt.Errorf("action %q kind %q is not recoverable", action.Destination, action.Kind)
	}
}

func expectedPathStateFromMutation(action pathMutation) (recovery.ExpectedPathState, error) {
	if !action.ExpectedExists {
		return recovery.ExpectedPathState{
			Existed:     false,
			PathExisted: action.ExpectedPathExists,
			PathMode:    expectedPermissionMode(action.ExpectedPathExists, action.ExpectedPathMode),
		}, nil
	}
	pathKind, err := expectedPathKindForAction(action)
	if err != nil {
		return recovery.ExpectedPathState{}, err
	}

	return recovery.ExpectedPathState{
		Existed:     true,
		PathExisted: action.ExpectedPathExists,
		PathMode:    expectedPermissionMode(pathKind == recovery.PathKindFile, action.ExpectedPathMode),
		Kind:        pathKind,
		ContentHash: string(expectedPathContentHash(action)),
	}, nil
}

func expectedPathContentHash(action pathMutation) artifact.ContentHash {
	if action.Kind == CaptureRecord && action.ContentKind == realization.PathProjectionDirectory {
		return action.LivePathHash
	}
	return action.DesiredHash
}

func expectedPermissionMode(applies bool, mode os.FileMode) *recovery.PermissionMode {
	if !applies {
		return nil
	}
	return recovery.NewPermissionMode(mode)
}

func expectedPathKindForAction(action pathMutation) (string, error) {
	if action.ContentKind != "" {
		if !action.Subject.IsZero() && (len(action.ConsumerTargets) != 0 || action.HookHostTargets != nil) {
			switch action.ContentKind {
			case realization.PathProjectionFile:
				return recovery.PathKindFile, nil
			case realization.PathProjectionDirectory:
				return recovery.PathKindDirectory, nil
			}
		}
		return "", fmt.Errorf("action %q managed content kind %q is not recoverable", action.Destination, action.ContentKind)
	}
	if !action.Subject.IsZero() {
		return recovery.PathKindFile, nil
	}
	return "", fmt.Errorf("action %q subject is required", action.Destination)
}
