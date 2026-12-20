package statefile

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
)

// PhysicalCodec selects the representation of an actual State file. Its methods
// deliberately do not implement the frozen journal Snapshot codec ports.
type PhysicalCodec struct {
	codec     imageFactCodec
	selection *physicalStateSelection
}

type physicalStateSelection struct {
	before pathauthority.Reference
	after  pathauthority.Reference
}

type imageFactCodec interface {
	physicalImageFacts(context.Context) (snapshotCodec, error)
}

func NewPhysicalCodec(codec durable.SnapshotCodec) (PhysicalCodec, error) {
	facts, ok := codec.(imageFactCodec)
	if !ok {
		return PhysicalCodec{}, fmt.Errorf("State requires a statefile-owned fact codec")
	}
	return PhysicalCodec{codec: facts}, nil
}

func DefaultPhysicalCodec() PhysicalCodec { return PhysicalCodec{codec: Codec{}} }

func (codec PhysicalCodec) IsZero() bool { return codec.codec == nil }

// StatefileReference returns successor lookup evidence, not effect authority.
// Legacy or unobserved physical encodings have no selected reference.
func (codec PhysicalCodec) StatefileReference() pathauthority.Reference {
	if codec.selection == nil {
		return pathauthority.Reference{}
	}
	return codec.selection.after
}

func (codec PhysicalCodec) EncodeState(snapshot durable.Snapshot) ([]byte, error) {
	return codec.encode(snapshot, codec.StatefileReference())
}

func (codec PhysicalCodec) DecodeState(content []byte) (durable.Snapshot, error) {
	if codec.IsZero() {
		return durable.Snapshot{}, fmt.Errorf("physical state codec is required")
	}
	version, err := statefileDocumentVersion(content)
	if err != nil {
		return durable.Snapshot{}, err
	}
	snapshot, ref, err := codec.decode(context.Background(), content, version)
	if err != nil {
		return durable.Snapshot{}, err
	}
	if !codec.admitsReference(ref) {
		return durable.Snapshot{}, fmt.Errorf("statefile reference changed after observation: %w", mutation.StaleSnapshotError{})
	}
	return snapshot, nil
}

func (codec PhysicalCodec) admitsReference(reference pathauthority.Reference) bool {
	return codec.selection == nil || reference.Equal(codec.selection.before) || reference.Equal(codec.selection.after)
}

// ForObservedState keeps the observed physical selection while selecting this
// operation's fact validators. Neither codec implements the journal codec port.
func (codec PhysicalCodec) ForObservedState(observed PhysicalCodec) (PhysicalCodec, error) {
	if codec.IsZero() || observed.IsZero() {
		return PhysicalCodec{}, fmt.Errorf("selected and observed physical codecs are required")
	}
	codec.selection = observed.selection
	return codec, nil
}

// ForDestination selects the successor location for an explicit State transfer.
// Unlocated input stays unlocated; located input does not retain a moved self path.
func (codec PhysicalCodec) ForDestination(observed pathauthority.Reference) (PhysicalCodec, error) {
	if codec.IsZero() || codec.selection == nil {
		return PhysicalCodec{}, fmt.Errorf("observed physical State is required")
	}
	if err := observed.Validate(); err != nil {
		return PhysicalCodec{}, err
	}
	selection := *codec.selection
	if !selection.after.IsZero() {
		reference, err := SelectStatefileReference(selection.after, observed)
		if err != nil {
			return PhysicalCodec{}, err
		}
		selection.after = reference
	}
	codec.selection = &selection
	return codec, nil
}

// SelectStatefileReference retains same-identity recorded spelling. A move to a
// different observed namespace selects fresh evidence, not the old access path.
// The caller owns fresh qualification; references do not grant filesystem access.
func SelectStatefileReference(recorded, observed pathauthority.Reference) (pathauthority.Reference, error) {
	if err := observed.Validate(); err != nil {
		return pathauthority.Reference{}, err
	}
	if !recorded.IsZero() {
		if err := recorded.Validate(); err != nil {
			return pathauthority.Reference{}, err
		}
		if recorded.Identity().Equal(observed.Identity()) {
			return recorded, nil
		}
	}
	return observed, nil
}
