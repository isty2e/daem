package record

import (
	"context"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/stateauthority"
	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/mutation"
	ownershipmutation "github.com/isty2e/daem/internal/effect/mutation/ownership"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/topology"
)

type documentGroupCaptureFacts struct {
	owner       stateauthority.Authority
	operationID string
	bindings    []ownership.DocumentBindingIntent
	claims      *ownershipmutation.DocumentClaimTransition
	provisional []journaldocument.ProvisionalAcquire
}

type documentGroupDraftPhase uint8

const (
	documentGroupAwaitingNamespace documentGroupDraftPhase = iota + 1
	documentGroupMetadataComplete
	documentGroupOrderRecorded
)

type DocumentGroupDraft struct {
	phase     documentGroupDraftPhase
	facts     documentGroupCaptureFacts
	record    nativeDocumentBody
	current   nativeDocumentEnvelope
	namespace documentNamespaceFacts
}

type DocumentGroupCandidate struct {
	record      nativeDocumentBody
	current     nativeDocumentEnvelope
	namespace   documentNamespaceFacts
	comparison  journaldocument.Comparison
	initialized bool
}

// SealedDocumentGroup holds complete captured group facts, not operation
// admission, a published revision or permission to mutate a host document.
type SealedDocumentGroup struct {
	record      nativeDocument
	namespace   documentNamespaceFacts
	initialized bool
}

func (candidate DocumentGroupCandidate) Comparison() journaldocument.Comparison {
	return candidate.comparison
}

func BeginDocumentGroup(owner stateauthority.Authority, operationID string, bindings []ownership.DocumentBindingIntent, claims *ownershipmutation.DocumentClaimTransition, provisional []journaldocument.ProvisionalAcquire) (DocumentGroupDraft, error) {
	facts := documentGroupCaptureFacts{owner: owner, operationID: operationID, bindings: bindings, claims: claims, provisional: provisional}
	if err := validateRecoveryOwnershipWorkBudget(len(facts.bindings), 0, 0); err != nil {
		return DocumentGroupDraft{}, err
	}

	facts.bindings = slices.Clone(facts.bindings)
	facts.provisional = slices.Clone(facts.provisional)
	if facts.claims != nil {
		claims := *facts.claims
		facts.claims = &claims
	}
	return DocumentGroupDraft{phase: documentGroupAwaitingNamespace, facts: facts}, nil
}

func (draft DocumentGroupDraft) WithNamespace(ctx context.Context, source journalnamespace.DocumentNamespace) (DocumentGroupDraft, error) {
	if ctx == nil || draft.phase != documentGroupAwaitingNamespace {
		return DocumentGroupDraft{}, fmt.Errorf("bound document namespace requires its awaiting capture draft and context")
	}
	observed, writer, aliases := source.Observation(), source.WriterPin(), source.Aliases()
	spelling, err := source.WriterPath()
	if err != nil {
		return DocumentGroupDraft{}, err
	}
	if err := writer.Validate(); err != nil {
		return DocumentGroupDraft{}, err
	}
	writerReference, bound := writer.RootReference()
	if !bound {
		return DocumentGroupDraft{}, fmt.Errorf("native capture requires a bound writer")
	}
	captured, err := persistedNativeObservation(observed)
	if err != nil {
		return DocumentGroupDraft{}, err
	}
	body := nativeDocumentBody{CapturedTarget: captured, SelectedSubjects: []persistedSubjectRef{}, BindingIntents: make([]recoveryDocumentBindingIntent, 0, len(draft.facts.bindings))}
	envelope := nativeDocumentEnvelope{Writer: nativeWriter{Root: persistedRootReference(writerReference), Coordinate: persistedCoordinate(writer.Coordinate())}, Aliases: make([]nativeAlias, 0, len(aliases)), Sequences: []nativeSequenceWitness{}}
	if writer.Coordinate().Kind() == configuration.CoordinatePointSelf {
		if err := validateWriterSpelling(spelling, persistedNativeRoot(writer.Provenance())); err != nil {
			return DocumentGroupDraft{}, err
		}
		envelope.Writer.Spelling = spelling
	}
	namespace := documentNamespaceFacts{writer: writer, writerSpelling: envelope.Writer.Spelling, aliases: make([]documentAliasFacts, 0, len(aliases))}
	for _, alias := range aliases {
		if err := ctx.Err(); err != nil {
			return DocumentGroupDraft{}, err
		}
		address, root := alias.Address(), alias.Root().Provenance()
		selection, bound := alias.Binding()
		if !bound {
			return DocumentGroupDraft{}, fmt.Errorf("native capture requires the actual alias binding")
		}
		binding, err := configuration.AdmitRecordedAliasBinding(configuration.AliasInput{Target: address.Target(), Scope: address.Scope(), Destination: address.AggregateRoot()}, selection.RootReference(), selection.Coordinate(), selection.PolicyID())
		if err != nil {
			return DocumentGroupDraft{}, err
		}
		if err := root.Validate(); err != nil {
			return DocumentGroupDraft{}, err
		}
		selected, err := persistedNativeObservation(alias.Observation())
		if err != nil {
			return DocumentGroupDraft{}, err
		}
		envelope.Aliases = append(envelope.Aliases, nativeAlias{Address: persistedDocumentAlias(address), Root: persistedRootReference(binding.RootReference()), Coordinate: persistedCoordinate(binding.Coordinate()), Policy: binding.PolicyID(), SelectedObservation: selected, ObservedBefore: captured})
		namespace.aliases = append(namespace.aliases, documentAliasFacts{address: address, binding: binding, root: root, selected: selected, before: captured})
	}
	slices.SortFunc(envelope.Aliases, compareNativeAliases)
	routes, err := namespace.boundRoutes(ctx)
	if err != nil {
		return DocumentGroupDraft{}, err
	}
	addresses, err := journaldocument.AliasRouteAddresses(ctx, routes)
	if err != nil {
		return DocumentGroupDraft{}, err
	}
	body.ExclusiveClaims, err = draft.facts.documentClaims(observed, addresses)
	if err != nil {
		return DocumentGroupDraft{}, err
	}
	for _, intent := range draft.facts.bindings {
		if err := ctx.Err(); err != nil {
			return DocumentGroupDraft{}, err
		}
		record, err := persistedDocumentBindingIntent(intent)
		if err != nil {
			return DocumentGroupDraft{}, err
		}
		body.BindingIntents = append(body.BindingIntents, record)
	}
	// The source group is not available in this local draft. Only the complete
	// operation may validate a historical Before against its paired namespace.
	for _, intent := range draft.facts.bindings {
		if !intent.Owner().Equal(draft.facts.owner) {
			return DocumentGroupDraft{}, fmt.Errorf("document binding has another operation owner")
		}
		declared := false
		for _, address := range addresses {
			declared = declared || address.AggregateRoot() == intent.Destination()
		}
		if !declared {
			return DocumentGroupDraft{}, fmt.Errorf("document binding has no group alias")
		}
		if before, present := intent.Before().Get(); present && !intent.IsTransfer() && !captured.matchesRetainedExact(before.PathAuthority()) {
			return DocumentGroupDraft{}, fmt.Errorf("document binding baseline differs from its captured before namespace")
		}
		if err := requireCapturedBindingTarget(intent, captured); err != nil {
			return DocumentGroupDraft{}, err
		}
	}
	draft.record, draft.namespace, draft.current, draft.phase = body, namespace, envelope, documentGroupMetadataComplete
	return draft, nil
}

