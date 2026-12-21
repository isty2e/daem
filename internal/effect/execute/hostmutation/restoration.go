package hostmutation

import (
	"context"

	"github.com/isty2e/daem/internal/effect/execute/controlwitness"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

type Restoration struct {
	operation *Operation
	control   *controlwitness.Guard
	sources   *Backups
	original  *physicalwork.Budget
	codecs    aggregate.CodecCatalog
	scratch   *RollbackScratch
	entries   []*hostRollbackEntry
}

func (operation *Operation) StageRestoration(
	ctx context.Context,
	original *physicalwork.Budget,
	control *controlwitness.Guard,
	sources *Backups,
	actions []RestorationAction,
	codecs aggregate.CodecCatalog,
) (*Restoration, error) {
	restoration := &Restoration{
		operation: operation, control: control, sources: sources,
		original: original, codecs: codecs,
	}
	if err := restoration.stage(ctx, actions); err != nil {
		return nil, err
	}
	return restoration, nil
}

func (restoration *Restoration) Cleanup(ctx context.Context) error {
	if restoration == nil {
		return nil
	}
	return restoration.scratch.Cleanup(ctx)
}
