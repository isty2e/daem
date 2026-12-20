//go:build darwin || linux

package recoverygate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/effect/fileset"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/operationplan"
	daempaths "github.com/isty2e/daem/internal/paths"
)

func TestAbsentStateDirBarrierUsesTransferredCensusAuthority(t *testing.T) {
	censusErr := errors.New("injected retained census failure")
	stateDir := &absentBarrierAuthority{requireClearErr: censusErr}
	paths := daempaths.Paths{
		DataDir:     filepath.Join(t.TempDir(), "data"),
		StateDir:    filepath.Join(t.TempDir(), ".daem"),
		RecoveryDir: filepath.Join(t.TempDir(), "recovery"),
	}
	globalRoot, err := captureGlobalMetadataRoot(t.Context(), paths, stateDir.workBudget())
	if err != nil {
		t.Fatal(err)
	}
	err = validateBarrier(t.Context(), paths, globalRoot, stateDir)
	if !errors.Is(err, censusErr) {
		t.Fatalf("validateBarrier error = %v, want retained census failure", err)
	}
	if stateDir.requireClearCalls != 1 {
		t.Fatalf("retained census calls = %d, want 1", stateDir.requireClearCalls)
	}
}

func TestAbsentStateDirForwardWorkMatchesBarrierAndEnsurePasses(t *testing.T) {
	tests := []struct {
		name        string
		kind        operationplan.EffectStepKind
		count       int
		validations int
		create      bool
	}{
		{name: "barrier", kind: operationplan.EffectStepValidateBarrier, count: 1, validations: 3},
		{name: "first ensure", kind: operationplan.EffectStepEstablishStateDir, count: 1, validations: 6, create: true},
		{name: "later ensure", kind: operationplan.EffectStepEstablishStateDir, count: 2, validations: 13, create: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var builder operationplan.EffectStructureBuilder
			structure, err := builder.Compile(builder.Repeat(test.count, builder.Step("work", test.kind)))
			if err != nil {
				t.Fatal(err)
			}
			plan, err := structure.ReservationDemand()
			if err != nil {
				t.Fatal(err)
			}
			validations, create, err := forwardStateDirValidationPlan(false, plan)
			if err != nil {
				t.Fatal(err)
			}
			if validations != test.validations || create != test.create {
				t.Fatalf("forward plan = (%d, %t), want (%d, %t)", validations, create, test.validations, test.create)
			}
		})
	}
}

func TestForwardEffectReservationRejectsCensusWorkBeforeProviderEffect(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, ".daem")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	paths := daempaths.Paths{
		DataDir:     filepath.Join(t.TempDir(), "data"),
		StateDir:    stateDir,
		RecoveryDir: filepath.Join(stateDir, "recovery"),
	}
	budget := &forwardEffectPathBudget{
		limit:      524_288,
		entryLimit: 0,
		byteLimit:  16 << 30,
	}
	stateAuthority, err := CaptureStateDirBounded(
		t.Context(),
		stateDir,
		256,
		budget,
	)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := NewEffectAuthority(t.Context(), paths)
	if err != nil {
		t.Fatal(err)
	}
	authority.stateDir = stateAuthority
	var builder operationplan.EffectStructureBuilder
	structure, err := builder.Compile(builder.Step("barrier", operationplan.EffectStepValidateBarrier))
	if err != nil {
		t.Fatal(err)
	}
	_, reserveErr := authority.ReserveForwardEffectStructure(structure, "")
	if !errors.Is(reserveErr, fileset.ErrFileSetAccessUnprovable) {
		t.Fatalf("ReserveForwardEffectStructure error = %v, want census budget refusal", reserveErr)
	}
}