func (facts documentGroupCaptureFacts) documentClaims(observation mutation.DirectoryEntryAuthorityObservation, aliases []aggregate.DocumentAddress) (recoveryDocumentClaimSet, error) {
	if facts.claims != nil {
		if len(facts.provisional) != 0 {
			return recoveryDocumentClaimSet{}, fmt.Errorf("native document capture cannot mix exact and provisional claims")
		}
		record, err := persistedDocumentClaimTransition(*facts.claims, facts.operationID)
		if err != nil {
			return recoveryDocumentClaimSet{}, err
		}
		observed, err := persistedNativeObservation(observation)
		if err != nil {
			return recoveryDocumentClaimSet{}, err
		}
		if _, err := record.canonicalObservedExact(facts.owner, facts.operationID, observed); err != nil {
			return recoveryDocumentClaimSet{}, err
		}
		return record, nil
	}
	if len(facts.provisional) != 0 {
		provisional, pending := observation.Provisional()
		if !pending {
			return recoveryDocumentClaimSet{}, fmt.Errorf("provisional document claims require a provisional captured namespace")
		}
		record, err := persistedDocumentProvisionalClaims(facts.provisional)
		if err != nil {
			return recoveryDocumentClaimSet{}, err
		}
		if _, err := record.canonicalProvisional(aliases, facts.owner, facts.operationID, provisional); err != nil {
			return recoveryDocumentClaimSet{}, err
		}
		return record, nil
	}
	return recoveryDocumentClaimSet{Kind: "absent"}, nil
}

func (draft DocumentGroupDraft) WithComparison(comparison journaldocument.Comparison, index int, subjects []topology.SubjectID) (DocumentGroupCandidate, error) {
	if draft.phase != documentGroupMetadataComplete && draft.phase != documentGroupOrderRecorded {
		return DocumentGroupCandidate{}, fmt.Errorf("document group metadata is incomplete")
	}

	_, original, expected, err := documentImageReferences(comparison, index)
	if err != nil {
		return DocumentGroupCandidate{}, err
	}
	record := draft.record
	record.Original, record.Expected = original, expected
	record.Extent = "whole"
	if !comparison.WholeDocument() {
		record.Extent = "selected"
		record.SelectedSubjects = make([]persistedSubjectRef, 0, len(subjects))
		for _, subject := range subjects {
			record.SelectedSubjects = append(record.SelectedSubjects, persistedSubjectRef{Kind: string(subject.Kind()), Namespace: subject.Namespace(), Name: subject.Key()})
		}
	}
	return DocumentGroupCandidate{record: record, namespace: draft.namespace, current: draft.current, comparison: comparison, initialized: true}, nil
}

func (candidate DocumentGroupCandidate) Seal(ctx context.Context, removal *recovery.DocumentRemoval) (SealedDocumentGroup, journaldocument.Comparison, error) {
	if !candidate.initialized {
		return SealedDocumentGroup{}, journaldocument.Comparison{}, fmt.Errorf("document group capture candidate is required")
	}

	record := candidate.record
	if removal != nil {
		evidence, err := persistedDocumentRemoval(*removal)
		if err != nil {
			return SealedDocumentGroup{}, journaldocument.Comparison{}, err
		}
		record.Removal = &evidence
	}
	current := nativeDocument{nativeDocumentBody: record, nativeDocumentEnvelope: candidate.current}
	runtime := nativeDocumentRecord{nativeDocument: current, namespace: candidate.namespace}
	if err := runtime.validate(); err != nil {
		return SealedDocumentGroup{}, journaldocument.Comparison{}, err
	}
	sealed := SealedDocumentGroup{record: current, namespace: candidate.namespace, initialized: true}
	if err := ctx.Err(); err != nil {
		return SealedDocumentGroup{}, journaldocument.Comparison{}, err
	}
	return sealed, candidate.comparison, nil
}
