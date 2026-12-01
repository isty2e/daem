package relationhost

import (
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
	home, readErr := observecodexplugin.ObserveHome(input.context, input.Paths, budget)
	var observation observecodexplugin.SelectedConfigObservation
	spec := relationobserve.BatchSpec{Correlations: make([]relationobserve.Correlation, 0, len(records))}
	if readErr == nil {
		authority, err := relationobserve.NewAuthorityPath(home.ConfigPath(), target.TargetCodex, target.ScopeGlobal)
		if err != nil {
			return relationobserve.BatchSpec{}, err
		}
		spec.AuthorityPaths = []relationobserve.AuthorityPath{authority}
		observation, readErr = home.ReadConfig(input.context, input.ReadFile)
	}

	for _, record := range records {
		if record.scope != target.ScopeGlobal {
			return relationobserve.BatchSpec{}, fmt.Errorf(
				"Codex plugin relation scope %q is not observable",
				record.scope,
			)
		}
		var result relationobserve.CorrelationResult
		err := readErr
		if err == nil {
			result, err = observation.Correlate(record.key)
		}
		if err != nil {
			result, err = input.unavailableCodexCorrelation(record.key, home, err)
			if err != nil {
				return relationobserve.BatchSpec{}, err
			}
		}
		spec.Correlations = append(spec.Correlations, relationobserve.Correlation{
			Key:    record.key,
			Result: result,
		})
	}
	return spec, nil
}

func (input Input) unavailableCodexCorrelation(key relationobserve.CorrelationKey, home observecodexplugin.HomeObservation, cause error) (relationobserve.CorrelationResult, error) {
	if err := input.context.Err(); err != nil {
		return relationobserve.CorrelationResult{}, err
	}
	var unavailable observecodexplugin.InventoryUnavailable
	if !input.assessment || !errors.As(cause, &unavailable) {
		return relationobserve.CorrelationResult{}, cause
	}

	result := relationobserve.Correlate(key.ExpectedRelation(), relationobserve.UnavailableInventory())
	if home.Reference().IsZero() {
		return result, nil
	}
	return result.InNamespace(home.Reference())
}
