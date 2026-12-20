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
	workflowlist "github.com/isty2e/daem/internal/workflow/list"
	workflowstatus "github.com/isty2e/daem/internal/workflow/status"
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

func TestProjectInstructionRechecksOwnership(t *testing.T) {
	for _, change := range []string{"foreign", "reserved", "unrelated", "retire absent"} {
		t.Run(change, func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			live := filepath.Join(paths.ManifestRoot, "AGENTS.md")
			applyPaths(t, input)
			if _, err := os.Lstat(paths.OwnershipRegistryPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("ordinary project installation should not create a registry: %v", err)
			}
			if change == "retire absent" {
				if err := os.Remove(live); err != nil {
					t.Fatal(err)
				}
				writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n")
			} else {
				writeApplyFile(t, filepath.Join(paths.ManifestRoot, "instructions.md"), "updated\n")
			}
			relockPaths(t, paths)
			plan, err := PlanWrite(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			rows := plan.Reconciliation.ManagedPaths()
			if plan.lifecycle.planned.nativePlan != nil || len(rows) != 1 || !rows[0].MutatesState() || rows[0].MutatesHost() == (change == "retire absent") {
				t.Fatalf("expected an ordinary project change: %+v", rows)
			}
			claimPath := live
			if change == "unrelated" {
				claimPath = filepath.Join(paths.ManifestRoot, "other.md")
			}
			registerProjectInterference(t, paths, claimPath, output.WholePathFootprint(), change == "reserved")
			unchanged := keepSettingFile(t, paths.OwnershipRegistryPath)
			defer unchanged()
			state := keepSettingFile(t, paths.StatefilePath)
			_, approvalErr := buildApplyAuthorityEvidence(t.Context(), plan.lifecycle.planned)
			result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{PlanWasDisclosed: true})
			if change == "unrelated" {
				if approvalErr != nil || err != nil {
					t.Fatalf("unrelated claim blocked the update: %v, %v", approvalErr, err)
				}
				assertApplyFileContent(t, live, "updated\n")
				return
			}
			if approvalErr == nil || err == nil || result.ExecutionAttempted {
				t.Fatalf("accepted stale ownership: authority %v, execution %v, attempted %t", approvalErr, err, result.ExecutionAttempted)
			}
			state()
			if change == "retire absent" {
				if _, err := os.Lstat(live); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("retired path changed: %v", err)
				}
			} else {
				assertApplyFileContent(t, live, "ordinary instructions\n")
			}
		})
	}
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

