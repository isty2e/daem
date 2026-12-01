package attach

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe/codexplugin"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/recoverygate"
)

// Prepared retains the exact claims and the home to disclose
// before confirmation. Only a newly qualified matching selection may commit.
type Prepared struct {
	paths    daempaths.Paths
	original codexhostpath.Home
	ids      []string
	leases   mutation.Store
	store    carrierclaim.Store
	baseline evidence
}

func Prepare(ctx context.Context, request Request) (Prepared, error) {
	var prepared Prepared
	if ctx == nil {
		return prepared, fmt.Errorf("Codex attachment requires context")
	}
	if err := ctx.Err(); err != nil {
		return prepared, err
	}
	ids, err := selectedIDs(request.IDs)
	if err != nil {
		return prepared, err
	}
	paths, err := daempaths.Resolve(request.ManifestPath)
	if err != nil {
		return prepared, err
	}
	original, err := codexhostpath.SelectOriginalHome(paths.ManifestRoot, request.OriginalHome)
	if err != nil {
		return prepared, err
	}
	leases, err := mutation.NewStore(paths.DataDir)
	if err != nil {
		return prepared, err
	}
	paths, err = paths.WithDataDir(leases.DataDir())
	if err != nil {
		return prepared, err
	}

	barrier, err := recoverygate.NewEffectAuthority(ctx, paths)
	if err != nil {
		return prepared, err
	}
	if err := barrier.Validate(ctx); err != nil {
		return prepared, err
	}
	store, err := carrierclaim.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		return prepared, err
	}
	prepared = Prepared{paths: paths, original: original, ids: ids, leases: leases, store: store}
	prepared.baseline, err = prepared.observe(ctx)
	return prepared, err
}

func (prepared Prepared) observe(ctx context.Context) (evidence, error) {
	var observed evidence
	registry, owner, err := prepared.store.LoadForSelectedAuthority(ctx, prepared.paths.StatefilePath, prepared.paths.ManifestPath)
	if err != nil {
		return observed, err
	}
	state, err := statefile.LoadOptional(ctx, prepared.paths.StatefilePath)
	if err != nil {
		return observed, err
	}

	claims, err := selectClaims(registry, owner, prepared.ids)
	if err != nil {
		return observed, err
	}
	observed.registry = registry
	observed.records = make([]record, 0, len(claims))
	unfinished := state.UnfinishedCodexPlugins(owner)
	budget := physicalwork.NewCaptureBudget(nil)
	home, observationErr := codexplugin.ObserveHomeAt(ctx, prepared.original, budget)
	var observation codexplugin.SelectedConfigObservation
	if observationErr == nil {
		observed.home = home.Reference()
		observation, observationErr = home.ReadConfig(ctx, nil)
		if observationErr == nil {
			observed.configPath = home.ConfigPath()
		}
	}

	for _, claim := range claims {
		row, err := assessClaim(claim, unfinished.Overlaps(claim.Identity()), observed.home, observation, observationErr)
		if err != nil {
			return evidence{}, err
		}
		observed.records = append(observed.records, record{claim: claim, row: row})
	}
	return observed, ctx.Err()
}
