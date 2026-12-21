package execute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/desired/entity"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/target"

	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/outputtest"
)

func hasRootedPathFailureKind(err error, kind rootedpath.FailureKind) bool {
	var failure *rootedpath.Failure
	return errors.As(err, &failure) && failure.Kind() == kind
}

func TestRecoveryRejectsMissingDestinationResolverBeforeEffects(t *testing.T) {
	fixture := newProjectPathRecoveryFixture(t, projectInstructionRecoverySpec(
		"codex-project",
		target.TargetCodex,
		"AGENTS.md",
	))

	err := executeRecoveryPlanWithOptionsForTest(
		context.Background(),
		fixture.plan,
		fixture.paths,
		RecoveryOptions{},
	)
	if err == nil || !strings.Contains(err.Error(), "recovery destination resolver is required") {
		t.Fatalf("ExecuteRecoveryPlanWithOptions error = %v, want missing-resolver rejection", err)
	}
	assertRecoveryTestContent(t, filepath.Join(fixture.projectRoot, "AGENTS.md"), fixture.after["AGENTS.md"])
	assertRecoveryJournalRetained(t, fixture.plan)
}

func TestRecoveryRejectsMissingStatePersistenceBeforeEffects(t *testing.T) {
	tests := []struct {
		name    string
		options func(Paths) RecoveryOptions
		want    string
	}{
		{
			name: "codec",
			options: func(paths Paths) RecoveryOptions {
				return RecoveryOptions{Resolver: destinationResolver(paths)}
			},
			want: "recovery state codec is required",
		},
		{
			name: "reader",
			options: func(paths Paths) RecoveryOptions {
				return RecoveryOptions{
					Resolver:   destinationResolver(paths),
					StateCodec: testStateCodec(),
				}
			},
			want: "recovery state reader is required",
		},
		{
			name: "filesystem",
			options: func(paths Paths) RecoveryOptions {
				return RecoveryOptions{
					Resolver:    destinationResolver(paths),
					StateCodec:  testStateCodec(),
					StateReader: testStateReader(paths.StatefilePath),
				}
			},
			want: "recovery filesystem is required",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newProjectPathRecoveryFixture(t, projectInstructionRecoverySpec(
				"codex-project",
				target.TargetCodex,
				"AGENTS.md",
			))

			err := executeRecoveryPlanWithOptionsForTest(
				context.Background(),
				fixture.plan,
				fixture.paths,
				test.options(fixture.paths),
			)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ExecuteRecoveryPlanWithOptions error = %v, want %q", err, test.want)
			}
			assertRecoveryTestContent(
				t,
				filepath.Join(fixture.projectRoot, "AGENTS.md"),
				fixture.after["AGENTS.md"],
			)
			assertRecoveryJournalRetained(t, fixture.plan)
		})
	}
}

func TestRecoveryRetainsEvidenceWhenStateReaderFailsBeforeEffects(t *testing.T) {
	fixture := newProjectPathRecoveryFixture(t, projectInstructionRecoverySpec(
		"codex-project",
		target.TargetCodex,
		"AGENTS.md",
	))
	readerErr := errors.New("injected state read failure")

	err := executeRecoveryPlanWithOptionsForTest(
		context.Background(),
		fixture.plan,
		fixture.paths,
		RecoveryOptions{
			Resolver:   destinationResolver(fixture.paths),
			StateCodec: testStateCodec(),
			StateReader: func(context.Context) (durable.Snapshot, error) {
				return durable.Snapshot{}, readerErr
			},
			Filesystem: testFilesystem(),
		},
	)
	if !errors.Is(err, readerErr) {
		t.Fatalf("ExecuteRecoveryPlanWithOptions error = %v, want state read failure", err)
	}
	assertRecoveryTestContent(
		t,
		filepath.Join(fixture.projectRoot, "AGENTS.md"),
		fixture.after["AGENTS.md"],
	)
	assertRecoveryJournalRetained(t, fixture.plan)
}

