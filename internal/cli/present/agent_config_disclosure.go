package clipresent

import (
	"encoding/json"

	"github.com/isty2e/daem/internal/credentialtext"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/subprocess"
)

func agentConfigKeySegments(field string, key output.KeyPath) ([]string, error) {
	if err := checkExactDisclosureIdentifier(field, key.String()); err != nil {
		return nil, err
	}
	segments := key.Segments()
	for _, segment := range segments {
		if err := checkExactDisclosureIdentifier(field, segment); err != nil {
			return nil, err
		}
	}
	return segments, nil
}

func humanAgentConfigValue(key output.KeyPath, value string) string {
	return Escape(agentConfigValueSnippet(key, value))
}

// Keep unmasked snippets in host syntax. Both an enclosing key and the text
// of the value itself can require masking, independent of terminal escaping.
func agentConfigValueSnippet(key output.KeyPath, value string) string {
	const overBudget = "[REDACTED: display limit]"
	if len(value) > maximumHumanErrorDetailRunes {
		return overBudget
	}
	if _, protected := credentialtext.Redact(value, errorEvidenceRedactionMarker, nil); protected || credentialtext.ContainsCredentialOption(value) {
		return errorEvidenceRedactionMarker
	}
	policy := subprocess.NewCapturePolicy(nil, maximumHumanErrorDetailRunes)
	for _, segment := range key.Segments() {
		encoded, err := json.Marshal(map[string]string{segment: value})
		if err != nil {
			return errorEvidenceRedactionMarker
		}
		result := policy.Sanitize(string(encoded), false)
		if result.Redacted() || result.Truncated() {
			return errorEvidenceRedactionMarker
		}
	}
	result := policy.Sanitize(Escape(value), false)
	if result.Redacted() {
		return errorEvidenceRedactionMarker
	}
	if result.Truncated() {
		return overBudget
	}
	return value
}
