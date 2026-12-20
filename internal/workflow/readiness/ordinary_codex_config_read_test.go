package readiness

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/observe/codexplugin"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/filesnapshot"
	managedhostpath "github.com/isty2e/daem/internal/output/hostpath/managed"
	"github.com/isty2e/daem/internal/realization/aggregate"
	aggregatecodec "github.com/isty2e/daem/internal/realization/aggregate/codec"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

func TestOrdinaryCodexConfigReaderReusesPhysicalHomeThroughAlias(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		directory bool
	}{
		{name: "content"},
		{name: "unavailable", directory: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			home := filepath.Join(root, "actual")
			alias := filepath.Join(root, ".codex")
			if err := os.Mkdir(home, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(home, alias); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", root)
			t.Setenv("CODEX_HOME", alias)
			paths := resolveTestPaths(t, filepath.Join(root, "daem.toml"))
			config := filepath.Join(home, "config.toml")
			const original = "model='original'\n"
			if scenario.directory {
				if err := os.Mkdir(config, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				requireNativePreparationFile(t, config, []byte(original))
			}

			subject := testLockedMCPSubjectFor(t, "context7", target.TargetCodex, target.ScopeGlobal)
			desired, present, err := subject.ManagedAggregateContribution()
			if err != nil || !present {
				t.Fatalf("fixture has no managed Codex MCP contribution: %v", err)
			}
			selection, err := targetselection.ForAvailableTargets([]target.Target{target.TargetCodex}, nil)
			if err != nil {
				t.Fatal(err)
			}
			budget := physicalwork.NewPathBudget()
			resolver := managedhostpath.Resolver(paths, nil).Resolve
			observations, err := observeAggregateDocuments(t.Context(), resolver, []aggregate.SubjectContribution{desired}, selection, aggregatecodec.Catalog(), budget)
			if err != nil {
				t.Fatal(err)
			}
			reader, err := assessmentConfigReader(nil, observations.sharedReads)
			if err != nil {
				t.Fatal(err)
			}
			pluginHome, err := codexplugin.ObserveHome(t.Context(), paths, budget)
			if err != nil {
				t.Fatal(err)
			}

			if !scenario.directory {
				if _, _, err := reader(t.Context(), config, int64(len(original)-1)); !errors.Is(err, filesnapshot.ErrLimitExceeded) {
					t.Fatalf("shared image bypassed the second reader's size limit: %v", err)
				}
			}
			if err := os.Remove(config); err != nil {
				t.Fatal(err)
			}
			requireNativePreparationFile(t, config, []byte("model='later'\n"))
			content, exists, err := reader(t.Context(), filepath.Join(pluginHome.Reference().Locator(), "config.toml"), 1024)
			if scenario.directory {
				if !errors.Is(err, observe.DocumentReadWrongType) {
					t.Fatalf("plugin read lost retained unavailability: exists=%t error=%v", exists, err)
				}
			} else if err != nil || !exists || string(content) != original {
				t.Fatalf("plugin read did not reuse the captured config: %q exists=%t error=%v", content, exists, err)
			}
		})
	}
}
