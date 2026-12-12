package managementrelease

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/effect/fileset"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
)

func (operation *operation) requireSettledState(ctx context.Context, phase fileset.CommitPointPhase) error {
	for _, control := range operation.release.Controls() {
		if control.Role != journalrecord.ReleaseState {
			continue
		}
		digest := control.BeforeSHA256
		if phase == fileset.CommitPointAfter && control.AfterSHA256 != "" {
			digest = control.AfterSHA256
		}
		if err := fileset.RequireControlImage(ctx, operation.statePath, digest, 0, operation.options.Work); err != nil {
			return fmt.Errorf("management release State differs from its settled phase: %w", err)
		}
	}
	return nil
}
