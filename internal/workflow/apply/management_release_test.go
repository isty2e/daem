package apply

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/desired/entity"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/subprocess"
	"github.com/isty2e/daem/internal/target"
	workflowrecover "github.com/isty2e/daem/internal/workflow/recover"
)

func TestReleaseDedicatedDocumentKeepsLocalEdits(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	writeApplyFile(t, paths.ManifestPath, `version=1
targets=['pi']
[[agent_config]]
id='review'
scope='project'
path='prompts/review.md'
ownership='document'
source='./review.md'
`)
	source := filepath.Join(paths.ManifestRoot, "review.md")
	live := filepath.Join(paths.ManifestRoot, ".pi", "prompts", "review.md")
	writeApplyFile(t, source, "review\n")
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	assertApplyFileContent(t, live, "review\n")
	writeApplyFile(t, live, "local edit\n")
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}

	input := settingReleaseInput(t, paths, entity.KindAgentConfig, "review", target.TargetPi, target.ScopeProject, "")
	result := applyPaths(t, input)
	if len(result.PathReleases) != 1 || !result.PathReleaseProgress.Retired() || len(loadApplyStatefile(t, paths.StatefilePath).ManagedPaths()) != 0 {
		t.Fatal("dedicated document was not released")
	}
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := store.Load(t.Context())
	if err != nil || len(registry.Claims()) != 0 || len(registry.DocumentBindings()) != 0 {
		t.Fatalf("release left a document claim or binding: %v", err)
	}
	assertApplyFileContent(t, live, "local edit\n")
	if retry := applyPaths(t, input); retry.ActionCount != 0 {
		t.Fatal("release was not idempotent")
	}
}

func installedExternalCarrier(t *testing.T, scope target.Scope) (daempaths.Paths, string) {
	t.Helper()
	root, manifest, _, _, locked, subject := writeApplyClaudePluginCarrierCommandFixtureForScope(t, scope)
	paths := applyTestPaths(t, root)
	present := exactClaudeCarrierObservations(t, locked, subject, scope)
	adopt, err := PlanWrite(t.Context(), CommandInput{ManifestPath: manifest, RelationObservations: &present, ManageUnmanagedMatches: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ExecuteWithOptions(t.Context(), adopt, ExecuteOptions{RelationObservations: &present}); err != nil {
		t.Fatal(err)
	}
	claims := loadCarrierClaimsForScope(t, root, manifest, scope)
	if len(claims) != 1 {
		t.Fatal("missing initial claim")
	}
	identity := claims[0].Identity()
	return paths, identity.RelationSubject().Key()
}

func TestReleaseExcludedCarrierWithoutRecipe(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			paths, id := installedExternalCarrier(t, scope)
			root, manifest := paths.ManifestRoot, paths.ManifestPath
			before, statErr := os.Stat(paths.StatefilePath)
			input := settingReleaseInput(t, paths, entity.KindExtension, id, target.TargetClaudeCode, scope, "")
			approval, err := PlanWrite(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			if len(approval.Reconciliation.CarrierAbsences()) != 0 || len(approval.CarrierReleases) != 1 {
				t.Fatal("release planned a carrier removal")
			}
			calls := 0
			executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{Runner: func(context.Context, subprocess.CommandRequest) subprocess.CommandResult {
				calls++
				return subprocess.CommandResult{}
			}})
			result, err := ExecuteWithOptions(t.Context(), approval, ExecuteOptions{PlanWasDisclosed: true, HostRouteExecutor: executor})
			if err != nil || calls != 0 || len(result.CarrierReleases) != 1 || !result.PathReleaseProgress.Retired() || result.ActionCount != 1 {
				t.Fatalf("release: calls=%d actions=%d err=%v", calls, result.ActionCount, err)
			}
			assertNoAdoptedCarrierClaim(t, root, manifest, scope)
			if scope == target.ScopeGlobal {
				after, err := os.Stat(paths.StatefilePath)
				if errors.Is(statErr, os.ErrNotExist) {
					if !errors.Is(err, os.ErrNotExist) {
						t.Fatal("registry release created State")
					}
				} else if statErr != nil || err != nil || !os.SameFile(before, after) {
					t.Fatal("registry release rewrote State")
				}
			}
			if retry := applyPaths(t, input); retry.ActionCount != 0 {
				t.Fatal("repeated carrier release changed management")
			}
		})
	}
}

func TestReleaseExcludedCarrierBeforeIndependentWork(t *testing.T) {
	for _, tc := range []struct {
		name        string
		interrupted bool
	}{{"continue", false}, {"recover", true}} {
		t.Run(tc.name, func(t *testing.T) {
			paths, id := installedExternalCarrier(t, target.ScopeGlobal)
			writeApplyFile(t, paths.ManifestPath, `version=1
targets=['claude-code','codex']
[instructions.project]
source='./rules.md'
targets=['codex']
`)
			writeApplyFile(t, filepath.Join(paths.ManifestRoot, "rules.md"), "project rules\n")
			input := settingReleaseInput(t, paths, entity.KindExtension, id, target.TargetClaudeCode, target.ScopeGlobal, "")
			approved, err := PlanWrite(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			result, err := ExecuteWithOptions(t.Context(), approved, ExecuteOptions{NativeFilesystem: &releaseInterruption{loseWitness: tc.interrupted}})
			live := filepath.Join(paths.ManifestRoot, "AGENTS.md")
			if !tc.interrupted {
				if err != nil || !result.RemainderAttempted || len(result.CarrierReleases) != 1 || result.ActionCount != 2 {
					t.Fatalf("mixed release: %v %d actions", err, result.ActionCount)
				}
				assertApplyFileContent(t, live, "project rules\n")
			} else {
				if err == nil || result.RemainderAttempted || len(result.CarrierReleases) != 0 || result.ActionCount != 0 {
					t.Fatalf("unconfirmed release: %v %d actions", err, result.ActionCount)
				}
				writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n")
				recovery, err := workflowrecover.Plan(t.Context(), workflowrecover.PlanInput{ManifestPath: paths.ManifestPath})
				if err != nil {
					t.Fatal(err)
				}
				defer recovery.Close()
				if _, err := workflowrecover.Execute(t.Context(), recovery, workflowrecover.ExecuteOptions{}); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(live); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("recovery performed remaining work")
				}
				assertApplyFileContent(t, paths.ManifestPath, "version=1\ntargets=['codex']\n")
			}
			assertNoAdoptedCarrierClaim(t, paths.ManifestRoot, paths.ManifestPath, target.ScopeGlobal)
		})
	}
}
