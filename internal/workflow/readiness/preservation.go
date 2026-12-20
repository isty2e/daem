package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/topology"
)

type configurationInputs struct {
	members      setting.InvocationMembers
	recorded     []aggregate.DocumentAddress
	wholeSources []lock.LockedSubjectContract
}

// The source association is for publishing the exact admitted whole-file
// projection. Protection decisions only use the normalized member facts.
func invocationMembers(ctx context.Context, before durable.Snapshot, configs []nativeConfiguration) (configurationInputs, error) {
	var facts configurationInputs
	members := setting.InvocationMembers{
		RecordedFiles: make(map[topology.SubjectID]durable.ManagedPathState),
		RecordedKeys:  make(map[topology.SubjectID]setting.ProtectedKey),
	}
	for _, file := range before.ManagedPaths() {
		if err := ctx.Err(); err != nil {
			return configurationInputs{}, err
		}
		for _, consumer := range file.ConsumerTargets() {
			address, err := aggregate.NewDocumentAddress(consumer, file.Scope(), file.Destination())
			if err != nil {
				return configurationInputs{}, err
			}
			facts.recorded = append(facts.recorded, address)
		}
		if aggregate.IsAgentConfigDocumentSubject(file.Subject()) {
			members.RecordedFiles[file.Subject()] = file
		}
	}
	for _, key := range before.ManagedAggregates() {
		if err := ctx.Err(); err != nil {
			return configurationInputs{}, err
		}
		value := key.Contribution()
		facts.recorded = append(facts.recorded, value.Address().Document())
		if syntax, native := aggregate.AgentConfigSyntaxForCodec(value.CodecContractID()); native {
			members.RecordedKeys[key.Subject()] = setting.ProtectedKey{Value: value, Grammar: configuration.Grammar(syntax)}
		}
	}
	for _, config := range configs {
		if err := ctx.Err(); err != nil {
			return configurationInputs{}, err
		}
		if config.failure.Reason != "" {
			continue
		}
		if config.request.Whole {
			file, whole, err := config.source.DesiredWholeState()
			if err != nil {
				return configurationInputs{}, err
			}
			if !whole {
				return configurationInputs{}, fmt.Errorf("configuration file has no verified whole source")
			}
			members.Files = append(members.Files, file)
			facts.wholeSources = append(facts.wholeSources, config.source.SourceContract())
			continue
		}
		members.Keys = append(members.Keys, setting.KeyRequest{
			File: config.request.File, Document: config.request.Document,
			Grammar: config.request.Grammar, Values: config.values,
		})
	}
	facts.members = members
	return facts, ctx.Err()
}

func (assessment *Assessment) bindNativeDocuments(ctx context.Context, input *NativeAssessmentInput, configs []nativeConfiguration) error {
	facts, err := invocationMembers(ctx, assessment.CurrentState, configs)
	if err != nil {
		return err
	}
	assessment.WholeSources = facts.wholeSources
	assessment.Preservation, err = facts.members.AfterPrefix(assessment.Reconciliation.NativeNarrowings())
	if err != nil || input == nil || input.Documents == nil {
		return err
	}
	var groups [][]aggregate.DocumentAddress
	for _, location := range input.Documents.Evidence().Locations() {
		groups = append(groups, location.Addresses())
	}
	assessment.Documents, err = setting.AssessDocuments(ctx, groups, facts.recorded, assessment.Reconciliation)
	if err != nil || !assessment.UsesNativeDocuments() || assessment.Reconciliation.HasErrors() {
		return err
	}
	assessment.Sequences, err = assessment.documentSequences()
	return err
}

// UsesNativeDocuments includes unchanged participants that still need
// protection or a registration when another output changes.
func (assessment Assessment) UsesNativeDocuments() bool {
	return assessment.Preservation.Participates() || assessment.Reconciliation.ContainsAgentConfig()
}

// RefreshPreservation requires current settlement before it can expose the
// same preservation contract Apply uses after its positive prefix.
func RefreshPreservation(ctx context.Context, input NativeAssessmentInput, sources []lockobserve.NativeSourceObservation) (setting.Preservation, error) {
	if input.Documents == nil {
		return setting.Preservation{}, fmt.Errorf("refresh requires its retained settings observation")
	}
	configs, err := nativeConfigurations(sources, nativeSourceInspection{})
	if err != nil {
		return setting.Preservation{}, err
	}
	evidence := input.Documents.Evidence()
	facts, err := invocationMembers(ctx, evidence.BeforeState(), configs)
	if err != nil {
		return setting.Preservation{}, err
	}
	members := facts.members
	matching := make(map[topology.SubjectID]bool)
	for subject, file := range members.RecordedFiles {
		for _, consumer := range file.ConsumerTargets() {
			alias, err := aggregate.NewDocumentAddress(consumer, file.Scope(), file.Destination())
			if err != nil {
				return setting.Preservation{}, err
			}
			document, _, observed := evidence.Document(alias)
			matching[subject] = observed && document.Exists() && artifact.HashFileContent(document.Content()) == file.ContentHash()
			if !matching[subject] {
				break
			}
		}
	}
	if err := members.RequireManagedState(matching); err != nil {
		return setting.Preservation{}, err
	}
	return members.AfterPrefix(nil)
}
