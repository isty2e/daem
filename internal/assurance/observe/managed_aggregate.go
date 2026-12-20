package observe

import (
	"fmt"
	"os"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

// AggregateEvidence is one fresh read of a selected aggregate document. It
// carries no desired policy, managed authority, or mutation permission.
type AggregateEvidence struct {
	document aggregate.Document
	snapshot aggregate.Snapshot
	fileMode os.FileMode
}

// DocumentReadUnavailable explains why a document could not supply usable
// evidence. It is not absence, a file image, or path authority.
type DocumentReadUnavailable string

const (
	DocumentAddressUnavailable DocumentReadUnavailable = "cannot establish the configuration document address"
	DocumentOutsideAuthority   DocumentReadUnavailable = "the configuration document is outside the permitted roots"
	DocumentLocationProtected  DocumentReadUnavailable = "the configuration document overlaps reserved host data"
	DocumentProtectionUnknown  DocumentReadUnavailable = "cannot verify the configuration document is outside reserved host data"
	DocumentReadWrongType      DocumentReadUnavailable = "expected a regular configuration file"
	DocumentReadPermission     DocumentReadUnavailable = "cannot open the configuration file for reading"
	DocumentReadMalformed      DocumentReadUnavailable = "expected valid TOML configuration"
)

func (reason DocumentReadUnavailable) Error() string { return string(reason) }

// UnavailableDocumentPrerequisite identifies an unreadable or unparseable
// dependent document, without implying that the aggregate itself was read.
type UnavailableDocumentPrerequisite struct {
	Destination output.Destination
	Reason      DocumentReadUnavailable
}

func (failure UnavailableDocumentPrerequisite) Error() string {
	return fmt.Sprintf("cannot check configuration %q: %s", failure.Destination, failure.Reason)
}

// AggregateObservationFailure keeps failed reads and codec failures distinct.
type AggregateObservationFailure struct {
	document     aggregate.Document
	selection    aggregate.Selection
	codecFailure *aggregate.CodecFailure
	unavailable  DocumentReadUnavailable
	prerequisite output.Destination
}

// AggregateReadFailure keeps the reason and document identity needed for
// reconciliation without exposing the host image or the decoder.
type AggregateReadFailure struct {
	key         aggregate.DocumentCodecKey
	cause       aggregate.CodecFailureReason
	unavailable bool
	existing    bool
}

func (failure AggregateObservationFailure) ReadFailure() AggregateReadFailure {
	return AggregateReadFailure{
		key: failure.DocumentCodecKey(), cause: failure.Reason(), unavailable: failure.ReadUnavailable(),
		existing: failure.codecFailure != nil && failure.document.Exists(),
	}
}

func (f AggregateReadFailure) DocumentCodecKey() aggregate.DocumentCodecKey { return f.key }
func (f AggregateReadFailure) Reason() aggregate.CodecFailureReason         { return f.cause }
func (f AggregateReadFailure) ReadUnavailable() bool                        { return f.unavailable }
func (f AggregateReadFailure) ObservedExisting() bool                       { return f.existing }

// AggregateDocumentTypeError identifies an ordinary output whose final entry
// is not a regular file, without exposing the resolved host path.
type AggregateDocumentTypeError struct {
	Address aggregate.DocumentAddress
}

func (failure *AggregateDocumentTypeError) Error() string {
	return fmt.Sprintf("aggregate destination is not a regular file at %q", failure.Address.AggregateRoot())
}

// AggregatePreconditionEvidence is one fresh observation of a static
// codec-profile operation precondition.
type AggregatePreconditionEvidence struct {
	owner        aggregate.DocumentCodecKey
	precondition aggregate.OperationPrecondition
	satisfied    bool
}

// NewAggregateEvidence constructs one codec-correlated document observation.
func NewAggregateEvidence(
	document aggregate.Document,
	snapshot aggregate.Snapshot,
	fileMode os.FileMode,
) (AggregateEvidence, error) {
	if err := document.Validate(); err != nil {
		return AggregateEvidence{}, err
	}
	selection, err := snapshot.Selection()
	if err != nil {
		return AggregateEvidence{}, fmt.Errorf("aggregate evidence snapshot: %w", err)
	}
	if document.Exists() != snapshot.DocumentExisted() {
		return AggregateEvidence{}, fmt.Errorf("aggregate evidence document presence differs from codec snapshot")
	}
	if document.Exists() {
		if !fileMode.IsRegular() {
			return AggregateEvidence{}, fmt.Errorf("aggregate evidence requires a regular document")
		}
	} else if fileMode != 0 {
		return AggregateEvidence{}, fmt.Errorf("absent aggregate evidence cannot carry file mode")
	}
	if selection.CodecContractID() == "" {
		return AggregateEvidence{}, fmt.Errorf("aggregate evidence codec contract is required")
	}
	return AggregateEvidence{document: document, snapshot: snapshot, fileMode: fileMode}, nil
}

func (evidence AggregateEvidence) Document() aggregate.Document { return evidence.document }
func (evidence AggregateEvidence) Snapshot() aggregate.Snapshot { return evidence.snapshot }
func (evidence AggregateEvidence) FileMode() os.FileMode        { return evidence.fileMode }
func (evidence AggregateEvidence) Address() aggregate.DocumentAddress {
	selection, _ := evidence.snapshot.Selection()
	return selection.DocumentAddress()
}

func (evidence AggregateEvidence) DocumentCodecKey() aggregate.DocumentCodecKey {
	selection, _ := evidence.snapshot.Selection()
	return selection.DocumentCodecKey()
}

// NewAggregateObservationFailure constructs one redaction-safe failed codec
// observation over a complete selection.
func NewAggregateObservationFailure(
	document aggregate.Document,
	selection aggregate.Selection,
	fileMode os.FileMode,
	failure *aggregate.CodecFailure,
) (AggregateObservationFailure, error) {
	if failure == nil {
		return AggregateObservationFailure{}, fmt.Errorf("aggregate observation failure is required")
	}
	if err := document.Validate(); err != nil {
		return AggregateObservationFailure{}, err
	}
	canonicalSelection, err := aggregate.NewSelection(selection.Contracts())
	if err != nil {
		return AggregateObservationFailure{}, err
	}
	if document.Exists() {
		if !fileMode.IsRegular() {
			return AggregateObservationFailure{}, fmt.Errorf("aggregate failed observation requires a regular document")
		}
	} else if fileMode != 0 {
		return AggregateObservationFailure{}, fmt.Errorf("absent aggregate failed observation cannot carry file mode")
	}
	if err := failure.Validate(); err != nil {
		return AggregateObservationFailure{}, err
	}
	copy := *failure
	return AggregateObservationFailure{document: document, selection: canonicalSelection, codecFailure: &copy}, nil
}

// NewUnavailableAggregateObservation records a failed read without inventing a file image.
func NewUnavailableAggregateObservation(selection aggregate.Selection, reason DocumentReadUnavailable) (AggregateObservationFailure, error) {
	switch reason {
	case DocumentReadWrongType, DocumentReadPermission, DocumentReadMalformed, DocumentAddressUnavailable, DocumentLocationProtected, DocumentOutsideAuthority, DocumentProtectionUnknown:
	default:
		return AggregateObservationFailure{}, fmt.Errorf("unsupported document read failure")
	}
	canonical, err := aggregate.NewSelection(selection.Contracts())
	if err != nil {
		return AggregateObservationFailure{}, err
	}
	return AggregateObservationFailure{selection: canonical, unavailable: reason}, nil
}

func NewUnavailableAggregatePrerequisite(selection aggregate.Selection, unavailable UnavailableDocumentPrerequisite) (AggregateObservationFailure, error) {
	if err := unavailable.Destination.Validate(); err != nil {
		return AggregateObservationFailure{}, err
	}
	failure, err := NewUnavailableAggregateObservation(selection, unavailable.Reason)
	if err != nil {
		return AggregateObservationFailure{}, err
	}
	failure.prerequisite = unavailable.Destination
	return failure, nil
}

func (failure AggregateObservationFailure) Address() aggregate.DocumentAddress {
	return failure.selection.DocumentAddress()
}

func (failure AggregateObservationFailure) Document() (aggregate.Document, bool) {
	return failure.document, failure.codecFailure != nil
}

func (failure AggregateObservationFailure) ReadUnavailable() bool { return failure.unavailable != "" }

func (failure AggregateObservationFailure) Selection() aggregate.Selection {
	selection, _ := aggregate.NewSelection(failure.selection.Contracts())
	return selection
}

func (failure AggregateObservationFailure) Reason() aggregate.CodecFailureReason {
	if failure.codecFailure == nil {
		return ""
	}
	return failure.codecFailure.Reason()
}

func (failure AggregateObservationFailure) Location() output.KeyPath {
	if failure.codecFailure == nil {
		return output.KeyPath{}
	}
	return failure.codecFailure.Location()
}

func (failure AggregateObservationFailure) Error() string {
	if failure.codecFailure == nil {
		if failure.prerequisite != (output.Destination{}) {
			return (UnavailableDocumentPrerequisite{Destination: failure.prerequisite, Reason: failure.unavailable}).Error()
		}
		return failure.unavailable.Error()
	}
	return failure.codecFailure.Error()
}

func (failure AggregateObservationFailure) DocumentCodecKey() aggregate.DocumentCodecKey {
	return failure.selection.DocumentCodecKey()
}

// NewAggregatePreconditionEvidence constructs one codec-correlated fresh
// precondition observation.
func NewAggregatePreconditionEvidence(
	owner aggregate.DocumentCodecKey,
	precondition aggregate.OperationPrecondition,
	satisfied bool,
) (AggregatePreconditionEvidence, error) {
	if err := owner.Validate(); err != nil {
		return AggregatePreconditionEvidence{}, fmt.Errorf("aggregate precondition owner: %w", err)
	}
	if err := precondition.Validate(); err != nil {
		return AggregatePreconditionEvidence{}, err
	}
	document := precondition.DocumentAddress()
	if owner.DocumentAddress().Target() != document.Target() || owner.DocumentAddress().Scope() != document.Scope() {
		return AggregatePreconditionEvidence{}, fmt.Errorf("aggregate precondition scope differs from its owner")
	}
	if owner.DocumentAddress() == document {
		return AggregatePreconditionEvidence{}, fmt.Errorf("aggregate precondition must not target its owner document")
	}
	return AggregatePreconditionEvidence{
		owner: owner, precondition: precondition, satisfied: satisfied,
	}, nil
}

func (evidence AggregatePreconditionEvidence) Owner() aggregate.DocumentCodecKey {
	return evidence.owner
}

func (evidence AggregatePreconditionEvidence) Precondition() aggregate.OperationPrecondition {
	return evidence.precondition
}

func (evidence AggregatePreconditionEvidence) Satisfied() bool {
	return evidence.satisfied
}
