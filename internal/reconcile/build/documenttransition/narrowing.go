package documenttransition

import (
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

var ErrNativeDocumentBaseline = errors.New("valid native whole-document ownership record is required")

// ValidateNativeDocumentBaseline checks recorded whole ownership independently of
// the current document. Preparation performs this check before parsing.
func ValidateNativeDocumentBaseline(baseline durable.ManagedPathState) error {
	_, err := nativeDocumentBaselineOwner(baseline)
	return err
}

func nativeDocumentBaselineOwner(baseline durable.ManagedPathState) (entity.ID, error) {
	owner, entityBacked := topologyprojection.EntityID(baseline.Subject())
	targets := baseline.ConsumerTargets()
	if !entityBacked || baseline.ContentKind() != realization.PathProjectionFile ||
		len(targets) != 1 || baseline.FileMode()&0o111 != 0 {
		return entity.ID{}, ErrNativeDocumentBaseline
	}
	expectedSubject, err := aggregate.AgentConfigDocumentSubject(owner, targets[0], baseline.Scope())
	if err != nil || expectedSubject != baseline.Subject() {
		return entity.ID{}, ErrNativeDocumentBaseline
	}
	if err := baseline.ContentHash().Validate(); err != nil {
		return entity.ID{}, fmt.Errorf("%w: %v", ErrNativeDocumentBaseline, err)
	}
	return owner, nil
}

// MatchesNativeDocumentPlacement reports whether a selected document is at
// the recorded whole-file destination.
func MatchesNativeDocumentPlacement(baseline durable.ManagedPathState, document aggregate.DocumentAddress) bool {
	targets := baseline.ConsumerTargets()
	return len(targets) == 1 && targets[0] == document.Target() &&
		baseline.Scope() == document.Scope() && baseline.Destination() == document.AggregateRoot()
}
