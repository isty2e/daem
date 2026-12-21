package record

import (
	"context"
	"fmt"
	"slices"
	"time"

	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
)

func capturedNativeRoot(grant journalnamespace.RootGrant) (nativeRoot, error) {
	reference, provenance := grant.RootReference(), grant.Provenance()
	alternative, _ := grant.PointAlternative()
	point, err := configuration.NativeRootIsPoint(reference)
	if err != nil {
		return nativeRoot{}, err
	}
	if err := provenance.Validate(); err != nil {
		return nativeRoot{}, err
	}
	row := nativeRoot{Reference: persistedRootReference(reference), Kind: "directory", Provenance: persistedNativeRoot(provenance)}
	if point {
		if configuration.NativeRootIsOwnedPoint(reference) {
			if alternative != "" {
				return nativeRoot{}, fmt.Errorf("owned point capture cannot carry a current chooser alternative")
			}
		} else {
			if err := alternative.Validate(); err != nil {
				return nativeRoot{}, err
			}
		}
		row.Kind, row.Alternative = "point", string(alternative)
	} else if alternative != "" {
		return nativeRoot{}, fmt.Errorf("directory capture cannot carry a point alternative")
	}
	return row, nil
}

type SequenceWitness struct {
	value nativeSequenceWitness
}

func NewSequenceWitness(document aggregate.DocumentAddress, edit configdocument.JSONArrayEdit) (SequenceWitness, error) {
	witness := nativeSequenceWitness{
		Alias: persistedDocumentAlias(document), Path: append([]string{}, edit.ArrayPath().Segments()...),
		Syntax: edit.Syntax().String() + "-v1", Removed: append([]int{}, edit.RemovedSlots()...), Order: append([]int{}, edit.SurvivorOrder()...),
	}
	if err := witness.validate([]documentAliasFacts{{address: document}}); err != nil {
		return SequenceWitness{}, err
	}
	return SequenceWitness{value: witness}, nil
}

func (draft DocumentGroupDraft) WithSequences(selected []SequenceWitness) (DocumentGroupDraft, error) {
	if draft.phase != documentGroupMetadataComplete {
		return DocumentGroupDraft{}, fmt.Errorf("native sequences require complete bound document metadata")
	}
	envelope := draft.current
	envelope.Sequences = make([]nativeSequenceWitness, len(selected))
	for index, witness := range selected {
		if err := witness.value.validate(draft.namespace.aliases); err != nil {
			return DocumentGroupDraft{}, err
		}
		for _, earlier := range envelope.Sequences[:index] {
			left, _ := output.NewKeyPath(earlier.Path...)
			right, _ := output.NewKeyPath(witness.value.Path...)
			if left.Overlaps(right) {
				return DocumentGroupDraft{}, fmt.Errorf("selected sequences overlap in one physical document")
			}
		}
		envelope.Sequences[index] = witness.value
	}
	draft.current, draft.phase = envelope, documentGroupOrderRecorded
	return draft, nil
}

func NewNativeCapture(ctx context.Context, operationID string, createdAt time.Time, owner stateauthority.Authority, roots journalnamespace.QualifiedRoots, before, after durable.Snapshot, groups []SealedDocumentGroup, codec durable.SnapshotCodec) (Native, error) {
	if ctx == nil {
		return Native{}, fmt.Errorf("native capture context is required")
	}
	if err := owner.Validate(); err != nil {
		return Native{}, err
	}
	manifestGrant, present := roots.Manifest()
	if !present {
		return Native{}, fmt.Errorf("native capture requires its qualified manifest root")
	}
	manifest := manifestGrant.RootReference()
	beforeContent, afterContent, err := EncodeSnapshots(before, after, codec)
	if err != nil {
		return Native{}, err
	}
	used := map[output.RootReference]bool{manifest: true}
	records := make([]nativeDocument, len(groups))
	for index, group := range groups {
		if err := ctx.Err(); err != nil {
			return Native{}, err
		}
		if !group.initialized {
			return Native{}, fmt.Errorf("native requires every complete group in its bound capture form")
		}
		writer, bound := group.namespace.writer.RootReference()
		root, present := roots.Selection(writer)
		if !bound || !present || root.Provenance() != group.namespace.writer.Provenance() {
			return Native{}, fmt.Errorf("captured writer root differs from the qualified group")
		}
		used[writer] = true
		for _, alias := range group.namespace.aliases {
			reference := alias.binding.RootReference()
			root, present := roots.Selection(reference)
			if !present || root.Provenance() != alias.root {
				return Native{}, fmt.Errorf("captured alias root differs from the qualified group")
			}
			used[reference] = true
		}
		records[index] = group.record
	}
	references := make([]output.RootReference, 0, len(used))
	for reference := range used {
		references = append(references, reference)
	}
	slices.SortFunc(references, output.RootReference.Compare)
	rows := make([]nativeRoot, 0, len(references))
	for _, reference := range references {
		if err := ctx.Err(); err != nil {
			return Native{}, err
		}
		grant, _ := roots.Selection(reference)
		row, err := capturedNativeRoot(grant)
		if err != nil {
			return Native{}, err
		}
		rows = append(rows, row)
	}
	record := nativeJournalRecord{
		Version: NativeVersion, Purpose: "host-mutation", Manifest: persistedRootReference(manifest), Roots: rows, DocumentGroups: records,
		nativeRecordBody: nativeRecordBody{
			OperationID: operationID, Operation: OperationApply, CreatedAt: createdAt.UTC().Format(time.RFC3339),
			StateAuthority: recoveryStateAuthority{StatefileAuthority: *persistedPathAuthority(owner.StatefileAuthority()), ManifestPath: owner.ManifestPath()},
			Entries:        []recoveryEntry{}, ClaimTransitions: []recoveryClaimTransition{}, ProvisionalAcquires: []recoveryProvisionalAcquireIntent{}, RemovalIntents: []recoveryRemovalIntent{}, StatefileBefore: beforeContent, StatefileAfter: afterContent,
		},
	}
	return record.reconstruct(ctx, codec)
}
