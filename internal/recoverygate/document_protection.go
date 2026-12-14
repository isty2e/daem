package recoverygate

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/output/ownership"
)

// DocumentScope projects retained qualified comparisons, never live rights.
func DocumentScope(authority mutation.PhysicalAuthoritySet) (ownership.DocumentScope, error) {
	observations, err := authority.Namespaces()
	if err != nil {
		return ownership.DocumentScope{}, err
	}
	return DocumentScopeForObservations(observations)
}

// DocumentScopeForObservations also admits qualified entry-only mutations.
func DocumentScopeForObservations(observations []mutation.DirectoryEntryAuthorityObservation) (ownership.DocumentScope, error) {
	var exact []pathauthority.Exact
	var missing []pathauthority.Provisional
	for _, observation := range observations {
		if value, present := observation.Exact(); present {
			exact = append(exact, value)
		} else if value, present := observation.Provisional(); present {
			missing = append(missing, value)
		} else {
			return ownership.DocumentScope{}, fmt.Errorf("document scope requires a qualified namespace")
		}
	}
	return ownership.NewDocumentScope(exact, missing)
}