func TestRecoveryRejectsDurableJournalDriftAfterFinalValidation(t *testing.T) {
	fixture := newProjectPathRecoveryFixture(t, projectInstructionRecoverySpec(
		"codex-project",
		target.TargetCodex,
		"AGENTS.md",
	))
	journalPath := filepath.Join(fixture.plan.OperationDir(), "journal.json")

	err := executeRecoveryPlanWithOptionsForTest(context.Background(), fixture.plan, fixture.paths, RecoveryOptions{
		Resolver:    destinationResolver(fixture.paths),
		StateCodec:  testStateCodec(),
		StateReader: testStateReader(fixture.paths.StatefilePath),
		Filesystem:  testFilesystem(),
		reloadPlan: func(
			ctx context.Context,
			options journal.PlanLoadOptions,
		) (recovery.Plan, error) {
			content, err := os.ReadFile(journalPath)
			if err != nil {
				t.Fatalf("read recovery journal: %v", err)
			}
			var document map[string]json.RawMessage
			if err := json.Unmarshal(content, &document); err != nil {
				t.Fatalf("decode recovery journal: %v", err)
			}
			document["created_at"] = json.RawMessage(`"2099-01-02T03:04:05Z"`)
			content, err = json.MarshalIndent(document, "", "  ")
			if err != nil {
				t.Fatalf("encode recovery journal: %v", err)
			}
			if err := os.WriteFile(journalPath, content, 0o600); err != nil {
				t.Fatalf("rewrite recovery journal: %v", err)
			}
			return journal.LoadActivePlanWithOptions(ctx, fixture.paths.JournalPaths(), options)
		},
	})
	if err == nil || !strings.Contains(err.Error(), "captured recovery journal changed before recovery effects") {
		t.Fatalf("ExecuteRecoveryPlan error = %v, want durable-journal drift rejection", err)
	}
	assertRecoveryTestContent(t, filepath.Join(fixture.projectRoot, "AGENTS.md"), fixture.after["AGENTS.md"])
	assertRecoveryJournalRetained(t, fixture.plan)
}

func TestRecoveryRejectsDurableJournalDriftAfterEffectsBeforeRetirement(t *testing.T) {
	fixture := newProjectPathRecoveryFixture(t, projectInstructionRecoverySpec(
		"codex-project",
		target.TargetCodex,
		"AGENTS.md",
	))
	journalPath := filepath.Join(fixture.plan.OperationDir(), "journal.json")
	reloads := 0

	err := executeRecoveryPlanWithOptionsForTest(t.Context(), fixture.plan, fixture.paths, RecoveryOptions{
		Resolver:    destinationResolver(fixture.paths),
		StateCodec:  testStateCodec(),
		StateReader: testStateReader(fixture.paths.StatefilePath),
		Filesystem:  testFilesystem(),
		reloadPlan: func(ctx context.Context, options journal.PlanLoadOptions) (recovery.Plan, error) {
			reloads++
			if reloads == 2 {
				if err := mutatePublishedJournalTimestamp(journalPath); err != nil {
					t.Fatalf("mutate recovery journal after effects: %v", err)
				}
			}
			return journal.LoadActivePlanWithOptions(ctx, fixture.paths.JournalPaths(), options)
		},
	})
	if err == nil || !strings.Contains(err.Error(), "captured recovery journal changed after recovery effects") {
		t.Fatalf("ExecuteRecoveryPlan error = %v, want post-effect journal drift rejection", err)
	}
	if reloads != 2 {
		t.Fatalf("recovery reloads = %d, want 2", reloads)
	}
	assertRecoveryTestContent(t, filepath.Join(fixture.projectRoot, "AGENTS.md"), fixture.before["AGENTS.md"])
	assertRecoveryJournalRetained(t, fixture.plan)
}