func TestForwardEffectReservationRejectsHighCardinalityBeforeProviderEffect(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, ".daem")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	paths := daempaths.Paths{
		DataDir:     filepath.Join(t.TempDir(), "data"),
		StateDir:    stateDir,
		RecoveryDir: filepath.Join(stateDir, "recovery"),
	}
	budget := &forwardEffectPathBudget{
		limit:      524_288,
		entryLimit: 400_000,
		byteLimit:  16 << 30,
	}
	stateAuthority, err := CaptureStateDirBounded(
		t.Context(),
		stateDir,
		256,
		budget,
	)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := NewEffectAuthority(t.Context(), paths)
	if err != nil {
		t.Fatal(err)
	}
	authority.stateDir = stateAuthority
	var builder operationplan.EffectStructureBuilder
	structure, err := builder.Compile(operationplan.EffectSequence(
		builder.Repeat(2, builder.Step("ensure", operationplan.EffectStepEstablishStateDir)),
		builder.Repeat(3, builder.Step("barrier", operationplan.EffectStepValidateBarrier)),
		builder.Repeat(20_000, builder.Step("state", operationplan.EffectStepValidateStateDir)),
		builder.Step("bind", operationplan.EffectStepBindDescendant),
		builder.Repeat(20_000, builder.Step("validate", operationplan.EffectStepValidateDescendant)),
		builder.Repeat(5_000, builder.Step("publish", operationplan.EffectStepPublishDescendant)),
	))
	if err != nil {
		t.Fatal(err)
	}
	_, err = authority.ReserveForwardEffectStructure(structure, filepath.Join(stateDir, "state.json"))
	if !errors.Is(err, fileset.ErrFileSetAccessUnprovable) {
		t.Fatalf("ReserveForwardEffectStructure error = %v, want operation budget refusal", err)
	}
	if _, statErr := os.Lstat(filepath.Join(stateDir, "state.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("statefile exists after failed pre-effect reservation: %v", statErr)
	}
}

func TestEffectAuthorityRejectsStateDirDirectoryReplacement(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, ".daem")
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	paths := daempaths.Paths{
		DataDir:     filepath.Join(t.TempDir(), "data"),
		StateDir:    stateDir,
		RecoveryDir: filepath.Join(stateDir, "recovery"),
	}
	authority, err := NewEffectAuthority(t.Context(), paths)
	if err != nil {
		t.Fatal(err)
	}
	retained := stateDir + "-retained"
	if err := os.Rename(stateDir, retained); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := authority.Validate(t.Context()); !errors.Is(err, fileset.ErrFileSetAccessUnprovable) {
		t.Fatalf("Validate error = %v, want StateDir identity refusal", err)
	}
}

type absentBarrierAuthority struct {
	requireClearErr   error
	requireClearCalls int
}

func (*absentBarrierAuthority) PresentAtCapture() bool { return false }
func (*absentBarrierAuthority) Validate(context.Context) error {
	return nil
}

func (authority *absentBarrierAuthority) RequireClear(context.Context) error {
	authority.requireClearCalls++
	return authority.requireClearErr
}

func (*absentBarrierAuthority) EnsureOwnedIncarnation(context.Context) (bool, error) {
	return false, nil
}

func (*absentBarrierAuthority) workBudget() stateDirPhysicalWorkBudget {
	return &stateDirOperationWorkBudget{}
}

type forwardEffectPathBudget struct {
	used       int
	limit      int
	entries    int
	entryLimit int
	bytes      int64
	byteLimit  int64
}

func (budget *forwardEffectPathBudget) AdmitPathComponents(count int) error {
	return budget.AdmitPhysicalWork(count, 0, 0)
}

func (budget *forwardEffectPathBudget) AdmitPhysicalWork(
	pathComponents int,
	entries int,
	bytes int64,
) error {
	if pathComponents < 0 || pathComponents > budget.limit-budget.used {
		return errors.New("injected forward effect path budget exhausted")
	}
	if entries < 0 || entries > budget.entryLimit-budget.entries {
		return errors.New("injected forward effect entry budget exhausted")
	}
	if bytes < 0 || bytes > budget.byteLimit-budget.bytes {
		return errors.New("injected forward effect byte budget exhausted")
	}
	budget.used += pathComponents
	budget.entries += entries
	budget.bytes += bytes
	return nil
}

