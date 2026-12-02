package publication

import (
	"fmt"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
)

// PublicationError retains the storage outcome when a commit was attempted
// but no qualified journal could be returned. Recovery inspects Directory.
type PublicationError struct {
	directory string
	outcome   mutationfs.CommitOutcome
	cause     error
}

func (failure *PublicationError) Error() string {
	return fmt.Sprintf("journal publication at %q has outcome %q: %v", failure.directory, failure.outcome.State(), failure.cause)
}

func (failure *PublicationError) Directory() string                 { return failure.directory }
func (failure *PublicationError) Outcome() mutationfs.CommitOutcome { return failure.outcome }
func (failure *PublicationError) Unwrap() error                     { return failure.cause }

func NewPublicationError(directory string, outcome mutationfs.CommitOutcome, cause error) *PublicationError {
	return &PublicationError{directory, outcome, cause}
}

func nativePublicationError(directory string, outcome mutationfs.CommitOutcome, cause error) error {
	return fmt.Errorf("native %w", NewPublicationError(directory, outcome, cause))
}
