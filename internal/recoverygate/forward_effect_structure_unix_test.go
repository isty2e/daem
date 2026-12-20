//go:build darwin || linux

package recoverygate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/operationplan"
	daempaths "github.com/isty2e/daem/internal/paths"
)

func TestStructuralForwardLoweringPreservesReachablePhysicalAlternatives(t *testing.T) {
	t.Parallel()
	authority, stateDir := newStructuralForwardTestAuthority(t, true)
	statefilePath := filepath.Join(stateDir, "state.json")
	structure := incomparableForwardStructure(t)
	structural, err := authority.reachableForwardWork(structure, statefilePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := structure.ReservationDemand()
	if err != nil {
		t.Fatal(err)
	}
	reserved, err := authority.lowerForwardPlan(counts, statefilePath)
	if err != nil {
		t.Fatal(err)
	}
	if !reserved.totalWork.dominates(structural.totalWork) {
		t.Fatalf("reserved total = %+v, structural total = %+v", reserved.totalWork, structural.totalWork)
	}
	if reserved.totalWork.pathComponents <= structural.totalWork.pathComponents {
		t.Fatalf(
			"reserved path work = %d, structural path work = %d; want unreachable semantic combination removed",
			reserved.totalWork.pathComponents,
			structural.totalWork.pathComponents,
		)
	}
}

func TestStructuralForwardLoweringUsesAbsentStateDirBranchCosts(t *testing.T) {
	t.Parallel()
	authority, _ := newStructuralForwardTestAuthority(t, false)
	var builder operationplan.EffectStructureBuilder
	structure, err := builder.Compile(builder.Choice(
		"absent-state-dir-alternatives",
		builder.Step("ensure", operationplan.EffectStepEstablishStateDir),
		builder.Step("barrier", operationplan.EffectStepValidateBarrier),
	))
	if err != nil {
		t.Fatal(err)
	}
	structural, err := authority.reachableForwardWork(structure, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := structure.ReservationDemand()
	if err != nil {
		t.Fatal(err)
	}
	reserved, err := authority.lowerForwardPlan(counts, "")
	if err != nil {
		t.Fatal(err)
	}
	if !reserved.totalWork.dominates(structural.totalWork) ||
		reserved.totalWork.pathComponents <= structural.totalWork.pathComponents {
		t.Fatalf(
			"absent StateDir reserved total = %+v, structural total = %+v",
			reserved.totalWork,
			structural.totalWork,
		)
	}
}

func TestReserveForwardEffectStructureEnforcesReservedCounts(t *testing.T) {
	t.Parallel()
	authority, stateDir := newStructuralForwardTestAuthority(t, true)
	forward, err := authority.ReserveForwardEffectStructure(incomparableForwardStructure(t), filepath.Join(stateDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := forward.Validate(t.Context()); err != nil {
		t.Fatalf("first barrier validation: %v", err)
	}
	if err := forward.Validate(t.Context()); err != nil {
		t.Fatalf("second barrier validation: %v", err)
	}
	if err := forward.Validate(t.Context()); err != nil {
		t.Fatalf("third barrier validation: %v", err)
	}
	if err := forward.Validate(t.Context()); err == nil ||
		!strings.Contains(err.Error(), "exceeded the reserved forward plan") {
		t.Fatalf("fourth barrier validation error = %v", err)
	}
	if _, err := forward.TakeDescendant(); err != nil {
		t.Fatalf("take descendant reservation: %v", err)
	}
}

func TestReserveForwardEffectExecutionDerivesStructuralUpperBound(t *testing.T) {
	t.Parallel()
	authority, stateDir := newStructuralForwardTestAuthority(t, true)
	statefilePath := filepath.Join(stateDir, "state.json")
	structure := incomparableForwardStructure(t)

	barrierExecution, err := authority.ReserveForwardEffectExecution(
		structure,
		statefilePath,
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := barrierExecution.SelectAlternative("physical-alternatives", 0); err != nil {
		t.Fatal(err)
	}
	for _, stepID := range []string{"barrier-1", "barrier-2", "barrier-3"} {
		if err := barrierExecution.ValidateBarrier(t.Context(), stepID); err != nil {
			t.Fatalf("validate %s: %v", stepID, err)
		}
	}
	if err := barrierExecution.Finish(); err != nil {
		t.Fatal(err)
	}
	if err := barrierExecution.Close(); err != nil {
		t.Fatal(err)
	}

	descendantExecution, err := authority.ReserveForwardEffectExecution(
		structure,
		statefilePath,
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := descendantExecution.SelectAlternative("physical-alternatives", 1); err != nil {
		t.Fatal(err)
	}
	if err := descendantExecution.BindDescendant(t.Context(), "bind"); err != nil {
		t.Fatal(err)
	}
	published := false
	if err := descendantExecution.PublishDescendant(
		"commit",
		func(_ *rootedpath.EntryAuthority) error {
			published = true
			return nil
		},
	); err != nil {
		t.Fatal(err)
	}
	if !published {
		t.Fatal("descendant publication callback was not invoked")
	}
	if err := descendantExecution.CloseDescendant(); err != nil {
		t.Fatal(err)
	}
	if err := descendantExecution.Finish(); err != nil {
		t.Fatal(err)
	}
	if err := descendantExecution.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestReserveForwardEffectExecutionRequiresExactDescendantBinding(t *testing.T) {
	t.Parallel()
	authority, stateDir := newStructuralForwardTestAuthority(t, true)
	if _, err := authority.ReserveForwardEffectExecution(
		incomparableForwardStructure(t),
		"",
	); err == nil || !strings.Contains(err.Error(), "requires a descendant path binding") {
		t.Fatalf("missing descendant binding error = %v", err)
	}

	var builder operationplan.EffectStructureBuilder
	structure, err := builder.Compile(
		builder.Step("terminal", operationplan.EffectStepTerminal),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authority.ReserveForwardEffectExecution(
		structure,
		filepath.Join(stateDir, "state.json"),
	); err == nil || !strings.Contains(err.Error(), "set without descendant demand") {
		t.Fatalf("unused descendant binding error = %v", err)
	}

	var bindBuilder operationplan.EffectStructureBuilder
	bindOnly, err := bindBuilder.Compile(
		bindBuilder.Step("bind", operationplan.EffectStepBindDescendant),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authority.ReserveForwardEffectExecution(bindOnly, ""); err == nil ||
		!strings.Contains(err.Error(), "requires a descendant path binding") {
		t.Fatalf("bind-only missing path error = %v", err)
	}

	var repeatedBuilder operationplan.EffectStructureBuilder
	repeated, err := repeatedBuilder.Compile(operationplan.EffectSequence(
		repeatedBuilder.Step("bind-1", operationplan.EffectStepBindDescendant),
		repeatedBuilder.Step("bind-2", operationplan.EffectStepBindDescendant),
	))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authority.ReserveForwardEffectExecution(
		repeated,
		filepath.Join(stateDir, "state.json"),
	); err == nil || !strings.Contains(err.Error(), "at most one is supported") {
		t.Fatalf("repeated descendant binding error = %v", err)
	}
}

func TestReserveForwardEffectExecutionAdmitsReachablePhysicalFrontier(t *testing.T) {
	t.Parallel()
	authority, stateDir := newStructuralForwardTestAuthority(t, true)
	structure := incomparableForwardStructure(t)
	descendantPath := filepath.Join(stateDir, "state.json")
	structuralWork, err := authority.reachableForwardWork(structure, descendantPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := structure.ReservationDemand()
	if err != nil {
		t.Fatal(err)
	}
	synthetic, err := authority.lowerForwardPlan(counts, descendantPath)
	if err != nil {
		t.Fatal(err)
	}
	if synthetic.totalWork == structuralWork.totalWork {
		t.Fatal("fixture does not distinguish reachable frontier from synthetic count maximum")
	}
	recorder := &boundedRecordingStateDirWorkBudget{limit: structuralWork.totalWork}
	authority.stateDir.state.physicalWorkBudget = recorder
	execution, err := authority.ReserveForwardEffectExecution(structure, descendantPath)
	if err != nil {
		t.Fatalf("reserve reachable physical frontier: %v", err)
	}
	if recorder.calls != 1 || recorder.admitted != structuralWork.totalWork {
		t.Fatalf(
			"admitted work = calls=%d work=%+v, want calls=1 work=%+v",
			recorder.calls,
			recorder.admitted,
			structuralWork.totalWork,
		)
	}
	if err := execution.Close(); err != nil {
		t.Fatal(err)
	}
}

type boundedRecordingStateDirWorkBudget struct {
	limit    stateDirPhysicalWork
	admitted stateDirPhysicalWork
	calls    int
}

func (budget *boundedRecordingStateDirWorkBudget) AdmitPathComponents(count int) error {
	return budget.AdmitPhysicalWork(count, 0, 0)
}

func (budget *boundedRecordingStateDirWorkBudget) AdmitPhysicalWork(
	pathComponents int,
	entries int,
	bytes int64,
) error {
	next, err := budget.admitted.add(stateDirPhysicalWork{
		pathComponents: pathComponents,
		entries:        entries,
		bytes:          bytes,
	})
	if err != nil {
		return err
	}
	if next.pathComponents > budget.limit.pathComponents ||
		next.entries > budget.limit.entries ||
		next.bytes > budget.limit.bytes {
		return fmt.Errorf("physical reservation exceeds test frontier")
	}
	budget.admitted = next
	budget.calls++
	return nil
}

func incomparableForwardStructure(t *testing.T) operationplan.EffectStructure {
	t.Helper()
	var builder operationplan.EffectStructureBuilder
	barriers := operationplan.EffectSequence(
		builder.Step("barrier-1", operationplan.EffectStepValidateBarrier),
		builder.Step("barrier-2", operationplan.EffectStepValidateBarrier),
		builder.Step("barrier-3", operationplan.EffectStepValidateBarrier),
	)
	choice := builder.Choice(
		"physical-alternatives",
		barriers,
		operationplan.EffectSequence(
			builder.Step("bind", operationplan.EffectStepBindDescendant),
			builder.Step("commit", operationplan.EffectStepPublishDescendant),
		),
	)
	structure, err := builder.Compile(choice)
	if err != nil {
		t.Fatal(err)
	}
	return structure
}

func newStructuralForwardTestAuthority(t *testing.T, present bool) (EffectAuthority, string) {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, ".daem")
	if present {
		if err := os.Mkdir(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	authority, err := NewEffectAuthority(t.Context(), daempaths.Paths{
		DataDir:     filepath.Join(t.TempDir(), "data"),
		StateDir:    stateDir,
		RecoveryDir: filepath.Join(stateDir, "recovery"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return authority, stateDir
}
