package recover

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/execute/selecteddocument"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output/ownership"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	aggregatecodec "github.com/isty2e/daem/internal/realization/aggregate/codec"
	hookcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	commandhook "github.com/isty2e/daem/internal/realization/aggregate/hook"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

func TestSelectedContributionRecoveryUsesPartialAndTerminalFences(t *testing.T) {
	for _, test := range []struct {
		name                                                                    string
		neutral, committed, partialHost, thirdState, retarget, preparedRollback bool
	}{
		{name: "partial publication", partialHost: true},
		{name: "state committed", committed: true},
		{name: "partial durable state", thirdState: true},
		{name: "neutral before retirement", neutral: true, partialHost: true},
		{name: "neutral after prepared retirement", neutral: true, committed: true},
		{name: "retargeted referent", retarget: true, partialHost: true},
		{name: "rollback after prepared retirement", partialHost: true, preparedRollback: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
			paths, err := daempaths.Resolve(filepath.Join(root, "daem.toml"))
			if err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{paths.StateDir, paths.RecoveryDir} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			budget, err := physicalwork.NewBudget(0)
			if err != nil {
				t.Fatal(err)
			}
			filesystem := commit.Adapter{}
			opts, err := recoveryLoadOptions(ctx, paths, filesystem, budget)
			if err != nil {
				t.Fatal(err)
			}
			write := func(path string, data []byte) {
				t.Helper()
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var oldRows, newRows []durable.ManagedAggregateState
			var addresses []aggregate.DocumentAddress
			var hostPaths []string
			var bodies []string
			for _, agent := range []target.Target{target.TargetCodex, target.TargetClaudeCode} {
				placement, ok := aggregate.HookPlacementFor(agent, target.ScopeProject)
				if !ok {
					t.Fatal("hook placement")
				}
				subject, err := topology.NewSubjectID(topology.SubjectProjection, string(placement.ID()), "hook:check")
				if err != nil {
					t.Fatal(err)
				}
				row := func(name string) durable.ManagedAggregateState {
					value, err := hookcodec.CanonicalHookContribution(commandhook.ContributionInput{Event: "Stop", Type: "command", Command: name})
					if err != nil {
						t.Fatal(err)
					}
					item, err := placement.Contribution(value)
					if err != nil {
						t.Fatal(err)
					}
					state, err := durable.NewManagedAggregateState(subject, item)
					if err != nil {
						t.Fatal(err)
					}
					return state
				}
				before, after := row("installed"), row("locked")
				body := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"installed"},{"type":"command","command":"peer-initial"}]}]}}`
				if test.neutral {
					after = before
					body = `{"hooks":{"Stop":[]}}`
				}
				address := before.Contribution().Address().Document()
				path := filepath.Join(root, address.AggregateRoot().RelativePath())
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				write(path, []byte(body))
				oldRows, newRows = append(oldRows, before), append(newRows, after)
				addresses, hostPaths, bodies = append(addresses, address), append(hostPaths, path), append(bodies, body)
			}
			snapshot := func(rows []durable.ManagedAggregateState) durable.Snapshot {
				s, err := durable.NewSnapshot(durable.SnapshotInput{ManagedAggregates: rows})
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			codec := opts.NativeDocuments.StateCodec
			state := func(value durable.Snapshot) {
				content, err := codec.Encode(value)
				if err != nil {
					t.Fatal(err)
				}
				write(paths.StatefilePath, content)
			}
			before, after := snapshot(oldRows), snapshot(newRows)
			state(before)
			observed, err := mutation.ObservePersistedDirectoryEntryAuthority(paths.StatefilePath)
			if err != nil {
				t.Fatal(err)
			}
			owner, err := stateauthority.New(observed.Exact(), paths.ManifestPath)
			if err != nil {
				t.Fatal(err)
			}
			binding, err := configuration.RootBindingForAlias(configuration.AliasInput{Target: addresses[0].Target(), Scope: addresses[0].Scope(), Destination: addresses[0].AggregateRoot()})
			if err != nil {
				t.Fatal(err)
			}
			rootSelection, err := journalnamespace.CaptureRoot(ctx, root, budget)
			if err != nil {
				t.Fatal(err)
			}
			defer rootSelection.Close()
			roots, err := (journalnamespace.Roots{}).With(binding.RootReference(), rootSelection)
			if err != nil {
				t.Fatal(err)
			}
			var pending []selecteddocument.Prepared
			var placements []journalrecord.SelectedPlacement
			for i, address := range addresses {
				namespace, err := journalnamespace.Observe(ctx, []aggregate.DocumentAddress{address}, roots, opts.NativeDocuments.Protection, filesystem, budget)
				if err != nil {
					t.Fatal(err)
				}
				patch, err := aggregatecodec.PlanSelectedContribution(aggregate.ExistingDocument([]byte(bodies[i])), oldRows[i].Contribution(), newRows[i].Contribution(), nil)
				if err != nil {
					t.Fatal(err)
				}
				effect, err := selecteddocument.Prepare(ctx, selecteddocument.Input{Namespace: namespace, Owner: owner, Registry: ownership.EmptyRegistry(), Before: oldRows[i], After: newRows[i], Patch: patch.Patch, Filesystem: filesystem, Budget: budget})
				if err != nil {
					t.Fatal(err)
				}
				pending, placements = append(pending, effect), append(placements, effect.Placement())
			}
			op := "v28-selected-contribution"
			record, err := journalrecord.NewSelectedContribution(op, owner, before, after, placements, codec)
			if err != nil {
				t.Fatal(err)
			}
			entry, err := rootedpath.BindSelectedEntryAuthorityBounded(rootSelection.Root, root, filepath.Join(paths.RecoveryDir, op), physicalwork.MaximumPhysicalPathDepth, budget)
			if err != nil {
				t.Fatal(err)
			}
			defer entry.Close()
			active, err := journalpublication.CaptureSelectedContribution(ctx, journalPaths(paths), record, journalpublication.SelectedContributionPublicationOptions{OperationAuthority: entry, Filesystem: filesystem, Budget: budget})
			if err != nil {
				t.Fatal(err)
			}
			if inventory, err := journalinventory.LoadRoot(ctx, paths.RecoveryDir, journalinventory.Options{Filesystem: filesystem, StateCodec: codec, Decoder: journalrecord.DecodeOrdinaryOrSelectedSnapshot, PhysicalPathBudget: budget}); err == nil && inventory.Active() != nil {
				t.Fatal("old reader accepted v28")
			}
			for i, effect := range pending {
				if test.partialHost && i == 1 {
					continue
				}
				if err := effect.Publish(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if !test.neutral {
				data, err := os.ReadFile(hostPaths[0])
				if err != nil {
					t.Fatal(err)
				}
				write(hostPaths[0], []byte(strings.ReplaceAll(string(data), "peer-initial", "peer-during")))
			}
			const externallyChanged = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"third after commit"}]}]}}`
			if test.committed {
				state(after)
				if test.neutral {
					interrupted, err := journal.PrepareSelectedContributionRetirement(ctx, active, physicalwork.NewCaptureBudget(nil), failSkillRetirementRename{filesystem, active.OperationDir()}, codec)
					if err != nil {
						t.Fatal(err)
					}
					err = interrupted.Complete(ctx, func(context.Context) error { return record.RequireTerminalState(after, codec, true) })
					if !errors.Is(err, errBeforeSkillRetirementRename) {
						t.Fatalf("wanted a prepared retirement interruption, got %v", err)
					}
					if err := interrupted.Close(); err != nil {
						t.Fatal(err)
					}
					write(hostPaths[0], []byte(externallyChanged))
				}
			}
			if test.retarget {
				if err := os.Rename(hostPaths[0], hostPaths[0]+".other"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(hostPaths[0]+".other", hostPaths[0]); err != nil {
					t.Fatal(err)
				}
			}
			if test.thirdState {
				state(snapshot([]durable.ManagedAggregateState{oldRows[0], newRows[1]}))
			}
			selected, err := loadRecoverySelection(ctx, &paths, filesystem, budget, recovery.TreeBaseline{})
			if test.thirdState || test.retarget {
				if err == nil {
					t.Fatal("unsafe recovery state was admitted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			plan, ok := journal.SelectedContributionActiveRecoveryPlan(selected)
			if !ok || plan.FinalizeOnly() != test.committed {
				t.Fatalf("unexpected disposition: %T", selected)
			}
			prepared, err := Plan(ctx, PlanInput{ManifestPath: paths.ManifestPath})
			if err != nil {
				t.Fatal(err)
			}
			defer prepared.Close()
			if test.preparedRollback {
				_, err := Execute(ctx, prepared, ExecuteOptions{Filesystem: failSkillRetirementRename{filesystem, active.OperationDir()}})
				if !errors.Is(err, errBeforeSkillRetirementRename) {
					t.Fatalf("wanted prepared rollback interruption, got %v", err)
				}
				write(hostPaths[0], []byte(externallyChanged))
				prepared, err = Plan(ctx, PlanInput{ManifestPath: paths.ManifestPath})
				if err != nil {
					t.Fatal(err)
				}
				defer prepared.Close()
				resume, ok := journal.SelectedContributionActiveRecoveryPlan(prepared.Disclosure())
				if !ok || !resume.FinalizeOnly() {
					t.Fatal("completed rollback was not finalize-only")
				}
			}
			if _, err := Execute(ctx, prepared, ExecuteOptions{}); err != nil {
				t.Fatal(err)
			}
			first, err := os.ReadFile(hostPaths[0])
			if err != nil {
				t.Fatal(err)
			}
			want := "installed"
			if test.committed {
				want = "locked"
			}
			if test.preparedRollback {
				if string(first) != externallyChanged {
					t.Fatalf("prepared rollback replayed: %s", first)
				}
			} else if test.neutral {
				want := bodies[0]
				if test.committed {
					want = externallyChanged
				}
				if string(first) != want {
					t.Fatalf("neutral recovery = %s", first)
				}
			} else if !strings.Contains(string(first), want) || !strings.Contains(string(first), "peer-during") {
				t.Fatalf("wrong fresh selected recovery: %s", first)
			}
			if test.partialHost {
				if second, err := os.ReadFile(hostPaths[1]); err != nil || string(second) != bodies[1] {
					t.Fatalf("unattempted placement was changed: %s (%v)", second, err)
				}
			}
		})
	}
}