func TestRecoveryRejectsStatefileRewriteImmediatelyBeforeHostEffect(t *testing.T) {
	fixture := newProjectPathRecoveryFixture(t, projectInstructionRecoverySpec(
		"codex-project",
		target.TargetCodex,
		"AGENTS.md",
	))
	statefileContent, err := os.ReadFile(fixture.paths.StatefilePath)
	if err != nil {
		t.Fatalf("read recovery statefile: %v", err)
	}
	hostActions := 0

	err = executeRecoveryPlanWithOptionsForTest(t.Context(), fixture.plan, fixture.paths, RecoveryOptions{
		Resolver:    destinationResolver(fixture.paths),
		StateCodec:  testStateCodec(),
		StateReader: testStateReader(fixture.paths.StatefilePath),
		Filesystem:  testFilesystem(),
		beforeHostAction: func(int) error {
			hostActions++
			return os.WriteFile(
				fixture.paths.StatefilePath,
				append(append([]byte(nil), statefileContent...), '\n'),
				0o600,
			)
		},
	})
	var stale mutation.StaleSnapshotError
	if !errors.As(err, &stale) {
		t.Fatalf("ExecuteRecoveryPlan error = %v, want stale semantic witness", err)
	}
	if hostActions != 1 {
		t.Fatalf("before-host callbacks = %d, want 1", hostActions)
	}
	assertRecoveryTestContent(t, filepath.Join(fixture.projectRoot, "AGENTS.md"), fixture.after["AGENTS.md"])
	assertRecoveryJournalRetained(t, fixture.plan)
}

func TestRecoveryRejectsStatefileRewriteImmediatelyBeforeRetirement(t *testing.T) {
	fixture := newProjectPathRecoveryFixture(t, projectInstructionRecoverySpec(
		"codex-project",
		target.TargetCodex,
		"AGENTS.md",
	))
	statefileContent, err := os.ReadFile(fixture.paths.StatefilePath)
	if err != nil {
		t.Fatalf("read recovery statefile: %v", err)
	}

	err = executeRecoveryPlanWithOptionsForTest(t.Context(), fixture.plan, fixture.paths, RecoveryOptions{
		Resolver:    destinationResolver(fixture.paths),
		StateCodec:  testStateCodec(),
		StateReader: testStateReader(fixture.paths.StatefilePath),
		Filesystem:  testFilesystem(),
		beforeRetirement: func() error {
			return os.WriteFile(
				fixture.paths.StatefilePath,
				append(append([]byte(nil), statefileContent...), '\n'),
				0o600,
			)
		},
	})
	var stale mutation.StaleSnapshotError
	if !errors.As(err, &stale) {
		t.Fatalf("ExecuteRecoveryPlan error = %v, want stale semantic witness", err)
	}
	assertRecoveryTestContent(t, filepath.Join(fixture.projectRoot, "AGENTS.md"), fixture.before["AGENTS.md"])
	assertRecoveryJournalRetained(t, fixture.plan)
}

func TestRecoveryRejectsStatefileSuccessorAdoptedAfterFinalHostEffect(t *testing.T) {
	fixture := newProjectPathRecoveryFixture(t, projectInstructionRecoverySpec(
		"codex-project",
		target.TargetCodex,
		"AGENTS.md",
	))
	stateBefore, err := testStateCodec().Encode(fixture.plan.StatefileBefore())
	if err != nil {
		t.Fatalf("encode recovery statefile before-image: %v", err)
	}
	acceptedEffects := 0

	err = executeRecoveryPlanWithOptionsForTest(t.Context(), fixture.plan, fixture.paths, RecoveryOptions{
		Resolver:    destinationResolver(fixture.paths),
		StateCodec:  testStateCodec(),
		StateReader: testStateReader(fixture.paths.StatefilePath),
		Filesystem:  testFilesystem(),
		AcceptVisibilityChanges: func(context.Context) error {
			acceptedEffects++
			if acceptedEffects != 1 {
				return nil
			}
			return os.WriteFile(fixture.paths.StatefilePath, stateBefore, 0o600)
		},
	})
	var stale mutation.StaleSnapshotError
	if !errors.As(err, &stale) {
		t.Fatalf("ExecuteRecoveryPlan error = %v, want stale post-effect statefile basis", err)
	}
	if acceptedEffects != 1 {
		t.Fatalf("accepted recovery effects = %d, want 1", acceptedEffects)
	}
	assertRecoveryTestContent(t, filepath.Join(fixture.projectRoot, "AGENTS.md"), fixture.before["AGENTS.md"])
	assertRecoveryJournalRetained(t, fixture.plan)
}

