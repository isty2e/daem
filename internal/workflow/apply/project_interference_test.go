package apply

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/outputtest"
)

// Intervene through the real registry, without touching the approved destination.
func registerProjectInterference(t *testing.T, paths daempaths.Paths, path string, unit output.Footprint, reservation bool) {
	t.Helper()
	physical, err := mutation.ObservePersistedDirectoryEntryAuthority(path)
	if err != nil {
		t.Fatal(err)
	}
	address, err := ownership.NewManagedAddress(physical.Exact(), unit)
	if err != nil {
		t.Fatal(err)
	}
	manifest, state := paths.ManifestPath, paths.StatefilePath
	if !reservation {
		dir := t.TempDir()
		manifest, state = filepath.Join(dir, "daem.toml"), filepath.Join(dir, "state.json")
	}
	entry, err := mutation.ObservePersistedDirectoryEntryAuthority(state)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := stateauthority.New(entry.Exact(), manifest)
	if err != nil {
		t.Fatal(err)
	}
	var claim ownership.Claim
	if reservation {
		claim, err = ownership.NewReservedClaim(address, owner, "pending")
	} else {
		claim, err = ownership.NewActiveClaim(address, owner)
	}
	if err != nil {
		t.Fatal(err)
	}
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	current, err := store.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	expected := ownership.NoClaim()
	if prior, ok := current.Exact(address); ok {
		expected, _ = ownership.PresentClaim(prior)
	}
	replacement, _ := ownership.PresentClaim(claim)
	if _, err := store.Apply(t.Context(), address, expected, replacement, physical.Reference(), entry.Reference()); err != nil {
		t.Fatal(err)
	}
}

func projectServerPair(t *testing.T) (string, daempaths.Paths) {
	t.Helper()
	paths := documentProtectionCommandFixture(t, false)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(paths.ManifestRoot, "agent-root"))
	writeApplyFile(t, paths.ManifestPath, `version=1
targets=['pi']
[[mcp_server]]
name='context7'
scope='project'
transport='stdio'
command='node'
args=['server.js']
[[mcp_server]]
name='other'
scope='project'
transport='stdio'
command='other'
`)
	relockPaths(t, paths)
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	return paths.ManifestRoot, paths
}

func changeProjectServer(t *testing.T, paths daempaths.Paths) {
	t.Helper()
	body, err := os.ReadFile(paths.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, paths.ManifestPath, strings.Replace(string(body), "server.js", "next.js", 1))
	relockPaths(t, paths)
}

func TestProjectSettingRechecksApproval(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record bool
		change string
	}{
		{"record with foreign claim", true, "foreign"},
		{"record after destination change", true, "destination"},
		{"update with own reservation", false, "reserved"},
		{"update after destination change", false, "destination"},
		{"update after unrelated claim", false, "unrelated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, paths := projectServerPair(t)
			live := filepath.Join(root, aggregate.PiProjectMCPConfigPath)
			if tc.record {
				applyPaths(t, settingReleaseInput(t, paths, entity.KindMCPServer, "context7", target.TargetPi, target.ScopeProject, ""))
				relockPaths(t, paths)
			} else {
				changeProjectServer(t, paths)
			}
			input := CommandInput{ManifestPath: paths.ManifestPath, ManageUnmanagedMatches: tc.record}
			plan, err := PlanWrite(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			decision := requireApplyMCPAggregateDecision(t, plan.Reconciliation, "context7")
			if !decision.MutatesState() || decision.MutatesHost() == tc.record {
				t.Fatalf("unexpected approved decision: %s (%s)", decision.Kind(), decision.Reason())
			}
			unit := decision.Contract().Address().Footprint()
			switch tc.change {
			case "unrelated":
				registerProjectInterference(t, paths, filepath.Join(root, "other.json"), unit, false)
				again, err := PlanWrite(t.Context(), input)
				if err != nil {
					t.Fatal(err)
				}
				defer again.Close()
				if !plan.lifecycle.authorityEvidence.authorityFingerprint.Equal(again.lifecycle.authorityEvidence.authorityFingerprint) {
					t.Fatal("an unrelated claim changed the approved authority")
				}
				if _, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{PlanWasDisclosed: true}); err != nil {
					t.Fatal(err)
				}
				return
			case "destination":
				writeApplyFile(t, live, "{}\n")
			default:
				registerProjectInterference(t, paths, live, unit, tc.change == "reserved")
				if _, err := buildApplyAuthorityEvidence(t.Context(), plan.lifecycle.planned); err == nil {
					t.Fatal("authorized a new registry snapshot against stale project decisions")
				}
			}
			stateUnchanged, fileUnchanged := keepSettingFile(t, paths.StatefilePath), keepSettingFile(t, live)
			result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{PlanWasDisclosed: true})
			if err == nil || result.ExecutionAttempted {
				t.Fatalf("stale plan passed the first effect boundary: %v", err)
			}
			stateUnchanged()
			fileUnchanged()
		})
	}
}

