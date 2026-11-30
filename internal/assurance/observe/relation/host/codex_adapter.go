package relationhost

import (
	"context"
	"errors"
	"fmt"

	observecodexplugin "github.com/isty2e/daem/internal/assurance/observe/codexplugin"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/target"
)

func codexPluginObserver() passiveObserver {
	return passiveObserver{
		carrier: desiredextension.CarrierCodexPlugin,
		observe: observeCodexPlugins,
	}
}

func observeCodexPlugins(input Input, records []carrierRecord) (relationobserve.BatchSpec, error) {
	budget := input.PathBudget
	if budget == nil {
		budget = physicalwork.NewPathBudget()
	}
	observation, err := observecodexplugin.ObserveSelectedConfig(input.context, input.Paths, budget, input.ReadFile)
	if err != nil {
		if !input.canReportUnavailableCodex(err) {
			return relationobserve.BatchSpec{}, err
		}
		return codexUnavailableCorrelations(records), nil
	}
	authorityPath, err := relationobserve.NewAuthorityPath(
		observation.ConfigPath(),
		target.TargetCodex,
		target.ScopeGlobal,
	)
	if err != nil {
		return relationobserve.BatchSpec{}, err
	}

	spec := relationobserve.BatchSpec{
		Correlations:   make([]relationobserve.Correlation, 0, len(records)),
		AuthorityPaths: []relationobserve.AuthorityPath{authorityPath},
		CodexHome:      observation.Home(),
	}
	for _, record := range records {
		if record.scope != target.ScopeGlobal {
			return relationobserve.BatchSpec{}, fmt.Errorf(
				"Codex plugin relation scope %q is not observable",
				record.scope,
			)
		}
		result, err := observation.Correlate(record.key)
		if err != nil {
			if !input.canReportUnavailableCodex(err) {
				return relationobserve.BatchSpec{}, err
			}
			result = unavailableCodexCorrelation(record.key).Result
		}
		spec.Correlations = append(spec.Correlations, relationobserve.Correlation{
			Key:    record.key,
			Result: result,
		})
	}
	return spec, nil
}

func (input Input) canReportUnavailableCodex(err error) bool {
	var unavailable observecodexplugin.InventoryUnavailable
	return input.reportUnavailable && input.context.Err() == nil &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) &&
		errors.As(err, &unavailable)
}

func codexUnavailableCorrelations(records []carrierRecord) relationobserve.BatchSpec {
	spec := relationobserve.BatchSpec{Correlations: make([]relationobserve.Correlation, 0, len(records))}
	for _, record := range records {
		spec.Correlations = append(spec.Correlations, unavailableCodexCorrelation(record.key))
	}
	return spec
}

func unavailableCodexCorrelation(key relationobserve.CorrelationKey) relationobserve.Correlation {
	return relationobserve.Correlation{Key: key, Result: relationobserve.Correlate(key.ExpectedRelation(), relationobserve.UnavailableInventory())}
}
