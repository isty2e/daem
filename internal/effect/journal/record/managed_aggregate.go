package record

import (
	"fmt"
	"os"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

// AggregateMutationKind identifies one physical aggregate journal transition.
type AggregateMutationKind string

const (
	AggregateMutationCreate       AggregateMutationKind = "create"
	AggregateMutationReplace      AggregateMutationKind = "replace"
	AggregateMutationRemove       AggregateMutationKind = "remove"
	AggregateMutationRecord       AggregateMutationKind = "record"
	AggregateMutationRetireAbsent AggregateMutationKind = "retire_absent"
)

// ManagedAggregateMutation is a journal-capture request for one physical
// projection transition. Subject state remains correlated by the full
// statefile before/after snapshots rather than this group-level path row.
type ManagedAggregateMutation struct {
	kind     AggregateMutationKind
	subject  topology.SubjectID
	contract aggregate.ProjectionContract
	before   aggregate.Document
	snapshot aggregate.Snapshot
	expected aggregate.RenderedDocument
	fileMode os.FileMode
}

func validateAggregateProjectionCorrelation(
	subject topology.SubjectID,
	selectedTarget target.Target,
	scope target.Scope,
	destination output.Destination,
	contentPath output.ContentPath,
	contract aggregate.ProjectionContract,
) error {
	if err := aggregate.ValidateSubjectContract(subject, contract); err != nil {
		return fmt.Errorf("aggregate projection subject: %w", err)
	}
	expectedPath, err := contract.Address().LegacyContentPath()
	if err != nil {
		return err
	}
	document := contract.Address().Document()
	if selectedTarget != document.Target() {
		return fmt.Errorf(
			"aggregate projection target %q does not match contract target %q",
			selectedTarget,
			document.Target(),
		)
	}
	if scope != document.Scope() {
		return fmt.Errorf(
			"aggregate projection scope %q does not match contract scope %q",
			scope,
			document.Scope(),
		)
	}
	if destination != document.AggregateRoot() ||
		string(contentPath) != string(expectedPath) {
		return fmt.Errorf(
			"aggregate projection address %q%q does not match contract address %q%q",
			destination,
			contentPath,
			document.AggregateRoot(),
			expectedPath,
		)
	}
	return nil
}

// NewManagedAggregateMutation constructs one validated capture request.
func NewManagedAggregateMutation(
	kind AggregateMutationKind,
	subject topology.SubjectID,
	contract aggregate.ProjectionContract,
	before aggregate.Document,
	snapshot aggregate.Snapshot,
	expected aggregate.RenderedDocument,
	fileMode os.FileMode,
) (ManagedAggregateMutation, error) {
	mutation := ManagedAggregateMutation{
		kind: kind, subject: subject, contract: contract.Clone(), before: before,
		snapshot: snapshot, expected: expected, fileMode: fileMode.Perm(),
	}
	if err := mutation.validate(); err != nil {
		return ManagedAggregateMutation{}, err
	}
	return mutation, nil
}

func (mutation ManagedAggregateMutation) validate() error {
	switch mutation.kind {
	case AggregateMutationCreate, AggregateMutationReplace, AggregateMutationRemove, AggregateMutationRecord, AggregateMutationRetireAbsent:
	default:
		return fmt.Errorf("managed aggregate journal mutation kind %q is unsupported", mutation.kind)
	}
	if err := aggregate.ValidateSubjectContract(mutation.subject, mutation.contract); err != nil {
		return fmt.Errorf("managed aggregate subject contract: %w", err)
	}
	if err := mutation.before.Validate(); err != nil {
		return err
	}
	if mutation.before.Exists() != mutation.snapshot.DocumentExisted() {
		return fmt.Errorf("managed aggregate before document differs from snapshot")
	}
	beforeState, present := mutation.snapshot.State(mutation.contract)
	if !present {
		return fmt.Errorf("managed aggregate snapshot does not cover its contract")
	}
	expectedState, present := mutation.expected.Expected().State(mutation.contract)
	if !present || mutation.expected.Document().Exists() != mutation.expected.Expected().DocumentExisted() {
		return fmt.Errorf("managed aggregate expected document does not cover its contract")
	}
	if mutation.kind == AggregateMutationRetireAbsent {
		if !(beforeState.Absent() || beforeState.EmptyHookContainer()) || !beforeState.SelectedValueEqual(expectedState) {
			return fmt.Errorf("absent aggregate retirement changes the selected value or has live content")
		}
	} else if err := validateAggregateMutationTransition(
		mutation.kind,
		beforeState.Present(),
		expectedState.Present(),
	); err != nil {
		return err
	}
	if !mutation.before.Exists() && mutation.fileMode != 0 {
		return fmt.Errorf("managed aggregate absent before document cannot carry file mode")
	}
	return nil
}

func validateAggregateMutationTransition(kind AggregateMutationKind, beforePresent bool, expectedPresent bool) error {
	valid := false
	switch kind {
	case AggregateMutationCreate:
		valid = !beforePresent && expectedPresent
	case AggregateMutationReplace:
		valid = beforePresent && expectedPresent
	case AggregateMutationRemove:
		valid = beforePresent && !expectedPresent
	case AggregateMutationRecord:
		valid = beforePresent && expectedPresent
	default:
		return fmt.Errorf("managed aggregate journal mutation kind %q is unsupported", kind)
	}
	if !valid {
		return fmt.Errorf(
			"managed aggregate %s mutation has invalid projection transition %t -> %t",
			kind,
			beforePresent,
			expectedPresent,
		)
	}
	return nil
}

func pathMutationFromAggregate(mutation ManagedAggregateMutation) (pathMutation, error) {
	beforeState, _ := mutation.snapshot.State(mutation.contract)
	expectedState, _ := mutation.expected.Expected().State(mutation.contract)
	_, beforeBlocked := beforeState.BlockedBy()
	_, expectedBlocked := expectedState.BlockedBy()
	if beforeBlocked || expectedBlocked {
		return pathMutation{}, fmt.Errorf("legacy aggregate journal cannot encode blocked key observations")
	}

	contentPath, err := mutation.contract.Address().LegacyContentPath()
	if err != nil {
		return pathMutation{}, err
	}
	expectedDocument := mutation.expected.Document()
	expectedPathMode := os.FileMode(0)
	if expectedDocument.Exists() {
		expectedPathMode = mutation.before.ModeForWrite(mutation.fileMode)
	}
	result := pathMutation{
		Kind: CaptureKind(mutation.kind), Subject: mutation.subject,
		Target: mutation.contract.Address().Document().Target(), Scope: mutation.contract.Address().Document().Scope(),
		Destination: mutation.contract.Address().Document().AggregateRoot(),
		ContentPath: output.ContentPath(contentPath),
		LiveExists:  beforeState.Present(), LiveHash: projectionStateHash(beforeState),
		DesiredHash: projectionStateHash(expectedState), ExpectedExists: expectedState.Present(),
		ExpectedPathExists: expectedDocument.Exists(), ExpectedPathMode: expectedPathMode,
		LivePathExists: mutation.before.Exists(), LivePathHash: documentHash(mutation.before, mutation.fileMode),
		LivePathMode:      mutation.fileMode,
		ExpectedPathHash:  documentHash(expectedDocument, expectedPathMode),
		AggregateContract: pointerToAggregateContract(mutation.contract),
		StateIndependent:  true,
	}
	return result, nil
}

func projectionStateHash(state aggregate.ProjectionState) artifact.ContentHash {
	if !state.Present() {
		return ""
	}
	return artifact.HashFileContent([]byte(state.CanonicalProjection()))
}

func documentHash(document aggregate.Document, fileMode os.FileMode) artifact.ContentHash {
	if !document.Exists() {
		return ""
	}
	return artifact.HashFileContentWithExecutable(document.Content(), fileMode.Perm()&0o111 != 0)
}

func pointerToAggregateContract(contract aggregate.ProjectionContract) *aggregate.ProjectionContract {
	copy := contract.Clone()
	return &copy
}

func persistedAggregateContractFromMutation(mutation pathMutation) (*recoveryAggregateContract, error) {
	if mutation.AggregateContract == nil {
		return nil, nil
	}
	return persistedAggregateContract(*mutation.AggregateContract)
}

type recoveryAggregateContract struct {
	PlacementID         string   `json:"placement_id"`
	Target              string   `json:"target"`
	Scope               string   `json:"scope"`
	AggregateRoot       string   `json:"aggregate_root"`
	ContentPath         string   `json:"content_path"`
	MergeUnit           string   `json:"merge_unit"`
	Cardinality         string   `json:"cardinality"`
	SiblingRetention    string   `json:"sibling_retention"`
	SiblingPreservation string   `json:"sibling_preservation"`
	Equivalence         string   `json:"equivalence"`
	CodecContractID     string   `json:"codec_contract_id"`
	ComparedFields      []string `json:"compared_fields,omitempty"`
}

func persistedAggregateContract(contract aggregate.ProjectionContract) (*recoveryAggregateContract, error) {
	address := contract.Address()
	contentPath, err := address.LegacyContentPath()
	if err != nil {
		return nil, err
	}
	document := address.Document()
	return &recoveryAggregateContract{
		PlacementID: address.PlacementID(), Target: string(document.Target()), Scope: string(document.Scope()),
		AggregateRoot: document.AggregateRoot().String(), ContentPath: string(contentPath), MergeUnit: string(address.MergeUnit()),
		Cardinality: string(contract.Cardinality()), SiblingRetention: string(contract.SiblingRetention()),
		SiblingPreservation: string(contract.SiblingPreservation()), Equivalence: string(contract.Equivalence()),
		CodecContractID: string(contract.CodecContractID()), ComparedFields: contract.ComparedFields(),
	}, nil
}

func (persisted recoveryAggregateContract) canonical() (aggregate.ProjectionContract, error) {
	aggregateRoot, err := output.Parse(persisted.AggregateRoot)
	if err != nil {
		return aggregate.ProjectionContract{}, err
	}
	legacyPath, err := aggregate.ParseContentPath(persisted.ContentPath)
	if err != nil {
		return aggregate.ProjectionContract{}, err
	}
	footprint, err := output.FootprintFromLegacy(output.ContentPath(legacyPath))
	if err != nil {
		return aggregate.ProjectionContract{}, err
	}
	return aggregate.NewProjectionContract(aggregate.ProjectionContractInput{
		PlacementID: persisted.PlacementID, Target: target.Target(persisted.Target), Scope: target.Scope(persisted.Scope),
		AggregateRoot: aggregateRoot, Footprint: footprint, MergeUnit: aggregate.MergeUnit(persisted.MergeUnit),
		Cardinality:         aggregate.ContributionCardinality(persisted.Cardinality),
		SiblingRetention:    aggregate.SiblingRetention(persisted.SiblingRetention),
		SiblingPreservation: aggregate.SiblingPreservation(persisted.SiblingPreservation),
		Equivalence:         aggregate.Equivalence(persisted.Equivalence),
		CodecContractID:     aggregate.CodecContractID(persisted.CodecContractID), ComparedFields: persisted.ComparedFields,
	})
}