func TestProjectClaimAfterSettingReleaseStopsRemainder(t *testing.T) {
	root, paths := projectServerPair(t)
	changeProjectServer(t, paths)
	input := settingReleaseInput(t, paths, entity.KindMCPServer, "other", target.TargetPi, target.ScopeProject, "")
	plan, err := PlanWrite(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	live := filepath.Join(root, aggregate.PiProjectMCPConfigPath)
	unchanged := keepSettingFile(t, live)
	update := requireApplyMCPAggregateDecision(t, plan.Reconciliation, "context7")
	if !update.MutatesHost() {
		t.Fatal("expected host update after release")
	}
	var intervened bool
	result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{
		PlanWasDisclosed: true,
		NativeFilesystem: &releaseInterruption{recoveryDir: paths.RecoveryDir, afterSettlement: func() error {
			registerProjectInterference(t, paths, live, update.Contract().Address().Footprint(), false)
			intervened = true
			return nil
		}},
	})
	if !intervened || err == nil || !result.PathReleaseProgress.Retired() || result.RemainderAttempted {
		t.Fatalf("intervened=%v release=%+v remainder=%v: %v", intervened, result.PathReleaseProgress, result.RemainderAttempted, err)
	}
	unchanged()
	rows := loadApplyStatefile(t, paths.StatefilePath).ManagedAggregates()
	if len(rows) != 1 || rows[0].Subject() != update.Subject() {
		t.Fatal("release was rolled back or the remaining record was lost")
	}
}

func TestProjectRetireAbsentRechecksOldAddress(t *testing.T) {
	for _, change := range []string{"reservation", "reappeared"} {
		t.Run(change, func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			const base = "version=1\ntargets=['codex']\n"
			writeApplyFile(t, paths.ManifestPath, base+`[[agent_config]]
id='prefs'
path='prefs.toml'
source='preferences.toml'
ownership='document'
`)
			relockPaths(t, paths)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			applyPaths(t, input)
			live := filepath.Join(paths.ManifestRoot, ".codex", "prefs.toml")
			if err := os.Remove(live); err != nil {
				t.Fatal(err)
			}
			writeApplyFile(t, paths.ManifestPath, base)
			relockPaths(t, paths)
			plan, err := PlanWrite(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			if decisions := plan.Reconciliation.ManagedPaths(); len(decisions) != 1 || decisions[0].Kind() != reconcile.ManagedPathRetireAbsent {
				t.Fatal("expected to retire only the missing file record")
			}
			if change == "reservation" {
				registerProjectInterference(t, paths, live, output.WholePathFootprint(), true)
			} else {
				writeApplyFile(t, live, "keep=true\n")
			}
			stateUnchanged, registryUnchanged := keepSettingFile(t, paths.StatefilePath), keepSettingFile(t, paths.OwnershipRegistryPath)
			result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{PlanWasDisclosed: true})
			if err == nil || result.ExecutionAttempted {
				t.Fatalf("retired a stale address: %v", err)
			}
			stateUnchanged()
			registryUnchanged()
			if change == "reappeared" {
				assertApplyFileContent(t, live, "keep=true\n")
			} else if _, err := os.Lstat(live); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("missing file changed: %v", err)
			}
		})
	}
}

func TestNamedProjectSettingRejectsForeignClaim(t *testing.T) {
	for _, mode := range []string{"keys", "document"} {
		t.Run(mode, func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, true)
			keys := []string{"/model"}
			name := "config.toml"
			if mode == "document" {
				keys = nil
				name = "prefs.toml"
				writeApplyFile(t, paths.ManifestPath, `version=1
targets=['codex']
[[agent_config]]
id='preferences'
path='prefs.toml'
source='preferences.toml'
ownership='document'
`)
				relockPaths(t, paths)
			}
			selected, err := ParseNamedSelection([]string{"agent-config/preferences"}, keys)
			if err != nil {
				t.Fatal(err)
			}
			input := CommandInput{ManifestPath: paths.ManifestPath, NamedSelection: selected}
			live := filepath.Join(paths.ManifestRoot, ".codex", name)
			clear, err := PlanDryRun(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			defer clear.Close()
			if clear.Reconciliation.HasErrors() || clear.PreviewFingerprint == "" {
				t.Fatal("expected an approvable named setting before the foreign claim")
			}
			registerProjectInterference(t, paths, live, outputtest.KeyFootprint(t, "model"), false)
			preview, err := PlanDryRun(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			defer preview.Close()
			if !preview.Reconciliation.HasErrors() || preview.PreviewFingerprint != "" {
				t.Fatal("named selection issued approval for a competing project setting")
			}
			plan, err := PlanWrite(t.Context(), input)
			if err == nil {
				plan.Close()
				t.Fatal("competing named setting was executable")
			}
		})
	}
}
