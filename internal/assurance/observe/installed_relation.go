package observe

import (
	"strings"

	"github.com/isty2e/daem/internal/supply/artifact"
)

// InstalledRelation compares the recorded contents to the two present-day
// sides independently. Neither the old contents nor a digest is disclosed.
type InstalledRelation string

const BaselineUnavailable InstalledRelation = "unavailable"

func CompareInstalled(actualMatches, desiredMatches bool) InstalledRelation {
	switch {
	case actualMatches && desiredMatches:
		return "matches_actual_and_desired"
	case actualMatches:
		return "matches_actual_only"
	case desiredMatches:
		return "matches_desired_only"
	default:
		return "matches_neither_actual_nor_desired"
	}
}

func (relation InstalledRelation) Description() string {
	return strings.ReplaceAll(string(relation), "_", " ")
}

func (evidence ManagedPathEvidence) CompareInstalledHashes(baseline, desired artifact.ContentHash) InstalledRelation {
	if baseline == "" || desired == "" || evidence.WrongKind() != "" {
		return BaselineUnavailable
	}
	actualMatches := evidence.MatchesBaseline(baseline)
	if evidence.Matches(desired) {
		return CompareInstalled(actualMatches, actualMatches)
	}
	if baseline.IsInstalled() != desired.IsInstalled() {
		return BaselineUnavailable
	}
	return CompareInstalled(actualMatches, baseline == desired)
}
