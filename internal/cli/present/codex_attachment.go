package clipresent

import (
	"encoding/json"
	"fmt"
	"strings"

	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/contractversion"
	"github.com/isty2e/daem/internal/workflow/authoring"
)

type codexAttachmentJSON struct {
	SchemaVersion int                      `json:"schema_version"`
	Manifest      string                   `json:"manifest"`
	OriginalHome  string                   `json:"original_home"`
	ObservedHome  string                   `json:"observed_home,omitempty"`
	Eligible      bool                     `json:"eligible"`
	Records       []codexAttachmentRowJSON `json:"records"`
}

type codexAttachmentRowJSON struct {
	ID           string                            `json:"id"`
	Plugin       string                            `json:"plugin"`
	RecordedHome string                            `json:"recorded_home,omitempty"`
	Observation  relationobserve.CorrelationState  `json:"observation"`
	Decision     authoring.CodexAttachmentDecision `json:"decision"`
	Detail       string                            `json:"detail,omitempty"`
}

func FormatCodexAttachment(plan authoring.CodexAttachmentDisclosure, asJSON bool) (string, error) {
	for _, field := range []struct{ key, value string }{
		{"manifest", plan.ManifestPath}, {"original_home", plan.OriginalHome}, {"observed_home", plan.ObservedHome},
	} {
		if err := checkExactDisclosureIdentifier(field.key, field.value); err != nil {
			return "", err
		}
	}
	for _, row := range plan.Rows {
		for _, field := range []struct{ key, value string }{
			{"id", row.ID}, {"plugin", row.Plugin}, {"recorded_home", row.RecordedHome},
		} {
			if err := checkExactDisclosureIdentifier(field.key, field.value); err != nil {
				return "", err
			}
		}
	}

	if asJSON {
		result := codexAttachmentJSON{
			SchemaVersion: contractversion.CodexAttachmentJSON,
			Manifest:      plan.ManifestPath,
			OriginalHome:  plan.OriginalHome,
			ObservedHome:  plan.ObservedHome,
			Eligible:      plan.Eligible(),
			Records:       make([]codexAttachmentRowJSON, 0, len(plan.Rows)),
		}
		for _, row := range plan.Rows {
			result.Records = append(result.Records, codexAttachmentRowJSON{
				ID: row.ID, Plugin: row.Plugin, RecordedHome: row.RecordedHome,
				Observation: row.Observation, Decision: row.Decision, Detail: humanErrorDetail(row.Detail),
			})
		}
		content, err := json.Marshal(result)
		if err != nil {
			return "", err
		}
		return string(content) + "\n", nil
	}

	var report strings.Builder
	fmt.Fprintf(&report, "Codex attachment for %s\nSupplied original home: %s\n", Quote(plan.ManifestPath), Quote(plan.OriginalHome))
	if plan.ObservedHome != "" {
		fmt.Fprintf(&report, "Observed Codex home: %s\n", Quote(plan.ObservedHome))
	}
	for _, row := range plan.Rows {
		fmt.Fprintf(&report, "  %s: %s — %s\n", Quote(row.ID), Quote(row.Plugin), codexAttachmentObservationText(row.Observation))
		switch row.Decision {
		case authoring.AttachmentRecordHome:
			fmt.Fprintln(&report, "    Can record this home.")
		case authoring.AttachmentAlreadyAtHome:
			fmt.Fprintf(&report, "    Already attached at %s; no change.\n", Quote(row.RecordedHome))
		case authoring.AttachmentDifferentHome:
			fmt.Fprintf(&report, "    Already recorded at %s; attachment cannot move it.\n", Quote(row.RecordedHome))
		case authoring.AttachmentUnfinishedWork:
			fmt.Fprintln(&report, "    Unfinished work cannot be attached.")
			fmt.Fprintln(&report, "    Use daem unmanage extension only if you intend to abandon management.")
		case authoring.AttachmentNoExactEvidence:
			if row.Observation == relationobserve.StateMissing {
				fmt.Fprintln(&report, "    Select the original home where this exact plugin is present.")
			} else {
				fmt.Fprintln(&report, "    Inspect the supplied home and its config.toml before retrying.")
			}
		}
		if row.Detail != "" {
			fmt.Fprintf(&report, "    Detail: %s\n", humanErrorDetail(row.Detail))
		}
	}
	switch {
	case !plan.Eligible():
		fmt.Fprintln(&report, "No records will be attached.")
	case plan.AttachCount() == 0:
		fmt.Fprintln(&report, "No changes: the selected records are already attached at this home.")
	default:
		fmt.Fprintln(&report, "This records the original home only. Future apply can manage or remove the newly attached plugins when that home is selected.")
		fmt.Fprintln(&report, "No Codex files, declarations, lockfiles, or pending records will be changed.")
	}
	return report.String(), nil
}

func codexAttachmentObservationText(state relationobserve.CorrelationState) string {
	switch state {
	case relationobserve.StateExactCorrelation:
		return "exact plugin entry in config.toml"
	case relationobserve.StateMissing:
		return "no exact plugin entry in config.toml"
	default:
		return "could not verify this plugin entry"
	}
}
