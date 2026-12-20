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

// The source association is for publishing the exact admitted whole-file
// projection. Protection decisions only use the normalized member facts.
func invocationMembers(ctx context.Context, before durable.Snapshot, configs []nativeConfiguration) (setting.InvocationMembers, []lock.LockedSubjectContract, error) {
	members := setting.InvocationMembers{
		RecordedFiles: make(map[topology.SubjectID]durable.ManagedPathState),
		RecordedKeys:  make(map[topology.SubjectID]setting.ProtectedKey),
	}
	for _, file := range before.ManagedPaths() {
		if aggregate.IsAgentConfigDocumentSubject(file.Subject()) {
			members.RecordedFiles[file.Subject()] = file
		}
	}
	for _, key := range before.ManagedAggregates() {
		value := key.Contribution()
		if syntax, native := aggregate.AgentConfigSyntaxForCodec(value.CodecContractID()); native {
			members.RecordedKeys[key.Subject()] = setting.ProtectedKey{Value: value, Grammar: configuration.Grammar(syntax)}
		}
	}
	var files []lock.LockedSubjectContract
	for _, config := range configs {
		if err := ctx.Err(); err != nil {
			return setting.InvocationMembers{}, nil, err
		}
		if config.failure.Reason != "" {
			continue
		}
		if config.request.Whole {
			file, whole, err := config.source.DesiredWholeState()
			if err != nil {
				return setting.InvocationMembers{}, nil, err
			}
			if !whole {
				return setting.InvocationMembers{}, nil, fmt.Errorf("configuration file has no verified whole source")
			}
			members.Files = append(members.Files, file)
			files = append(files, config.source.SourceContract())
			continue
		}
		members.Keys = append(members.Keys, setting.KeyRequest{
			File: config.request.File, Document: config.request.Document,
			Grammar: config.request.Grammar, Values: config.values,
		})
	}
	return members, files, ctx.Err()
}

func (assessment *Assessment) bindInvocationMembers(ctx context.Context, configs []nativeConfiguration) error {
	members, files, err := invocationMembers(ctx, assessment.CurrentState, configs)
	if err != nil {
		return err
	}
	assessment.WholeSources = files
	assessment.Preservation, err = members.AfterPrefix(assessment.Reconciliation.NativeNarrowings())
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
	members, _, err := invocationMembers(ctx, evidence.BeforeState(), configs)
	if err != nil {
		return setting.Preservation{}, err
	}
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
