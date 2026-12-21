package record

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/compose"
	"github.com/isty2e/daem/internal/topology"
)

type nativeRecordBody struct {
	OperationID         string                             `json:"operation_id"`
	Operation           string                             `json:"operation"`
	CreatedAt           string                             `json:"created_at"`
	StateAuthority      recoveryStateAuthority             `json:"state_authority"`
	Entries             []recoveryEntry                    `json:"entries"`
	StatefileBefore     json.RawMessage                    `json:"statefile_before"`
	StatefileAfter      json.RawMessage                    `json:"statefile_after"`
	ClaimTransitions    []recoveryClaimTransition          `json:"claim_transitions"`
	ProvisionalAcquires []recoveryProvisionalAcquireIntent `json:"provisional_acquire_intents"`
	RemovalIntents      []recoveryRemovalIntent            `json:"removal_intents"`
}

type nativeRuntimeRecord struct {
	nativeRecordBody
	Version                int
	ManifestRootProvenance recoveryRootProvenance
	DocumentGroups         []nativeDocumentRecord
}

type nativeDocumentBody struct {
	CapturedTarget   recoveryDocumentObservation     `json:"captured_target"`
	Extent           string                          `json:"extent"`
	SelectedSubjects []persistedSubjectRef           `json:"selected_subjects"`
	Original         recoveryDocumentImage           `json:"original"`
	Expected         recoveryDocumentImage           `json:"expected"`
	ExclusiveClaims  recoveryDocumentClaimSet        `json:"exclusive_claims"`
	BindingIntents   []recoveryDocumentBindingIntent `json:"binding_intents"`
	Removal          *recoveryDocumentRemoval        `json:"removal,omitempty"`
}

type nativeDocumentRecord struct {
	nativeDocument
	namespace documentNamespaceFacts
}

type selectedSequenceReplay []nativeSequenceWitness

type nativeSequenceWitness struct {
	Alias   recoveryDocumentAliasRef `json:"document"`
	Path    []string                 `json:"path"`
	Syntax  string                   `json:"syntax"`
	Removed []int                    `json:"removed"`
	Order   []int                    `json:"order"`
}

func (replay selectedSequenceReplay) reconstruct(ctx context.Context, input journaldocument.ComparisonInput, participants []compose.Participant) (journaldocument.SelectedCandidate, error) {
	arrays := make([]configdocument.JSONArrayEdit, 0, len(replay))
	for _, witness := range replay {
		edit, err := witness.reconstruct(ctx, input)
		if err != nil {
			return journaldocument.SelectedCandidate{}, err
		}
		arrays = append(arrays, edit)
	}
	return journaldocument.ReconstructSelected(ctx, input, participants, arrays)
}

func (replay selectedSequenceReplay) documents() ([]aggregate.DocumentAddress, error) {
	result := make([]aggregate.DocumentAddress, 0, len(replay))
	for _, witness := range replay {
		address, err := witness.Alias.canonical()
		if err != nil {
			return nil, err
		}
		result = append(result, address)
	}
	return result, nil
}

func (witness nativeSequenceWitness) reconstruct(ctx context.Context, input journaldocument.ComparisonInput) (configdocument.JSONArrayEdit, error) {
	for _, image := range []aggregate.Document{input.Before, input.Expected} {
		if err := compose.ValidateImage(ctx, image, input.Limits); err != nil {
			return configdocument.JSONArrayEdit{}, err
		}
	}
	if !input.Before.Exists() || !input.Expected.Exists() {
		return configdocument.JSONArrayEdit{}, fmt.Errorf("selected array requires existing before and expected documents")
	}
	syntax, err := witness.syntax()
	if err != nil {
		return configdocument.JSONArrayEdit{}, err
	}
	path, err := output.NewKeyPath(witness.Path...)
	if err != nil {
		return configdocument.JSONArrayEdit{}, err
	}
	before, err := configdocument.Parse(ctx, input.Before.Content(), syntax, input.Limits)
	if err != nil {
		return configdocument.JSONArrayEdit{}, err
	}
	expected, err := configdocument.Parse(ctx, input.Expected.Content(), syntax, input.Limits)
	if err != nil {
		return configdocument.JSONArrayEdit{}, err
	}
	return configdocument.NewJSONArrayEdit(ctx, before, expected, path, witness.Removed, witness.Order)
}

func (document nativeDocumentRecord) writerPath() (string, error) {
	if err := document.namespace.writer.Validate(); err != nil {
		return "", err
	}
	if child, directory := document.namespace.writer.Coordinate().DirectoryChild(); directory {
		return filepath.Join(document.namespace.writer.Provenance().PhysicalRoot(), filepath.FromSlash(child)), nil
	}
	return document.namespace.writerSpelling, nil
}

func (document nativeDocumentRecord) validate() error {
	if err := document.CapturedTarget.validate(); err != nil {
		return err
	}
	if len(document.namespace.aliases) == 0 || document.SelectedSubjects == nil || document.BindingIntents == nil {
		return fmt.Errorf("document requires complete namespace, subject and binding facts")
	}
	if document.Extent != "whole" && document.Extent != "selected" {
		return fmt.Errorf("unsupported document comparison extent")
	}
	if document.Extent == "whole" && (len(document.SelectedSubjects) != 0 || len(document.Sequences) != 0) {
		return fmt.Errorf("whole document cannot share selected writers")
	}
	subjects := make(map[topology.SubjectID]bool, len(document.SelectedSubjects))
	for _, ref := range document.SelectedSubjects {
		subject, err := ref.canonical()
		if err != nil || subjects[subject] {
			return fmt.Errorf("document selected subjects must be valid unique identities")
		}
		subjects[subject] = true
	}
	if err := document.Original.validate(); err != nil {
		return err
	}
	if err := document.Expected.validate(); err != nil {
		return err
	}
	if err := document.ExclusiveClaims.validateShape(); err != nil {
		return err
	}
	for _, binding := range document.BindingIntents {
		if _, err := binding.canonicalShape(); err != nil {
			return err
		}
	}
	return document.validateRemoval()
}

func (document nativeDocumentRecord) validateRemoval() error {
	writer, err := document.writerPath()
	if err != nil {
		return err
	}
	return validateDocumentRemoval(document.nativeDocumentBody, document.namespace.aliases, writer)
}

func (document nativeDocumentRecord) validateRemovalImages(images LoadedImages) error {
	if err := document.validateRemoval(); err != nil {
		return err
	}
	return document.nativeDocumentBody.validateRemovalImages(images)
}
