package inventory

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/journal/retirement"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
)

// ErrInterruptedApply reports an active or prepared apply journal.
var ErrInterruptedApply = errors.New("interrupted apply operation found")

// ErrIncompleteJournalCleanup reports retained or finalizing journal cleanup.
var ErrIncompleteJournalCleanup = errors.New("journal cleanup is incomplete")

// RequireClear permits mutation only for clean inventory or inert finalized GC residue.
func RequireClear(ctx context.Context, recoveryRoot string, options Options) error {
	inventory, err := LoadRoot(ctx, recoveryRoot, options)
	if err != nil {
		return err
	}
	switch inventory.Decision().State() {
	case retirement.StateClean, retirement.StateFinalized:
		return nil
	case retirement.StateActive, retirement.StatePrepared:
		return fmt.Errorf("%w; run: daem recover --dry-run", ErrInterruptedApply)
	case retirement.StateRetained,
		retirement.StateFinalizing:
		return fmt.Errorf("%w; run: daem recover --dry-run", ErrIncompleteJournalCleanup)
	case retirement.StateBlocked:
		return fmt.Errorf("recovery inventory is blocked: %s", inventory.Decision().Detail())
	default:
		return fmt.Errorf("recovery inventory classification is invalid")
	}
}

// ReopenPublished requires the active revision and directory object established by
// storage. An observation failure is returned as its original error chain rather
// than reduced to a printable blocked-inventory diagnostic.
func ReopenPublished(ctx context.Context, directory, fingerprint string, object mutationfs.EntryIdentity, options Options) (ActiveJournal, error) {
	physical, err := NewActiveAuthority(object)
	if err != nil {
		return ActiveJournal{}, err
	}
	revision, err := retirement.NewIdentity(filepath.Base(directory), fingerprint)
	if err != nil {
		return ActiveJournal{}, err
	}
	observed, err := loadRoot(ctx, filepath.Dir(directory), options, true)
	if err != nil {
		return ActiveJournal{}, err
	}
	decision := observed.Decision()
	if decision.State() != retirement.StateActive || observed.active == nil {
		return ActiveJournal{}, fmt.Errorf("published journal is not active (%s): %s", decision.State(), decision.Detail())
	}
	if !observed.active.MatchesRevision(revision, directory, physical) {
		return ActiveJournal{}, fmt.Errorf("reopened journal does not match the published revision and directory")
	}
	return *observed.active, nil
}