func TestRecoveryRejectsByteIdenticalJournalDirectoryReplacementAfterEffects(t *testing.T) {
	fixture := newProjectPathRecoveryFixture(t, projectInstructionRecoverySpec(
		"codex-project",
		target.TargetCodex,
		"AGENTS.md",
	))
	original := filepath.Join(fixture.base, "held-journal")
	reloads := 0

	err := executeRecoveryPlanWithOptionsForTest(t.Context(), fixture.plan, fixture.paths, RecoveryOptions{
		Resolver:    destinationResolver(fixture.paths),
		StateCodec:  testStateCodec(),
		StateReader: testStateReader(fixture.paths.StatefilePath),
		Filesystem:  testFilesystem(),
		reloadPlan: func(ctx context.Context, options journal.PlanLoadOptions) (recovery.Plan, error) {
			reloads++
			if reloads == 2 {
				if err := os.Rename(fixture.plan.OperationDir(), original); err != nil {
					t.Fatalf("move original recovery journal: %v", err)
				}
				if err := os.Mkdir(fixture.plan.OperationDir(), 0o700); err != nil {
					t.Fatalf("create replacement recovery journal: %v", err)
				}
				if err := os.CopyFS(fixture.plan.OperationDir(), os.DirFS(original)); err != nil {
					t.Fatalf("copy byte-identical recovery journal: %v", err)
				}
				if err := filepath.WalkDir(original, func(path string, entry os.DirEntry, walkErr error) error {
					if walkErr != nil {
						return walkErr
					}
					relative, err := filepath.Rel(original, path)
					if err != nil {
						return err
					}
					info, err := entry.Info()
					if err != nil {
						return err
					}
					return os.Chmod(filepath.Join(fixture.plan.OperationDir(), relative), info.Mode().Perm())
				}); err != nil {
					t.Fatalf("preserve replacement journal modes: %v", err)
				}
			}
			return journal.LoadActivePlanWithOptions(ctx, fixture.paths.JournalPaths(), options)
		},
	})
	if err == nil || !strings.Contains(err.Error(), "active recovery journal changed after recovery effects") {
		t.Fatalf("ExecuteRecoveryPlan error = %v, want post-effect directory identity rejection", err)
	}
	if reloads != 2 {
		t.Fatalf("recovery reloads = %d, want 2", reloads)
	}
	assertRecoveryTestContent(t, filepath.Join(fixture.projectRoot, "AGENTS.md"), fixture.before["AGENTS.md"])
	assertRecoveryJournalRetained(t, fixture.plan)
}

func TestRecoveryRejectsProjectRootReplacementAfterFinalReload(t *testing.T) {
	fixture := newProjectPathRecoveryFixture(t, projectInstructionRecoverySpec(
		"codex-project",
		target.TargetCodex,
		"AGENTS.md",
	))
	movedRoot := fixture.projectRoot + "-moved"

	err := executeRecoveryPlanWithOptionsForTest(context.Background(), fixture.plan, fixture.paths, RecoveryOptions{
		Resolver:    destinationResolver(fixture.paths),
		StateCodec:  testStateCodec(),
		StateReader: testStateReader(fixture.paths.StatefilePath),
		Filesystem:  testFilesystem(),
		reloadPlan: func(ctx context.Context, options journal.PlanLoadOptions) (recovery.Plan, error) {
			current, err := journal.LoadActivePlanWithOptions(ctx, fixture.paths.JournalPaths(), options)
			if err != nil {
				return recovery.Plan{}, err
			}
			if err := os.Rename(fixture.projectRoot, movedRoot); err != nil {
				t.Fatalf("move selected project root: %v", err)
			}
			if err := os.Mkdir(fixture.projectRoot, 0o700); err != nil {
				t.Fatalf("create replacement project root: %v", err)
			}
			writeRecoveryTestFile(t, filepath.Join(fixture.projectRoot, "AGENTS.md"), []byte("replacement\n"))
			return current, nil
		},
	})
	if !hasRootedPathFailureKind(err, rootedpath.FailureRootReplaced) {
		t.Fatalf("ExecuteRecoveryPlan error = %v, want %s", err, rootedpath.FailureRootReplaced)
	}
	assertRecoveryTestContent(t, filepath.Join(fixture.projectRoot, "AGENTS.md"), []byte("replacement\n"))
	assertRecoveryTestContent(t, filepath.Join(movedRoot, "AGENTS.md"), fixture.after["AGENTS.md"])
	assertRecoveryJournalRetained(t, fixture.plan)
}

