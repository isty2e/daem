//go:build darwin || linux

package recover

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/execute/filerepair"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type (
	selectedFileFixtureOptions struct{ mixed, distinct, large, asset, missing, recordOnly, oneCurrent bool }
	selectedFileFixture        struct {
		input         PlanInput
		paths         daempaths.Paths
		source        string
		plans         []filerepair.Plan
		before, after durable.Snapshot
		active        journalinventory.ActiveJournal
		value         journalrecord.SelectedFile
	}
)

func prepareSelectedFileFixture(t *testing.T, opts selectedFileFixtureOptions) selectedFileFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	f := selectedFileFixture{input: PlanInput{ManifestPath: filepath.Join(root, "daem.toml")}, source: filepath.Join(root, "locked-source")}
	f.paths, err = daempaths.Resolve(f.input.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{f.paths.StateDir, f.paths.RecoveryDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeRecoverTestFile(t, f.source, []byte("locked textual payload\n"))
	if opts.asset {
		if err := os.Chmod(f.source, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if opts.large {
		if err := os.Truncate(f.source, 49<<20); err != nil {
			t.Fatal(err)
		}
	}
	view, err := access.OpenNoFollowView(f.source)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := view.Hash(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	locked, err := artifact.NewExactIdentity("fixture:selected-file", "", artifact.ArtifactKindFile, hash)
	if err != nil {
		t.Fatal(err)
	}
	budget := physicalwork.NewCaptureBudget(nil)
	phase, err := physicalwork.NewTraversalPhase(budget)
	if err != nil {
		t.Fatal(err)
	}
	space, err := mutationnamespace.New(func(d output.Destination, _ rootedpath.PhysicalTraversalBudget) (string, error) {
		return filepath.Join(root, d.RelativePath()), nil
	}, phase)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = space.Close() })
	captured, err := rootedpath.CaptureRootBounded(root, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = captured.Close() })
	if err := space.BindProject(captured, nil); err != nil {
		t.Fatal(err)
	}
	kind := entity.KindInstructions
	if opts.asset {
		kind = entity.KindHookAsset
	}
	id, err := entity.New(kind, "selector")
	if err != nil {
		t.Fatal(err)
	}
	rows := durable.SnapshotInput{}
	if opts.mixed {
		nativeFile, nativeKey := selectedFixtureNativeState(t)
		rows.ManagedPaths = append(rows.ManagedPaths, nativeFile)
		rows.ManagedAggregates = []durable.ManagedAggregateState{nativeKey}
		writeRecoverTestFile(t, filepath.Join(root, ".pi/preferences/owned.json"), []byte("unrelated native document\n"))
		writeRecoverTestFile(t, filepath.Join(root, ".codex/config.toml"), []byte(`model = "independent-model"`+"\n"))
		rows.NativeDocumentCommit = 12
	}
	var next []durable.ManagedPathState
	next = append(next, rows.ManagedPaths...)
	selections := []struct {
		file   string
		target target.Target
	}{{"AGENTS.md", target.TargetCodex}, {"CLAUDE.md", target.TargetClaudeCode}}
	if opts.asset {
		selections = selections[1:]
	}
	for i, choice := range selections {
		logical, err := output.Parse(choice.file)
		if err != nil {
			t.Fatal(err)
		}
		var placement string
		permissions := realization.PathPermissionsExecutableClass
		var baselineMode os.FileMode
		if opts.asset {
			p, err := profile.HookAssetPlacementFor(target.ScopeProject, []target.Target{choice.target})
			if err != nil {
				t.Fatal(err)
			}
			logical, err = p.Destination(id.Name(), locked.ContentHash())
			if err != nil {
				t.Fatal(err)
			}
			placement, permissions, baselineMode = p.ID(), realization.PathPermissionsExact, 0o700
		} else {
			p, err := profile.ManagedFilePlacementFor(kind, choice.target, target.ScopeProject, logical)
			if err != nil {
				t.Fatal(err)
			}
			placement = p.ID()
		}
		subject, err := topologyprojection.Subject(id, placement)
		if err != nil {
			t.Fatal(err)
		}
		baseHash := locked.ContentHash()
		if opts.distinct {
			baseHash = artifact.HashFileContent([]byte("older baseline"))
		}
		newRow := func(hash artifact.ContentHash) durable.ManagedPathState {
			state, err := durable.NewManagedPathState(subject, []target.Target{choice.target}, target.ScopeProject, logical, hash, realization.PathProjectionFile, permissions, baselineMode)
			if err != nil {
				t.Fatal(err)
			}
			return state
		}
		old := newRow(baseHash)
		rows.ManagedPaths = append(rows.ManagedPaths, old)
		next = append(next, newRow(locked.ContentHash()))
		host := filepath.Join(root, logical.RelativePath())
		writeRecoverTestFile(t, host, []byte("displaced "+choice.file+"\n"))
		if opts.recordOnly || (opts.oneCurrent && i == 1) {
			writeRecoverTestFile(t, host, []byte("locked textual payload\n"))
		}
		if err := os.Chmod(host, 0o640); err != nil {
			t.Fatal(err)
		}
		if opts.large && i == 0 {
			if err := os.Truncate(host, 49<<20); err != nil {
				t.Fatal(err)
			}
		}
		if opts.missing && i == 0 {
			if err := os.Remove(host); err != nil {
				t.Fatal(err)
			}
		}
		bound, err := space.Resolve(target.ScopeProject, logical)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := filerepair.Prepare(t.Context(), filerepair.Options{Namespace: space, Destination: bound, Installed: old, Source: view, Desired: locked, OutputHash: locked.ContentHash(), Executable: opts.asset, Filesystem: commit.Adapter{}})
		if err != nil {
			t.Fatal(err)
		}
		f.plans = append(f.plans, plan)
	}
	f.before, err = durable.NewSnapshot(rows)
	if err != nil {
		t.Fatal(err)
	}
	f.after, err = f.before.WithManagedPaths(next)
	if err != nil {
		t.Fatal(err)
	}
	writeRecoverTestStatefile(t, f.paths.StatefilePath, f.before)
	placements := make([]journalrecord.SelectedFilePlacement, 0, len(f.plans))
	for _, p := range f.plans {
		placements = append(placements, p.Placement())
	}
	op := journalpublication.OperationID(time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC))
	f.value, err = journalrecord.NewSelectedFile(op, f.before, f.after, placements, statefile.Codec{})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := rootedpath.BindSelectedEntryAuthorityBounded(captured, root, filepath.Join(f.paths.RecoveryDir, op), physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		t.Fatal(err)
	}
	defer entry.Close()
	f.active, err = journalpublication.CaptureSelectedFile(t.Context(), journalPaths(f.paths), f.value, journalpublication.SelectedFilePublicationOptions{OperationAuthority: entry, Filesystem: commit.Adapter{}, Budget: budget, Plans: f.plans})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func selectedFixtureNativeState(t *testing.T) (durable.ManagedPathState, durable.ManagedAggregateState) {
	t.Helper()
	id, err := entity.New(entity.KindAgentConfig, "mixed-real")
	if err != nil {
		t.Fatal(err)
	}
	whole, err := aggregate.AgentConfigDocumentSubject(id, target.TargetPi, target.ScopeProject)
	if err != nil {
		t.Fatal(err)
	}
	file, err := output.Parse(".pi/preferences/owned.json")
	if err != nil {
		t.Fatal(err)
	}
	row, err := durable.NewManagedPathState(whole, []target.Target{target.TargetPi}, target.ScopeProject, file, artifact.HashFileContent([]byte("native ordinary document")), realization.PathProjectionFile, realization.PathPermissionsExact, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	root, err := output.Parse(".codex/config.toml")
	if err != nil {
		t.Fatal(err)
	}
	key, err := output.NewKeyPath("model")
	if err != nil {
		t.Fatal(err)
	}
	footprint, err := output.NewKeyFootprint(key)
	if err != nil {
		t.Fatal(err)
	}
	contract, err := aggregate.NewAgentConfigProjectionContract(target.TargetCodex, target.ScopeProject, root, footprint, "native-toml-v1")
	if err != nil {
		t.Fatal(err)
	}
	keyID, err := topologyprojection.AgentConfigKeySubject(id, target.TargetCodex, target.ScopeProject, key)
	if err != nil {
		t.Fatal(err)
	}
	limits := configdocument.Limits{MaximumBytes: 4096, MaximumDepth: 16}
	doc, err := configdocument.Parse(t.Context(), []byte(`{"model":"independent-model"}`), configdocument.JSON, limits)
	if err != nil {
		t.Fatal(err)
	}
	value, found, err := doc.Lookup(key)
	if err != nil || !found {
		t.Fatalf("native key fixture: %v", err)
	}
	canonical, err := value.CanonicalContext(t.Context(), limits)
	if err != nil {
		t.Fatal(err)
	}
	contribution, err := aggregate.NewManagedContribution(contract, canonical)
	if err != nil {
		t.Fatal(err)
	}
	nativeKey, err := durable.NewManagedAggregateState(keyID, contribution)
	if err != nil {
		t.Fatal(err)
	}
	return row, nativeKey
}

func assertSelectedFile(t *testing.T, path, want string, mode os.FileMode, size int64) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	content := make([]byte, len(want))
	_, err = io.ReadFull(file, content)
	if err != nil || string(content) != want || stat.Size() != size || stat.Mode().Perm() != mode {
		t.Fatalf("selected file: prefix %q size %d mode %o err=%v; want %q %d %o", content, stat.Size(), stat.Mode().Perm(), err, want, size, mode)
	}
}

func executeSelectedRecovery(t *testing.T, f selectedFileFixture, wantFinalize bool) {
	t.Helper()
	prepared, err := Plan(t.Context(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	selection, ok := journal.SelectedFileActiveRecoveryPlan(prepared.Disclosure())
	if !ok || selection.FinalizeOnly() != wantFinalize {
		t.Fatalf("unexpected selected file recovery disclosure: selected=%v, finalize=%v", ok, selection.FinalizeOnly())
	}
	if _, err := Execute(t.Context(), prepared, ExecuteOptions{}); err != nil {
		t.Fatal(err)
	}
	if f.before.NativeDocumentCommit() != 0 {
		root := filepath.Dir(f.input.ManifestPath)
		if content := readRecoverTestFile(t, filepath.Join(root, ".pi/preferences/owned.json")); string(content) != "unrelated native document\n" {
			t.Fatal("selected recovery rewrote unrelated native file")
		}
		if content := readRecoverTestFile(t, filepath.Join(root, ".codex/config.toml")); string(content) != `model = "independent-model"`+"\n" {
			t.Fatal("selected recovery rewrote unrelated native key")
		}
	}
	assertRecoverPathAbsent(t, f.active.OperationDir())
}

func TestSelectedFileRecoveryRestoresActualBytesBeforeStateCommit(t *testing.T) {
	for _, opts := range []selectedFileFixtureOptions{{}, {mixed: true, large: true}, {mixed: true, distinct: true}} {
		t.Run(fmt.Sprintf("mixed=%t large=%t distinct=%t", opts.mixed, opts.large, opts.distinct), func(t *testing.T) {
			f := prepareSelectedFileFixture(t, opts)
			p := f.plans[0]
			if err := p.Execute(t.Context(), f.active); err != nil {
				t.Fatal(err)
			}
			if err := p.RequirePublished(t.Context()); err != nil {
				t.Fatal(err)
			}
			beforeState := readRecoverTestFile(t, f.paths.StatefilePath)
			if err := os.Remove(f.source); err != nil {
				t.Fatal(err)
			}
			executeSelectedRecovery(t, f, false)
			size := int64(len("displaced AGENTS.md\n"))
			if opts.large {
				size = 49 << 20
			}
			assertSelectedFile(t, p.Placement().HostPath, "displaced AGENTS.md\n", 0o640, size)
			assertSelectedFile(t, f.plans[1].Placement().HostPath, "displaced CLAUDE.md\n", 0o640, int64(len("displaced CLAUDE.md\n")))
			if !bytes.Equal(readRecoverTestFile(t, f.paths.StatefilePath), beforeState) {
				t.Fatal("recovery rewrote complete management state")
			}
		})
	}
}

func TestSelectedFileRecoveryDoesNotReplayAfterCommit(t *testing.T) {
	for _, opts := range []selectedFileFixtureOptions{{}, {mixed: true}, {mixed: true, distinct: true}} {
		t.Run(fmt.Sprintf("mixed=%t distinct=%t", opts.mixed, opts.distinct), func(t *testing.T) {
			f := prepareSelectedFileFixture(t, opts)
			for _, p := range f.plans {
				if err := p.Execute(t.Context(), f.active); err != nil {
					t.Fatal(err)
				}
			}
			if opts.distinct {
				writeRecoverTestStatefile(t, f.paths.StatefilePath, f.after)
			} else {
				store := failSkillRetirementRename{commit.Adapter{}, f.active.OperationDir()}
				retiring, err := journal.PrepareSelectedFileRetirement(t.Context(), f.active, physicalwork.NewCaptureBudget(nil), store, statefile.Codec{})
				if err != nil {
					t.Fatal(err)
				}
				err = retiring.Complete(t.Context(), func(ctx context.Context) error { return f.value.RequireTerminalState(f.after, statefile.Codec{}, true) })
				if !errors.Is(err, errBeforeSkillRetirementRename) {
					t.Fatalf("no interruption after durable prepared witness: %v", err)
				}
				if err := retiring.Close(); err != nil {
					t.Fatal(err)
				}
			}
			beforeState := readRecoverTestFile(t, f.paths.StatefilePath)
			path := f.plans[0].Placement().HostPath
			writeRecoverTestFile(t, path, []byte("unrelated edit after commit\n"))
			executeSelectedRecovery(t, f, true)
			if data := readRecoverTestFile(t, path); string(data) != "unrelated edit after commit\n" {
				t.Fatalf("committed file replayed: %q", data)
			}
			if !bytes.Equal(readRecoverTestFile(t, f.paths.StatefilePath), beforeState) {
				t.Fatal("recovery rewrote complete management state")
			}
		})
	}
}

func TestSelectedHookAssetRepairRetainsExactModeAndRecoversDisplacedMode(t *testing.T) {
	f := prepareSelectedFileFixture(t, selectedFileFixtureOptions{asset: true, mixed: true})
	p := f.plans[0]
	if err := p.Execute(t.Context(), f.active); err != nil {
		t.Fatal(err)
	}
	path := p.Placement().HostPath
	assertSelectedFile(t, path, "locked textual payload\n", 0o700, int64(len("locked textual payload\n")))
	executeSelectedRecovery(t, f, false)
	assertSelectedFile(t, path, "displaced CLAUDE.md\n", 0o640, int64(len("displaced CLAUDE.md\n")))
}

func TestSelectedFileRecoverRejectsTamperedPayloadAndOldReaders(t *testing.T) {
	f := prepareSelectedFileFixture(t, selectedFileFixtureOptions{mixed: true})
	if err := f.plans[0].Execute(t.Context(), f.active); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.active.OperationDir(), journalrecord.FileName)
	snapshot, err := (commit.Adapter{}).ReadRegularFileSnapshotUpTo(t.Context(), path, journalrecord.MaximumBytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, decode := range []journalinventory.JournalDecoder{journalrecord.DecodeOrdinarySnapshot, journalrecord.DecodeNativeSnapshot, journalrecord.DecodeSkillSnapshot} {
		if _, err := decode(t.Context(), snapshot, path, statefile.Codec{}); err == nil || !strings.Contains(err.Error(), "version 27") {
			t.Fatalf("old reader admitted selected lifecycle: %v", err)
		}
	}
	blob := filepath.Join(f.active.OperationDir(), journalrecord.SkillBlobDirectory, f.value.Blobs()[0].Name)
	body := readRecoverTestFile(t, blob)
	body[0] ^= 1
	writeRecoverTestFile(t, blob, body)
	prepared, err := Plan(t.Context(), f.input)
	if err == nil {
		_ = prepared.Close()
		t.Fatal("tampered record was admitted")
	}
	assertSelectedFile(t, f.plans[0].Placement().HostPath, "locked textual payload\n", 0o640, int64(len("locked textual payload\n")))
	assertRecoverPathPresent(t, path)
}

func TestSelectedFileRecoveryRecreatesAndCompensatesQualifiedAbsence(t *testing.T) {
	f := prepareSelectedFileFixture(t, selectedFileFixtureOptions{missing: true})
	plan := f.plans[0]
	if err := plan.Execute(t.Context(), f.active); err != nil {
		t.Fatal(err)
	}
	assertSelectedFile(t, plan.Placement().HostPath, "locked textual payload\n", 0o600, int64(len("locked textual payload\n")))
	executeSelectedRecovery(t, f, false)
	assertRecoverPathAbsent(t, plan.Placement().HostPath)
	assertSelectedFile(t, f.plans[1].Placement().HostPath, "displaced CLAUDE.md\n", 0o640, int64(len("displaced CLAUDE.md\n")))
}

func TestSelectedFileRefusesPostPreviewChangesAndThirdState(t *testing.T) {
	for _, scenario := range []string{"source changed", "entry changed", "installed third state"} {
		t.Run(scenario, func(t *testing.T) {
			f := prepareSelectedFileFixture(t, selectedFileFixtureOptions{})
			first, second := f.plans[0], f.plans[1]
			if scenario == "installed third state" {
				if err := first.Execute(t.Context(), f.active); err != nil {
					t.Fatal(err)
				}
				writeRecoverTestFile(t, second.Placement().HostPath, []byte("third state now\n"))
				prepared, err := Plan(t.Context(), f.input)
				if err == nil {
					_ = prepared.Close()
					t.Fatal("third state admitted")
				}
				assertSelectedFile(t, first.Placement().HostPath, "locked textual payload\n", 0o640, int64(len("locked textual payload\n")))
			} else {
				path := f.source
				if scenario == "entry changed" {
					path = first.Placement().HostPath
				}
				writeRecoverTestFile(t, path, []byte("stale approval\n"))
				if err := first.Execute(t.Context(), f.active); err == nil {
					t.Fatal("stale change admitted")
				}
				assertSelectedFile(t, second.Placement().HostPath, "displaced CLAUDE.md\n", 0o640, int64(len("displaced CLAUDE.md\n")))
			}
			assertRecoverPathPresent(t, f.active.OperationDir())
		})
	}
}

func TestSelectedFileRejectsAlternateSpellingOfInstalledFile(t *testing.T) {
	f := prepareSelectedFileFixture(t, selectedFileFixtureOptions{})
	p := f.plans[0]
	original := p.Placement().HostPath
	alternate := filepath.Join(filepath.Dir(original), strings.ToLower(filepath.Base(original)))
	if original == alternate {
		t.Fatal("fixture needs a mixed-case name")
	}
	if err := os.Rename(original, alternate); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(original); errors.Is(err, os.ErrNotExist) {
		t.Skip("case-sensitive volume")
	} else if err != nil {
		t.Fatal(err)
	}
	if err := p.Execute(t.Context(), f.active); err == nil || !strings.Contains(err.Error(), "spelling") {
		t.Fatalf("expected exact spelling refusal, got %v", err)
	}
	want := "displaced " + filepath.Base(original) + "\n"
	assertSelectedFile(t, alternate, want, 0o640, int64(len(want)))
}

func TestSelectedFileRecoveryRefusesReplacedParentEvenWithIdenticalFile(t *testing.T) {
	f := prepareSelectedFileFixture(t, selectedFileFixtureOptions{asset: true})
	p := f.plans[0]
	if err := p.Execute(t.Context(), f.active); err != nil {
		t.Fatal(err)
	}
	path := p.Placement().HostPath
	parent := filepath.Dir(path)
	if err := os.Rename(parent, parent+"-former"); err != nil {
		t.Fatal(err)
	}
	writeRecoverTestFile(t, path, []byte("locked textual payload\n"))
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	prepared, err := Plan(t.Context(), f.input)
	if err == nil {
		_ = prepared.Close()
		t.Fatal("replaced parent admitted")
	}
	assertSelectedFile(t, path, "locked textual payload\n", 0o700, int64(len("locked textual payload\n")))
	assertRecoverPathPresent(t, f.active.OperationDir())
}

func TestSelectedFileRecordCannotAdvanceNativeStateCounter(t *testing.T) {
	f := prepareSelectedFileFixture(t, selectedFileFixtureOptions{mixed: true})
	after, err := f.after.AdvanceNativeDocumentCommit()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := journalrecord.NewSelectedFile(f.value.OperationID(), f.before, after, f.value.Placements(), statefile.Codec{}); err == nil {
		t.Fatal("selected file journal admitted unrelated native state change")
	}
}

func TestSelectedFileRecordOnlyDoesNotRewriteCurrentHostFiles(t *testing.T) {
	f := prepareSelectedFileFixture(t, selectedFileFixtureOptions{mixed: true, distinct: true, recordOnly: true})
	if len(f.value.Blobs()) != 0 {
		t.Fatal("state-only repair staged host images")
	}
	for _, plan := range f.plans {
		path := plan.Placement().HostPath
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := plan.Execute(t.Context(), f.active); err != nil {
			t.Fatal(err)
		}
		if err := plan.RequirePublished(t.Context()); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(path)
		if err != nil || !os.SameFile(before, after) {
			t.Fatalf("state-only repair replaced current file: %v", err)
		}
	}
	writeRecoverTestStatefile(t, f.paths.StatefilePath, f.after)
	executeSelectedRecovery(t, f, true)
}

func TestSelectedFileRollbackIgnoresEditedNoOpSibling(t *testing.T) {
	f := prepareSelectedFileFixture(t, selectedFileFixtureOptions{oneCurrent: true})
	changed, current := f.plans[0], f.plans[1]
	shipped := current.Placement()
	if shipped.Before != shipped.After {
		t.Fatal("fixture needs a no-op placement")
	}
	if err := changed.Execute(t.Context(), f.active); err != nil {
		t.Fatal(err)
	}
	writeRecoverTestFile(t, shipped.HostPath, []byte("outside edit of the no-op output\n"))
	executeSelectedRecovery(t, f, false)
	assertSelectedFile(t, changed.Placement().HostPath, "displaced AGENTS.md\n", 0o640, int64(len("displaced AGENTS.md\n")))
	assertSelectedFile(t, shipped.HostPath, "outside edit of the no-op output\n", 0o640, int64(len("outside edit of the no-op output\n")))
}
