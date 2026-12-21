// Package pi reads ordered package sources from strict Pi settings JSON.
package pi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/isty2e/daem/internal/encoding/jsonstrict"
)

const maximumSettingsDepth = 32

// PackageSources validates the whole document and returns sources in file order.
// The caller keeps the original bytes for edits, including opaque package options.
func PackageSources(content []byte) ([]string, error) {
	if err := jsonstrict.Validate(content, "Pi settings", maximumSettingsDepth); err != nil {
		return nil, err
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(content, &root); err != nil || root == nil {
		return nil, fmt.Errorf("Pi settings root must be an object")
	}
	packages, present := root["packages"]
	if !present {
		return nil, nil
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(packages, &rows); err != nil {
		return nil, fmt.Errorf("packages: cannot unmarshal non-array value")
	}
	if rows == nil {
		return nil, fmt.Errorf("packages must be an array when present")
	}
	sources := make([]string, len(rows))
	for index, row := range rows {
		source, err := decodePackageSource(row)
		if err != nil {
			return nil, fmt.Errorf("packages[%d]: %w", index, err)
		}
		sources[index] = source
	}
	return sources, nil
}

// ValidatePackageSource rejects source text Pi settings cannot safely carry.
func ValidatePackageSource(source string) error {
	if strings.TrimSpace(source) == "" || strings.TrimSpace(source) != source {
		return fmt.Errorf("source must be non-empty and trimmed")
	}
	if strings.IndexFunc(source, func(character rune) bool {
		return unicode.IsControl(character) || unicode.Is(unicode.Bidi_Control, character)
	}) >= 0 {
		return fmt.Errorf("source must not contain control or bidirectional formatting characters")
	}
	return nil
}

func decodePackageSource(raw []byte) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", fmt.Errorf("must be a string or object with a source string")
	}
	var source string
	if trimmed[0] == '"' {
		if err := json.Unmarshal(trimmed, &source); err != nil {
			return "", fmt.Errorf("source string: %w", err)
		}
		if err := ValidatePackageSource(source); err != nil {
			return "", err
		}
		return source, nil
	}
	if trimmed[0] != '{' {
		return "", fmt.Errorf("must be a string or object with a source string")
	}

	var entry map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &entry); err != nil {
		return "", fmt.Errorf("must be a string or object with a source string")
	}
	rawSource, present := entry["source"]
	if !present {
		return "", fmt.Errorf("object source is required")
	}
	trimmedSource := bytes.TrimSpace(rawSource)
	if len(trimmedSource) == 0 || trimmedSource[0] != '"' {
		return "", fmt.Errorf("object source must be a string")
	}
	if err := json.Unmarshal(trimmedSource, &source); err != nil {
		return "", fmt.Errorf("object source must be a string")
	}
	if err := ValidatePackageSource(source); err != nil {
		return "", err
	}
	return source, nil
}