var _ rootedpath.PhysicalTraversalBudget = (*forwardEffectPathBudget)(nil)

func TestEffectAuthorityCreatesStateDirBetweenPeerAuthorityValidations(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, ".daem")
	authority, err := NewEffectAuthority(t.Context(), daempaths.Paths{
		DataDir:     filepath.Join(t.TempDir(), "data"),
		StateDir:    stateDir,
		RecoveryDir: filepath.Join(stateDir, "recovery"),
	})
	if err != nil {
		t.Fatal(err)
	}

	validations := 0
	created, err := authority.EnsureStateDirForEffect(
		t.Context(),
		func(_ context.Context, created bool) error {
			validations++
			if created != (validations == 2) {
				t.Fatalf("creation evidence at validation %d = %t", validations, created)
			}
			_, statErr := os.Stat(stateDir)
			if validations == 1 && !os.IsNotExist(statErr) {
				t.Fatalf("StateDir existed during pre-effect validation: %v", statErr)
			}
			if validations == 2 && statErr != nil {
				t.Fatalf("StateDir missing during post-effect validation: %v", statErr)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("EnsureStateDirForEffect: %v", err)
	}
	if !created || validations != 2 {
		t.Fatalf("created, validations = %t, %d; want true, 2", created, validations)
	}

	created, err = authority.EnsureStateDirForEffect(t.Context(), func(_ context.Context, created bool) error {
		if created {
			t.Fatal("existing directory granted creation acceptance")
		}
		return nil
	})
	if err != nil || created {
		t.Fatalf("repeat ensure = %t, %v", created, err)
	}
}

func TestEffectAuthorityDoesNotCreateStateDirAfterPeerValidationFailure(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, ".daem")
	authority, err := NewEffectAuthority(t.Context(), daempaths.Paths{
		DataDir:     filepath.Join(t.TempDir(), "data"),
		StateDir:    stateDir,
		RecoveryDir: filepath.Join(stateDir, "recovery"),
	})
	if err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("peer authority changed")

	created, err := authority.EnsureStateDirForEffect(
		t.Context(),
		func(context.Context, bool) error { return wantErr },
	)
	if !errors.Is(err, wantErr) || created {
		t.Fatalf("EnsureStateDirForEffect = %t, %v; want false, peer error", created, err)
	}
	if _, statErr := os.Stat(stateDir); !os.IsNotExist(statErr) {
		t.Fatalf("StateDir stat error = %v, want absent", statErr)
	}
}

func TestEffectAuthorityCreatesAndBindsFirstStateDirIncarnation(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, ".daem")
	paths := daempaths.Paths{
		DataDir:     filepath.Join(t.TempDir(), "data"),
		StateDir:    stateDir,
		RecoveryDir: filepath.Join(stateDir, "recovery"),
	}
	authority, err := NewEffectAuthority(t.Context(), paths)
	if err != nil {
		t.Fatal(err)
	}
	if err := authority.Validate(t.Context()); err != nil {
		t.Fatalf("Validate absent StateDir: %v", err)
	}
	created, err := authority.EnsureStateDirForEffect(
		t.Context(),
		func(context.Context, bool) error { return nil },
	)
	if err != nil {
		t.Fatalf("EnsureStateDirForEffect: %v", err)
	}
	if !created {
		t.Fatal("EnsureStateDirForEffect did not report the created directory")
	}
	if err := authority.Validate(t.Context()); err != nil {
		t.Fatalf("Validate accepted StateDir: %v", err)
	}

	retained := stateDir + "-retained"
	if err := os.Rename(stateDir, retained); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := authority.Validate(t.Context()); !errors.Is(err, fileset.ErrFileSetAccessUnprovable) {
		t.Fatalf("Validate replacement error = %v, want StateDir identity refusal", err)
	}
}
