// Package nativeconfig owns command-local native input/profile composition.
// Reconciliation belongs to readiness; prospective lock generation does not
// import this observation boundary.
package nativeconfig

import (
	"context"

	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/encoding/toml"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/lock"
	sourceresolution "github.com/isty2e/daem/internal/supply/source/resolution"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

func DocumentLimits() configdocument.Limits {
	return configdocument.Limits{
		MaximumBytes: recovery.MaximumRecoveryBackupFileBytes,
		MaximumDepth: tomlsyntax.MaximumDepth,
	}
}

func ResolveSourceEpoch(ctx context.Context, paths daempaths.Paths, environment desired.Environment, file lock.File, selection targetselection.Selection) (lockobserve.SourceEpoch, error) {
	return lockobserve.ResolveSelectedSourceEpoch(ctx, sourceresolution.NewObservationBatch(paths, nil), environment, file, selection, DocumentLimits(), lockobserve.SourceScope{})
}