func TestSettingCreateRechecksProvisionalAncestor(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	parent := filepath.Join(paths.ManifestRoot, ".codex", "extension-settings")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(parent, "Café.toml")
	location, err := mutation.ObserveDirectoryEntryAuthority(live)
	if err != nil {
		t.Fatal(err)
	}
	if _, provisional := location.Provisional(); !provisional {
		t.Skip("filesystem provides exact missing-path semantics")
	}
	writeApplyFile(t, paths.ManifestPath, `version=1
targets=['codex']
[[agent_config]]
id='prefs'
path='extension-settings/Café.toml'
source='./preferences.toml'
ownership='keys'
`)
	relockPaths(t, paths)
	input := CommandInput{ManifestPath: paths.ManifestPath}
	plan, err := PlanWrite(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if len(plan.Reconciliation.MutatingAggregates()) != 1 {
		t.Fatal("expected a planned setting creation")
	}

	registerProjectInterference(t, paths, parent, output.WholePathFootprint(), false)
	keepRegistry := keepSettingFile(t, paths.OwnershipRegistryPath)
	result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{PlanWasDisclosed: true})
	if err == nil || result.ExecutionAttempted {
		t.Fatalf("late ancestor claim reached execution: %v", err)
	}
	keepRegistry()
	for _, path := range []string{live, paths.StatefilePath} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected publication at %s: %v", path, err)
		}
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
				return
			}
			if _, err := os.Lstat(live); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("missing file changed: %v", err)
			}
			if err := os.Mkdir(live, 0o700); err != nil {
				t.Fatal(err)
			}
			fresh, err := PlanDryRun(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			defer fresh.Close()
			if actions := fresh.Reconciliation.ManagedPaths(); len(actions) != 1 || actions[0].Reason() != reconcile.ReasonOwnershipReserved {
				t.Fatalf("wrong file type masked the reservation on the retiring file: %+v", actions)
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

func disturbSettingRegistration(t *testing.T, paths daempaths.Paths, live, change string) {
	t.Helper()
	if change == "foreign" || change == "reservation" {
		registerProjectInterference(t, paths, live, outputtest.KeyFootprint(t, "model"), change == "reservation")
		return
	}
	store, err := ownershipstore.New(paths.OwnershipRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	current, err := store.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if change == "missing claim" {
		claim := current.Claims()[0]
		present, err := ownership.PresentClaim(claim)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Apply(t.Context(), claim.Address(), present, ownership.NoClaim()); err != nil {
			t.Fatal(err)
		}
		return
	}
	binding := current.DocumentBindings()[0]
	before, err := ownership.PresentDocumentBinding(binding)
	if err != nil {
		t.Fatal(err)
	}
	other, err := mutation.ObservePersistedDirectoryEntryAuthority(filepath.Join(paths.ManifestRoot, "other.toml"))
	if err != nil {
		t.Fatal(err)
	}
	intent, err := ownership.NewExactDocumentBindingIntent(binding.Owner(), binding.Destination(), before, ownership.NoDocumentBinding())
	if change == "moved binding" {
		intent, err = ownership.NewExactDocumentBindingTransferIntent(binding, other.Exact())
	}
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := ownership.NewDocumentBindingConvergence([]ownership.DocumentBindingIntent{intent})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := ownership.NewClaimConvergence(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConvergeRegistry(t.Context(), claims, bindings, other.Reference()); err != nil {
		t.Fatal(err)
	}
}

func TestProjectSettingRegistrationAfterInterference(t *testing.T) {
	for _, tc := range []struct {
		change string
		want   reconcile.ActionReason
	}{
		{"missing claim", reconcile.ReasonOwnershipClaimMissing},
		{"missing binding", reconcile.ReasonOwnershipStateConflict},
		{"moved binding", reconcile.ReasonOwnershipStateConflict},
		{"foreign", reconcile.ReasonOwnershipConflict},
		{"reservation", reconcile.ReasonOwnershipReserved},
	} {
		t.Run(tc.change, func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, true)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			applyPaths(t, input)
			live := filepath.Join(paths.ManifestRoot, ".codex", "config.toml")
			writeApplyFile(t, filepath.Join(paths.ManifestRoot, "preferences.toml"), "model='next'\n")
			relockPaths(t, paths)
			plan, err := PlanWrite(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()

			disturbSettingRegistration(t, paths, live, tc.change)
			state, registry, file := keepSettingFile(t, paths.StatefilePath), keepSettingFile(t, paths.OwnershipRegistryPath), keepSettingFile(t, live)
			result, err := ExecuteWithOptions(t.Context(), plan, ExecuteOptions{PlanWasDisclosed: true})
			if err == nil || result.ExecutionAttempted {
				t.Fatalf("stale registration passed approval: %v", err)
			}

			fresh, err := PlanDryRun(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			defer fresh.Close()
			actions := fresh.Reconciliation.Aggregates()
			if len(actions) != 1 {
				t.Fatalf("got %d aggregate actions", len(actions))
			}
			if actions[0].Reason() != tc.want || fresh.PreviewFingerprint != "" {
				t.Fatalf("fresh preview: %v, want %s without approval", actions[0].Reason(), tc.want)
			}
			state()
			registry()
			file()
		})
	}
}

func TestNewGlobalFileChecksEveryClaim(t *testing.T) {
	for _, tc := range []struct {
		name              string
		reserved, foreign string
		want              reconcile.ActionReason
	}{
		{"reservation", "model", "", reconcile.ReasonOwnershipReserved},
		{"foreign first", "z", "a", reconcile.ReasonOwnershipConflict},
		{"foreign last", "a", "z", reconcile.ReasonOwnershipConflict},
		{"another file", "other", "", reconcile.ReasonManagedExisting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			source := filepath.Join(paths.ManifestRoot, "preferences.toml")
			writeApplyFile(t, source, "model='one'\n")
			base := "version=1\ntargets=['codex']\n[instructions.project]\nsource='guide.md'\n"
			writeApplyFile(t, filepath.Join(paths.ManifestRoot, "guide.md"), "keep\n")
			writeApplyFile(t, paths.ManifestPath, base)
			relockPaths(t, paths)
			applyPaths(t, input)
			writeApplyFile(t, paths.ManifestPath, base+"[[agent_config]]\nid='prefs'\nscope='global'\npath='prefs.toml'\nsource='"+source+"'\nownership='document'\n")
			relockPaths(t, paths)
			live := filepath.Join(os.Getenv("CODEX_HOME"), "prefs.toml")
			writeApplyFile(t, live, "model='one'\n")
			reserved := live
			if tc.name == "another file" {
				reserved = filepath.Join(filepath.Dir(live), "other.toml")
				writeApplyFile(t, reserved, "other=1\n")
			}
			registerProjectInterference(t, paths, reserved, outputtest.KeyFootprint(t, tc.reserved), true)
			if tc.foreign != "" {
				registerProjectInterference(t, paths, live, outputtest.KeyFootprint(t, tc.foreign), false)
			}
			input.ManageUnmanagedMatches = true
			plan, err := PlanDryRun(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			for _, row := range plan.Reconciliation.ManagedPaths() {
				if filepath.Base(row.Destination().String()) == "prefs.toml" {
					if row.Reason() != tc.want {
						t.Fatalf("whole file: %s, want %s", row.Reason(), tc.want)
					}
					return
				}
			}
			t.Fatal("missing global file")
		})
	}
}

func TestReservedKeyMove(t *testing.T) {
	paths := documentProtectionCommandFixture(t, false)
	source := filepath.Join(paths.ManifestRoot, "preferences.toml")
	declare := func(name string) {
		t.Helper()
		writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n[[agent_config]]\nid='prefs'\nscope='project'\npath='"+name+"'\nsource='preferences.toml'\nownership='keys'\n")
		relockPaths(t, paths)
	}
	writeApplyFile(t, source, "model='one'\n")
	declare("old.toml")
	applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
	declare("new.toml")
	writeApplyFile(t, source, "model='two'\n")
	live := filepath.Join(paths.ManifestRoot, ".codex", "old.toml")
	registerProjectInterference(t, paths, live, outputtest.KeyFootprint(t, "model"), true)
	file, state, registry := keepSettingFile(t, live), keepSettingFile(t, paths.StatefilePath), keepSettingFile(t, paths.OwnershipRegistryPath)
	result, err := workflowstatus.Run(t.Context(), workflowstatus.CommandInput{ManifestPath: paths.ManifestPath})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]reconcile.ActionReason{}
	for _, row := range result.Reconciliation.Aggregates() {
		got[filepath.Base(row.DocumentAddress().AggregateRoot().String())] = row.Reason()
	}
	if got["old.toml"] != reconcile.ReasonOwnershipReserved || got["new.toml"] != reconcile.ReasonStaleLock {
		t.Fatalf("ownership and lock reasons: %v", got)
	}
	file()
	state()
	registry()
}

func TestGlobalSettingDiffRequiresItsOwnRegistration(t *testing.T) {
	for _, mode := range []string{"document", "keys"} {
		t.Run(mode, func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			source := filepath.Join(paths.ManifestRoot, "preferences.toml")
			writeApplyFile(t, source, "model='one'\n")
			writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n[[agent_config]]\nid='prefs'\nscope='global'\npath='prefs.toml'\nsource='"+source+"'\nownership='"+mode+"'\n")
			relockPaths(t, paths)
			applyPaths(t, CommandInput{ManifestPath: paths.ManifestPath})
			live := filepath.Join(os.Getenv("CODEX_HOME"), "prefs.toml")
			writeApplyFile(t, live, "model='two'\n")
			check := func(allowed bool) {
				t.Helper()
				status, err := workflowstatus.Run(t.Context(), workflowstatus.CommandInput{ManifestPath: paths.ManifestPath, ShowDiff: true})
				if err != nil {
					t.Fatal(err)
				}
				if len(status.Comparisons) != 1 {
					t.Fatalf("comparisons: %d", len(status.Comparisons))
				}
				for _, c := range status.Comparisons {
					disclosed := c.File != nil || c.Actual != "" && c.Desired != ""
					if allowed && !disclosed || !allowed && (c.Relation != "unavailable" || c.File != nil || c.Actual != "" || c.Desired != "" || c.Referent != "") {
						t.Fatalf("disclosure allowed=%t: %+v", allowed, c)
					}
				}
			}
			check(true)
			unit := output.WholePathFootprint()
			if mode == "keys" {
				unit = outputtest.KeyFootprint(t, "model")
			}
			registerProjectInterference(t, paths, live, unit, true)
			check(false)
		})
	}
}

func TestSettingModeChangeReservation(t *testing.T) {
	for _, scope := range []string{"project", "global"} {
		for _, change := range []string{"file to empty", "keys to file", "keys to unreadable file", "unreadable file alone"} {
			t.Run(scope+"/"+change, func(t *testing.T) {
				paths := documentProtectionCommandFixture(t, false)
				source := filepath.Join(paths.ManifestRoot, "preferences.toml")
				name, dir := filepath.Base(source), filepath.Join(paths.ManifestRoot, ".codex")
				if scope == "global" {
					name, dir = source, os.Getenv("CODEX_HOME")
				}
				live := filepath.Join(dir, "prefs.toml")
				declare := func(mode, body string) {
					t.Helper()
					writeApplyFile(t, source, body)
					writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n[[agent_config]]\nid='prefs'\nscope='"+scope+"'\npath='prefs.toml'\nsource='"+name+"'\nownership='"+mode+"'\n")
					relockPaths(t, paths)
				}
				input := CommandInput{ManifestPath: paths.ManifestPath}
				unit, count := outputtest.KeyFootprint(t, "model"), 2
				const body = "model='one'\nother='two'\n"
				if change == "file to empty" {
					declare("document", body)
					applyPaths(t, input)
					declare("keys", "# no managed settings\n")
					unit, count = output.WholePathFootprint(), 0
				} else {
					declare("keys", body)
					applyPaths(t, input)
					image, err := os.ReadFile(live)
					if err != nil {
						t.Fatal(err)
					}
					declare("document", string(image))
				}
				want := reconcile.ReasonOwnershipReserved
				if change == "unreadable file alone" {
					want = reconcile.ReasonMissingLiveObservation
				} else {
					registerProjectInterference(t, paths, live, unit, true)
					list, err := workflowlist.RunOutputs(t.Context(), workflowlist.Input{ManifestPath: paths.ManifestPath})
					if err != nil {
						t.Fatal(err)
					}
					blocked := list.Inventory.Blocked()
					if len(blocked) != 1 || blocked[0].Reason() != want {
						t.Fatalf("recorded blockers: %+v", blocked)
					}
				}

				file, state, registry := keepSettingFile(t, live), keepSettingFile(t, paths.StatefilePath), keepSettingFile(t, paths.OwnershipRegistryPath)
				if strings.Contains(change, "unreadable") {
					stat, err := os.Stat(live)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(live, 0); err != nil {
						t.Fatal(err)
					}
					defer func() {
						if err := os.Chmod(live, stat.Mode().Perm()); err != nil {
							t.Fatal(err)
						}
						file()
					}()
					if _, err := os.ReadFile(live); err == nil {
						t.Skip("reader can bypass mode bits")
					}
				} else {
					defer file()
				}

				check := func(result reconcile.Result) {
					t.Helper()
					files := result.ManagedPaths()
					if len(files) != 1 || files[0].Reason() != want || len(result.NativeNarrowings()) != 0 {
						if len(files) == 1 {
							t.Fatalf("file decision: %s: %s, want %s", files[0].Reason(), files[0].Detail(), want)
						}
						t.Fatalf("file decisions %d, want one", len(files))
					}
					seen := make(map[output.Footprint]reconcile.ActionReason)
					for _, doc := range result.Aggregates() {
						for _, key := range doc.Projections() {
							seen[key.Contract().Address().Footprint()] = key.Reason()
						}
					}
					if len(seen) != count || count != 0 && (seen[unit] != want || seen[outputtest.KeyFootprint(t, "other")] == reconcile.ReasonOwnershipReserved) {
						t.Fatalf("key decisions: %v, want %s on %v", seen, want, unit)
					}
				}
				status, err := workflowstatus.Run(t.Context(), workflowstatus.CommandInput{ManifestPath: paths.ManifestPath})
				if err != nil {
					t.Fatal(err)
				}
				check(status.Reconciliation)
				input.ManageUnmanagedMatches = true
				plan, err := PlanDryRun(t.Context(), input)
				if err != nil {
					t.Fatal(err)
				}
				defer plan.Close()
				check(plan.Reconciliation)
				if plan.PreviewFingerprint != "" {
					t.Fatal("approved a partial mode change")
				}
				input.ConflictPolicy = IgnoreConflicts
				if retry, err := PlanWrite(t.Context(), input); err == nil {
					retry.Close()
					t.Fatal("admitted blocked conversion")
				}
				state()
				registry()
			})
		}
	}
}

func TestSettingConversionRetainsSpecificBlocker(t *testing.T) {
	for _, tc := range []struct {
		scope  string
		change string
		want   reconcile.ActionReason
	}{
		{"global", "missing claim", reconcile.ReasonOwnershipClaimMissing},
		{"global", "reservation", reconcile.ReasonOwnershipReserved},
		{"project", "reservation", reconcile.ReasonOwnershipReserved},
		{"project", "foreign", reconcile.ReasonOwnershipConflict},
		{"project", "moved binding", reconcile.ReasonOwnershipStateConflict},
	} {
		t.Run(tc.scope+"/"+tc.change, func(t *testing.T) {
			paths := documentProtectionCommandFixture(t, false)
			input := CommandInput{ManifestPath: paths.ManifestPath}
			source, dir := "preferences.toml", filepath.Join(paths.ManifestRoot, ".codex")
			if tc.scope == "global" {
				source = filepath.Join(paths.ManifestRoot, source)
				dir = os.Getenv("CODEX_HOME")
			}
			live := filepath.Join(dir, "prefs.toml")
			declare := func(mode string) {
				t.Helper()
				writeApplyFile(t, paths.ManifestPath, "version=1\ntargets=['codex']\n[[agent_config]]\nid='prefs'\nscope='"+tc.scope+"'\npath='prefs.toml'\nsource='"+source+"'\nownership='"+mode+"'\n")
				relockPaths(t, paths)
			}
			writeApplyFile(t, filepath.Join(paths.ManifestRoot, "preferences.toml"), "model='one'\nother='two'\n")
			declare("document")
			applyPaths(t, input)
			declare("keys")
			if tc.change == "reservation" || tc.change == "foreign" {
				registerProjectInterference(t, paths, live, output.WholePathFootprint(), tc.change == "reservation")
			} else {
				disturbSettingRegistration(t, paths, live, tc.change)
			}
			file, state, registry := keepSettingFile(t, live), keepSettingFile(t, paths.StatefilePath), keepSettingFile(t, paths.OwnershipRegistryPath)
			result, err := workflowlist.RunOutputs(t.Context(), workflowlist.Input{ManifestPath: paths.ManifestPath})
			if err != nil {
				t.Fatal(err)
			}
			managed, blocked := result.Inventory.Managed(), result.Inventory.Blocked()
			wantBlocked := 1
			if tc.change == "foreign" || tc.change == "moved binding" {
				wantBlocked = 3
			}
			if len(managed) != 1 || len(blocked) != wantBlocked || len(result.Inventory.Unmanaged()) != 0 {
				t.Fatalf("managed=%d blocked=%d unmanaged=%d", len(managed), len(blocked), len(result.Inventory.Unmanaged()))
			}
			var recorded bool
			for _, entry := range blocked {
				if entry.Subject() == managed[0].Subject() {
					recorded = true
					if entry.Reason() != tc.want {
						t.Fatalf("record: %s, want %s", entry.Reason(), tc.want)
					}
				} else if entry.Reason() != reconcile.ReasonOwnershipConflict {
					t.Fatalf("competitor: %s", entry.Reason())
				}
			}
			if !recorded {
				t.Fatal("missing whole file blocker")
			}
			var original os.FileMode
			if tc.scope == "project" && tc.change == "reservation" {
				info, err := os.Stat(live)
				if err != nil {
					t.Fatal(err)
				}
				original = info.Mode().Perm()
				if err := os.Chmod(live, 0); err != nil {
					t.Fatal(err)
				}
			}
			plan, err := PlanDryRun(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			actions := plan.Reconciliation.ManagedPaths()
			if len(actions) != 1 || actions[0].Reason() != tc.want || plan.PreviewFingerprint != "" || len(plan.Reconciliation.NativeNarrowings()) != 0 {
				t.Fatalf("lost registered blocker or approved a partial transition: %+v", actions)
			}
			input.ConflictPolicy = IgnoreConflicts
			if retry, err := PlanWrite(t.Context(), input); err == nil {
				retry.Close()
				t.Fatal("admitted blocked conversion")
			}
			if original != 0 {
				if err := os.Chmod(live, original); err != nil {
					t.Fatal(err)
				}
			}
			file()
			state()
			registry()
		})
	}
}