func TestRecoveryRejectsProjectAncestorSymlinkAfterFinalReload(t *testing.T) {
	const destination = ".agents/skills/recovery-ancestor"
	const marker = destination + "/SKILL.md"
	fixture := newProjectPathRecoveryFixture(t, projectSkillRecoverySpec("recovery-ancestor", destination))
	outside := filepath.Join(fixture.base, "outside")
	moved := filepath.Join(fixture.projectRoot, ".agents", "skills-original")
	outsideContent := []byte("outside sentinel\n")

	err := executeRecoveryPlanWithOptionsForTest(context.Background(), fixture.plan, fixture.paths, RecoveryOptions{
		Resolver:    destinationResolver(fixture.paths),
		StateCodec:  testStateCodec(),
		StateReader: testStateReader(fixture.paths.StatefilePath),
		Filesystem:  testFilesystem(),
		reloadPlan: func(ctx context.Context, options journal.PlanLoadOptions) (recovery.Plan, error) {
			current, err := journal.LoadActivePlanWithOptions(ctx, fixture.paths.JournalPaths(), options)
			if err != nil {
				return recovery.Plan{}, err
			}
			if err := os.Rename(filepath.Join(fixture.projectRoot, ".agents", "skills"), moved); err != nil {
				t.Fatalf("move project destination ancestor: %v", err)
			}
			if err := os.MkdirAll(filepath.Join(outside, "recovery-ancestor"), 0o700); err != nil {
				t.Fatalf("create outside directory: %v", err)
			}
			writeRecoveryTestFile(t, filepath.Join(outside, "recovery-ancestor", "SKILL.md"), outsideContent)
			if err := os.Symlink(outside, filepath.Join(fixture.projectRoot, ".agents", "skills")); err != nil {
				t.Fatalf("replace project ancestor with symlink: %v", err)
			}
			return current, nil
		},
	})
	if !hasRootedPathFailureKind(err, rootedpath.FailureAncestorSymlink) {
		t.Fatalf("ExecuteRecoveryPlan error = %v, want %s", err, rootedpath.FailureAncestorSymlink)
	}
	assertRecoveryTestContent(t, filepath.Join(outside, "recovery-ancestor", "SKILL.md"), outsideContent)
	assertRecoveryTestContent(t, filepath.Join(moved, "recovery-ancestor", "SKILL.md"), fixture.after[marker])
	assertRecoveryJournalRetained(t, fixture.plan)
}

func TestRecoveryCancellationAfterFirstWriteCompensatesOnlyThatWrite(t *testing.T) {
	specs := []projectPathRecoverySpec{
		projectInstructionRecoverySpec("codex-project", target.TargetCodex, "AGENTS.md"),
		projectInstructionRecoverySpec("claude-project", target.TargetClaudeCode, "CLAUDE.md"),
	}
	for i, name := range []string{"after last action", "before next action"} {
		t.Run(name, func(t *testing.T) {
			fixture := newProjectPathRecoveryFixture(t, specs[:i+1]...)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			visited, accepted := 0, 0
			err := executeRecoveryPlanWithOptionsForTest(ctx, fixture.plan, fixture.paths, RecoveryOptions{
				Resolver:    destinationResolver(fixture.paths),
				StateCodec:  testStateCodec(),
				StateReader: testStateReader(fixture.paths.StatefilePath),
				Filesystem:  testFilesystem(),
				beforeHostAction: func(int) error {
					visited++
					return nil
				},
				AcceptVisibilityChanges: func(ctx context.Context) error {
					accepted++
					if accepted == 1 {
						cancel()
						return nil
					}
					return ctx.Err()
				},
			})
			if !errors.Is(err, context.Canceled) || visited != 1 || accepted != 2 {
				t.Fatalf("recovery = %v; visited %d actions and accepted %d effects, want cancellation after one write and its compensation", err, visited, accepted)
			}
			for destination, content := range fixture.after {
				assertRecoveryTestContent(t, filepath.Join(fixture.projectRoot, filepath.FromSlash(destination)), content)
			}
			assertRecoveryJournalRetained(t, fixture.plan)
		})
	}
}

