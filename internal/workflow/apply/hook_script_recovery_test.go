package apply

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/effect/execute/executionevent"
	"github.com/isty2e/daem/internal/effect/mutation"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/recoverygate"
	workflowrecover "github.com/isty2e/daem/internal/workflow/recover"
)

func TestScriptRecoveryProtectsUnassignedInstallation(t *testing.T) {
	const request = "sh {hook_file:guard}"
	claude := projectHook("a", "claude-code", request)
	codex := projectHook("b", "codex", request)
	paths, file := scriptProject(t, claude+codex)

	// The only installed handler leaves, but the uninstalled request keeps
	// the script managed without giving either host an image identity.
	input := CommandInput{ManifestPath: paths.ManifestPath, TargetValues: []string{"claude-code"}}
	applyPaths(t, input)
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+codex)
	relockPaths(t, paths)
	applyPaths(t, input)
	before := loadApplyStatefile(t, paths.StatefilePath)
	if len(before.ManagedAggregates()) != 0 || len(before.ManagedPaths()) != 1 || len(before.PathIdentityTargets(before.ManagedPaths()[0])) != 0 {
		t.Fatal("expected an unassigned script")
	}

	// Defer the handler after approval. Only its request, not a handler
	// write or a State identity, can account for the Codex lease.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanWrite(t.Context(), CommandInput{ManifestPath: paths.ManifestPath, ConflictPolicy: IgnoreConflicts})
	if err != nil {
		t.Fatal(err)
	}
	writeApplyFile(t, filepath.Join(paths.ManifestRoot, ".codex", "hooks.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo local"}]}]}}`)
	ctx, cancel := context.WithCancel(t.Context())
	result, err := ExecuteWithOptions(ctx, plan, ExecuteOptions{ExecuteEvents: func(event executionevent.Event) {
		if event.Kind == executionevent.StatefileWritten {
			cancel()
		}
	}})
	cancel()
	if !errors.Is(err, context.Canceled) || len(result.DeferredOutputs) != 1 || !result.DeferredOutputs[0].Late {
		t.Fatalf("expected an interrupted repair with a deferred handler: %v, %v", err, result.DeferredOutputs)
	}
	if !before.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("repair changed the unassigned script identity")
	}
	assertApplyFileContent(t, file, scriptText)

	route := func(host string) mutation.Domain {
		t.Helper()
		domain, err := mutation.NewHostRouteDomain(mutation.HostRouteRequest{
			Target: host, Scope: "project", Family: "plugin", Containment: mutation.RouteContainmentUnknown,
		})
		if err != nil {
			t.Fatal(err)
		}
		return domain
	}
	// The current declaration names the opposite host. Only the saved request counts.
	writeApplyFile(t, paths.ManifestPath, scriptHeader+scriptRecipe+claude)
	checkScriptRecoveryLeases(t, paths, route("codex"), route("claude-code"))

	// Retire the same installation without any request. A local edit blocks
	// immediate compensation; removing it lets recovery restore the script.
	writeApplyFile(t, paths.ManifestPath, scriptHeader)
	relockPaths(t, paths)
	plan, err = PlanWrite(t.Context(), CommandInput{ManifestPath: paths.ManifestPath})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	_, err = ExecuteWithOptions(ctx, plan, ExecuteOptions{ExecuteEvents: func(event executionevent.Event) {
		if event.Kind == executionevent.ActionDone {
			if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("script was not retired: %v", err)
			}
			writeApplyFile(t, file, "local edit")
			cancel()
		}
	}})
	cancel()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected an interrupted retirement: %v", err)
	}
	assertApplyFileContent(t, file, "local edit")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	writer, err := mutation.NewPhysicalPathDomain(mutation.PhysicalPathRequest{
		Path: file, Access: mutation.AccessExclusive, Effect: mutation.PathEffectDirectoryEntry, Scope: "project", PathOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkScriptRecoveryLeases(t, paths, writer, route("codex"), route("claude-code"))
	assertApplyFileContent(t, file, scriptText)
	if !before.Equal(loadApplyStatefile(t, paths.StatefilePath)) {
		t.Fatal("rollback changed the unassigned script identity")
	}
}

func checkScriptRecoveryLeases(t *testing.T, paths daempaths.Paths, conflict mutation.Domain, compatible ...mutation.Domain) {
	t.Helper()
	store, err := mutation.NewStore(paths.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	recoverWith := func(blocked bool, competitors ...mutation.Domain) {
		t.Helper()
		plan, err := workflowrecover.Plan(t.Context(), workflowrecover.PlanInput{ManifestPath: paths.ManifestPath})
		if err != nil {
			t.Fatal(err)
		}
		defer plan.Close()
		held, err := store.Acquire(t.Context(), competitors...)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Release()
		_, err = workflowrecover.Execute(t.Context(), plan, workflowrecover.ExecuteOptions{})
		if blocked {
			var busy mutation.ContentionError
			if !errors.As(err, &busy) {
				t.Fatalf("expected recovery to contend for the held lease, got %v", err)
			}
		} else if err != nil {
			t.Fatalf("unrelated host blocked recovery: %v", err)
		}
	}
	recoverWith(true, conflict)
	recoverWith(false, compatible...)
	if err := recoverygate.RequireClear(t.Context(), paths); err != nil {
		t.Fatal(err)
	}
}
