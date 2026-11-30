package relationhost

import (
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
		return relationobserve.BatchSpec{}, err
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
			return relationobserve.BatchSpec{}, err
		}
		spec.Correlations = append(spec.Correlations, relationobserve.Correlation{
			Key:    record.key,
			Result: result,
		})
	}
	return spec, nil
}