func TestRecoveryFailureRollsBackPriorProjectWritesThroughRootAuthority(t *testing.T) {
	fixture := newProjectPathRecoveryFixture(
		t,
		projectInstructionRecoverySpec("codex-project", target.TargetCodex, "AGENTS.md"),
		projectInstructionRecoverySpec("claude-project", target.TargetClaudeCode, "CLAUDE.md"),
	)
	tamperedDestination := ""

	err := executeRecoveryPlanWithOptionsForTest(context.Background(), fixture.plan, fixture.paths, RecoveryOptions{
		Resolver:    destinationResolver(fixture.paths),
		StateCodec:  testStateCodec(),
		StateReader: testStateReader(fixture.paths.StatefilePath),
		Filesystem:  testFilesystem(),
		reloadPlan: func(ctx context.Context, options journal.PlanLoadOptions) (recovery.Plan, error) {
			current, err := journal.LoadActivePlanWithOptions(ctx, fixture.paths.JournalPaths(), options)
			if err != nil {
				return recovery.Plan{}, err
			}
			actions := current.Actions()
			if len(actions) != 2 {
				t.Fatalf("recovery actions = %d, want 2", len(actions))
			}
			tampered := actions[len(actions)-1]
			tamperedDestination = tampered.Destination
			if err := os.WriteFile(
				filepath.Join(current.OperationDir(), filepath.FromSlash(tampered.BackupPath)),
				[]byte("tampered backup\n"),
				0o600,
			); err != nil {
				t.Fatalf("tamper final recovery backup: %v", err)
			}
			return current, nil
		},
	})
	if err == nil || (!strings.Contains(err.Error(), "backup work changed") &&
		!strings.Contains(err.Error(), "does not match expected hash")) {
		t.Fatalf("ExecuteRecoveryPlan error = %v, want bounded backup mismatch", err)
	}
	if tamperedDestination == "" {
		t.Fatal("test did not select a backup to tamper")
	}
	for destination, content := range fixture.after {
		assertRecoveryTestContent(t, filepath.Join(fixture.projectRoot, filepath.FromSlash(destination)), content)
	}
	assertRecoveryJournalRetained(t, fixture.plan)
}

type projectPathRecoveryFixture struct {
	base        string
	projectRoot string
	paths       Paths
	plan        recovery.Plan
	afterState  durable.Snapshot
	before      map[string][]byte
	after       map[string][]byte
}

type projectPathRecoverySpec struct {
	name             string
	entityKind       entity.Kind
	placementID      string
	consumerTargets  []target.Target
	contentKind      realization.PathProjectionContentKind
	permissionPolicy realization.PathPermissionPolicy
	destination      string
	marker           string
}

func projectInstructionRecoverySpec(
	name string,
	selectedTarget target.Target,
	destination string,
) projectPathRecoverySpec {
	var placementID string
	switch {
	case selectedTarget == target.TargetCodex && destination == "AGENTS.md":
		placementID = "instructions.project.agents"
	case selectedTarget == target.TargetClaudeCode && destination == "CLAUDE.md":
		placementID = "instructions.project.claude"
	default:
		panic(fmt.Sprintf(
			"unsupported project instruction recovery fixture target=%q destination=%q",
			selectedTarget,
			destination,
		))
	}
	return projectPathRecoverySpec{
		name:             name,
		entityKind:       entity.KindInstructions,
		placementID:      placementID,
		consumerTargets:  []target.Target{selectedTarget},
		contentKind:      realization.PathProjectionFile,
		permissionPolicy: realization.PathPermissionsExecutableClass,
		destination:      destination,
	}
}

func projectSkillRecoverySpec(name string, destination string) projectPathRecoverySpec {
	return projectPathRecoverySpec{
		name:             name,
		entityKind:       entity.KindSkill,
		placementID:      "skill.project.agents",
		consumerTargets:  []target.Target{target.TargetCodex},
		contentKind:      realization.PathProjectionDirectory,
		permissionPolicy: realization.PathPermissionsNone,
		destination:      destination,
		marker:           "SKILL.md",
	}
}

