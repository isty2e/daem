package statefile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/target"
)

// A nil list is omitted. An explicit empty list records that nothing is outstanding.
type targetList []string

func (list *targetList) UnmarshalJSON(data []byte) error {
	var values []string
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	if values == nil {
		return fmt.Errorf("target list cannot be null")
	}
	*list = values
	return nil
}

func persistedTargets(targets []target.Target) targetList {
	values := make(targetList, len(targets))
	for i, t := range targets {
		values[i] = string(t)
	}
	return values
}

func (list targetList) targets() []target.Target {
	values := make([]target.Target, len(list))
	for i, t := range list {
		values[i] = target.Target(t)
	}
	return values
}

type hookEvidenceDTO struct {
	Substitutions []hookInputDTO `json:"substitutions"`
	Complete      *bool          `json:"complete"`
}

type hookInputDTO struct {
	Subject     subjectDTO `json:"subject"`
	Destination string     `json:"destination"`
}

func persistedHookEvidence(inputs durable.HookInputs) json.RawMessage {
	if !inputs.Recorded() {
		return nil
	}
	complete := inputs.Complete()
	row := hookEvidenceDTO{Complete: &complete, Substitutions: []hookInputDTO{}}
	for _, input := range inputs.Substitutions() {
		row.Substitutions = append(row.Substitutions, hookInputDTO{Subject: persistedSubject(input.Subject), Destination: input.Destination.String()})
	}
	data, _ := json.Marshal(row)
	return data
}

func (codec snapshotCodec) possibleHookInputs(c aggregate.ManagedContribution) ([]realization.HookAssetAddress, error) {
	validator, _ := codec.contributions.Lookup(c.CodecContractID())
	reader, ok := validator.(interface{ RecordedHookCommand(string) (string, error) })
	if !ok {
		return nil, fmt.Errorf("no hook command reader for %q", c.CodecContractID())
	}
	command, err := reader.RecordedHookCommand(c.CanonicalContribution())
	if err != nil {
		return nil, err
	}
	return profile.PossibleHookInputs(command, c.Scope()), nil
}

func (codec snapshotCodec) decodeHookInputs(row json.RawMessage, state durable.ManagedAggregateState) (durable.ManagedAggregateState, error) {
	var record hookEvidenceDTO
	decoder := json.NewDecoder(bytes.NewReader(row))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil {
		return durable.ManagedAggregateState{}, err
	}
	if record.Complete == nil || record.Substitutions == nil {
		return durable.ManagedAggregateState{}, fmt.Errorf("missing hook evidence fields")
	}
	possible, err := codec.possibleHookInputs(state.Contribution())
	if err != nil {
		return durable.ManagedAggregateState{}, err
	}
	confirmed := make([]realization.HookAssetAddress, len(record.Substitutions))
	for i, entry := range record.Substitutions {
		subject, err := entry.Subject.canonical()
		if err != nil {
			return durable.ManagedAggregateState{}, err
		}
		dest, err := output.Parse(entry.Destination)
		if err != nil {
			return durable.ManagedAggregateState{}, err
		}
		confirmed[i] = realization.HookAssetAddress{Subject: subject, Destination: dest}
	}
	inputs, err := (durable.HookInputs{}).Settle(possible, confirmed, !*record.Complete)
	if err != nil {
		return durable.ManagedAggregateState{}, err
	}
	if !inputs.Recorded() || inputs.Complete() != *record.Complete || !slices.Equal(confirmed, inputs.Substitutions()) {
		return durable.ManagedAggregateState{}, fmt.Errorf("redundant or noncanonical hook evidence")
	}
	return state.WithHookInputs(inputs)
}
