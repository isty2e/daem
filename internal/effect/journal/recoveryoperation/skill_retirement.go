package recoveryoperation

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/assurance/durable"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
)

// SkillRetirement holds the exact active record's retirement continuation. It
// uses the existing prepared-control witness; it does not replay host effects.
type SkillRetirement struct {
	prepared *RetirementContinuation
}

func PrepareSkillRetirement(ctx context.Context, source journalinventory.ActiveJournal, budget *physicalwork.Budget, filesystem mutationfs.RootedStore, codec durable.SnapshotCodec) (*SkillRetirement, error) {
	if _, ok := source.Record().Skill(); !ok || codec == nil || budget == nil {
		return nil, fmt.Errorf("skill retirement requires a published skill journal and state codec")
	}
	if budget.RequireCapturePending() == nil {
		// Skill member removals are guarded leaf unlinks. None allocates a
		// whole-output logical-removal slot in the shared recovery namespace.
		if err := budget.AdmitRemovalDemands(recovery.RemovalDemandSet{}); err != nil {
			return nil, err
		}
	}
	identity := source.Identity()
	fingerprint := identity.JournalAuthorityFingerprint()
	record, err := retirement.NewRecord(identity.OperationID(), fingerprint, retirement.PhasePrepared)
	if err != nil {
		return nil, err
	}
	prepared, err := prepareRetirement(ctx, retirementExecution{
		record: record, activePath: source.OperationDir(), activeAuthority: source.PhysicalAuthority(), journalFingerprint: fingerprint, start: retirementStartActive,
	}, filepath.Dir(source.OperationDir()), physicalwork.MaximumPhysicalPathDepth, budget, filesystem, codec)
	if err != nil {
		return nil, err
	}
	prepared.journalDecoder = journalrecord.DecodeSkillSnapshot
	return &SkillRetirement{prepared: prepared}, nil
}

func (r *SkillRetirement) Close() error { return r.prepared.Close() }

// Complete persists the prepared retirement fence only after the caller's
// guarded terminal validation succeeds. An interrupted Complete resumes by
// matching that exact fence to its active journal.
func (r *SkillRetirement) Complete(ctx context.Context, validateTerminal func(context.Context) error) error {
	if ctx == nil || r == nil || r.prepared == nil || validateTerminal == nil {
		return fmt.Errorf("skill retirement requires terminal validation")
	}
	prepared := r.prepared
	prepared.mu.Lock()
	defer prepared.mu.Unlock()
	if prepared.closed || prepared.consumed {
		return fmt.Errorf("skill retirement was already consumed")
	}
	if err := validateTerminal(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	prepared.consumed = true
	return executePreparedRetirement(ctx, prepared, nil)
}