func newProjectPathRecoveryFixture(
	t *testing.T,
	specs ...projectPathRecoverySpec,
) projectPathRecoveryFixture {
	t.Helper()
	base := t.TempDir()
	projectRoot := filepath.Join(base, "project")
	stateDir := filepath.Join(base, "state")
	if err := os.MkdirAll(projectRoot, 0o700); err != nil {
		t.Fatalf("create project root: %v", err)
	}
	paths := Paths{
		RecoveryDir:           filepath.Join(stateDir, "recovery"),
		StateDir:              stateDir,
		StatefilePath:         filepath.Join(stateDir, "state.json"),
		ManifestRoot:          projectRoot,
		DataDir:               filepath.Join(stateDir, "data"),
		OwnershipRegistryPath: filepath.Join(stateDir, "ownership.json"),
	}

	mutations := make([]journalrecord.ManagedPathMutation, 0, len(specs))
	evidence := make([]observe.ManagedPathEvidence, 0, len(specs))
	currentPaths := make([]durable.ManagedPathState, 0, len(specs))
	nextPaths := make([]durable.ManagedPathState, 0, len(specs))
	afterSources := make(map[string]string, len(specs))
	beforeContent := make(map[string][]byte, len(specs))
	afterContent := make(map[string][]byte, len(specs))
	for index, spec := range specs {
		entityID, err := entity.New(spec.entityKind, spec.name)
		if err != nil {
			t.Fatalf("construct recovery entity %q: %v", spec.name, err)
		}
		subject, err := topologyprojection.Subject(entityID, spec.placementID)
		if err != nil {
			t.Fatalf("lower recovery subject %q: %v", spec.name, err)
		}

		before := []byte("before:" + spec.destination + "\n")
		after := []byte("after:" + spec.destination + "\n")
		hostPath := filepath.Join(projectRoot, filepath.FromSlash(spec.destination))
		afterSource := filepath.Join(base, "after", fmt.Sprintf("%03d", index))
		beforeMarker := hostPath
		afterMarker := afterSource
		markerDestination := spec.destination
		liveMode := os.FileMode(0o600)
		expectedMode := os.FileMode(0o600)
		if spec.contentKind == realization.PathProjectionDirectory {
			beforeMarker = filepath.Join(hostPath, filepath.FromSlash(spec.marker))
			afterMarker = filepath.Join(afterSource, filepath.FromSlash(spec.marker))
			markerDestination = filepath.ToSlash(filepath.Join(spec.destination, spec.marker))
			liveMode = 0o700
			expectedMode = 0
		}
		writeRecoveryTestFile(t, beforeMarker, before)
		writeRecoveryTestFile(t, afterMarker, after)
		beforeHashValue, _, err := access.HashPath(context.Background(), hostPath)
		if err != nil {
			t.Fatalf("hash before recovery path %q: %v", spec.destination, err)
		}
		afterHashValue, _, err := access.HashPath(context.Background(), afterSource)
		if err != nil {
			t.Fatalf("hash after recovery path %q: %v", spec.destination, err)
		}
		beforeHash := beforeHashValue
		afterHash := afterHashValue
		previous, err := durable.NewManagedPathState(
			subject,
			spec.consumerTargets,
			target.ScopeProject,
			outputtest.Parse(t, spec.destination),
			beforeHash,
			spec.contentKind,
			spec.permissionPolicy,
			0,
		)
		if err != nil {
			t.Fatalf("construct previous recovery path %q: %v", spec.destination, err)
		}
		next, err := durable.NewManagedPathState(
			subject,
			spec.consumerTargets,
			target.ScopeProject,
			outputtest.Parse(t, spec.destination),
			afterHash,
			spec.contentKind,
			spec.permissionPolicy,
			0,
		)
		if err != nil {
			t.Fatalf("construct next recovery path %q: %v", spec.destination, err)
		}
		mutationRequest, err := journalrecord.NewManagedPathReplaceMutation(
			subject,
			spec.consumerTargets,
			target.ScopeProject,
			outputtest.Parse(t, spec.destination),
			afterHash,
			beforeHash,
			spec.contentKind,
			expectedMode,
			previous,
		)
		if err != nil {
			t.Fatalf("construct recovery mutation %q: %v", spec.destination, err)
		}
		observation, err := observe.NewManagedPathEvidence(
			subject,
			outputtest.Parse(t, spec.destination),
			true,
			beforeHash,
			liveMode,
		)
		if err != nil {
			t.Fatalf("construct recovery evidence %q: %v", spec.destination, err)
		}
		mutations = append(mutations, mutationRequest)
		evidence = append(evidence, observation)
		currentPaths = append(currentPaths, previous)
		nextPaths = append(nextPaths, next)
		afterSources[spec.destination] = afterSource
		beforeContent[markerDestination] = before
		afterContent[markerDestination] = after
	}
	currentState, err := durable.NewSnapshot(durable.SnapshotInput{
		ManagedPaths: currentPaths,
	})
	if err != nil {
		t.Fatalf("construct current project recovery snapshot: %v", err)
	}
	nextState, err := durable.NewSnapshot(durable.SnapshotInput{
		ManagedPaths: nextPaths,
		PendingCarrierInstalls: []durablecarrier.PendingCarrierInstall{
			recoveryTestPendingCarrierInstall(
				t,
				paths.StatefilePath,
				filepath.Join(projectRoot, "daem.toml"),
			),
		},
	})
	if err != nil {
		t.Fatalf("construct next project recovery snapshot: %v", err)
	}
	createdAt := time.Date(2026, time.July, 13, 12, 0, 0, 0, time.UTC)
	if _, err := journalpublication.CaptureJournalWithOptions(
		context.Background(),
		paths.JournalPaths(),
		journalpublication.OperationID(createdAt),
		createdAt,
		currentState,
		nextState,
		journalpublication.CaptureOptions{
			Filesystem:           testFilesystem(),
			ManagedPathMutations: mutations,
			ManagedPathEvidence:  evidence,
			Resolver:             journalDestinationResolver(paths),
			StateCodec:           testStateCodec(),
		},
	); err != nil {
		t.Fatalf("CaptureJournalWithOptions returned error: %v", err)
	}
	for destination, source := range afterSources {
		hostPath := filepath.Join(projectRoot, filepath.FromSlash(destination))
		if err := os.RemoveAll(hostPath); err != nil {
			t.Fatalf("remove before recovery path %q: %v", destination, err)
		}
		if err := os.Rename(source, hostPath); err != nil {
			t.Fatalf("publish after recovery path %q: %v", destination, err)
		}
	}
	writeRecoveryTestStatefile(t, paths.StatefilePath, currentState)
	recoveryPlan, err := journal.LoadActivePlanWithOptions(
		context.Background(),
		paths.JournalPaths(),
		testPlanLoadOptions(paths),
	)
	if err != nil {
		t.Fatalf("LoadActivePlan returned error: %v", err)
	}
	if recoveryPlan.Classification() != recovery.ClassificationNeedsRollback {
		t.Fatalf("recovery classification = %q, want %q", recoveryPlan.Classification(), recovery.ClassificationNeedsRollback)
	}
	return projectPathRecoveryFixture{
		base:        base,
		projectRoot: projectRoot,
		paths:       paths,
		plan:        recoveryPlan,
		afterState:  nextState,
		before:      beforeContent,
		after:       afterContent,
	}
}

func assertRecoveryTestContent(t *testing.T, path string, want []byte) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read recovery test path %q: %v", path, err)
	}
	if string(content) != string(want) {
		t.Fatalf("recovery test path %q content = %q, want %q", path, content, want)
	}
}

func assertRecoveryTestMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat recovery test path %q: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want.Perm() {
		t.Fatalf("recovery test path %q mode = %04o, want %04o", path, got, want.Perm())
	}
}

func assertRecoveryJournalRetained(t *testing.T, plan recovery.Plan) {
	t.Helper()
	if _, err := os.Stat(plan.OperationDir()); err != nil {
		t.Fatalf("recovery journal was not retained: %v", err)
	}
}
