package record

import "fmt"

func (record *nativeRoot) UnmarshalJSON(content []byte) error {
	if record == nil {
		return fmt.Errorf("native root destination is nil")
	}
	if err := requireDocumentEvidenceFields(content, "reference", "kind", "provenance"); err != nil {
		return err
	}
	type wire nativeRoot
	var value wire
	if err := decodeRecoveryJSONStrict(content, &value); err != nil {
		return err
	}
	*record = nativeRoot(value)
	return nil
}

func (record *nativeDocument) UnmarshalJSON(content []byte) error {
	if record == nil {
		return fmt.Errorf("native document destination is nil")
	}
	if err := requireDocumentEvidenceFields(content, "captured_target", "writer", "aliases", "extent", "selected_subjects", "original", "expected", "exclusive_claims", "binding_intents", "sequences"); err != nil {
		return err
	}
	type wire nativeDocument
	var value wire
	if err := decodeRecoveryJSONStrict(content, &value); err != nil {
		return err
	}
	*record = nativeDocument(value)
	return nil
}

func (record *nativeWriter) UnmarshalJSON(content []byte) error {
	if record == nil {
		return fmt.Errorf("native writer destination is nil")
	}
	if err := requireDocumentEvidenceFields(content, "root", "coordinate"); err != nil {
		return err
	}
	type wire nativeWriter
	var value wire
	if err := decodeRecoveryJSONStrict(content, &value); err != nil {
		return err
	}
	*record = nativeWriter(value)
	return nil
}

func (record *nativeAlias) UnmarshalJSON(content []byte) error {
	if record == nil {
		return fmt.Errorf("native alias destination is nil")
	}
	if err := requireDocumentEvidenceFields(content, "address", "root", "coordinate", "policy", "selected_observation", "observed_before"); err != nil {
		return err
	}
	type wire nativeAlias
	var value wire
	if err := decodeRecoveryJSONStrict(content, &value); err != nil {
		return err
	}
	*record = nativeAlias(value)
	return nil
}

func (record *nativeSequenceWitness) UnmarshalJSON(content []byte) error {
	if record == nil {
		return fmt.Errorf("native sequence destination is nil")
	}
	if err := requireDocumentEvidenceFields(content, "document", "path", "syntax", "removed", "order"); err != nil {
		return err
	}
	type wire nativeSequenceWitness
	var value wire
	if err := decodeRecoveryJSONStrict(content, &value); err != nil {
		return err
	}
	*record = nativeSequenceWitness(value)
	return nil
}
