package hostmutation

import (
	"fmt"
	"iter"

	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/output"
)

type ManagedPathPhase uint8

const (
	ManagedPathPublishPhase ManagedPathPhase = iota + 1
	ManagedPathRetirePhase
)

type ManagedPathOperation struct {
	effect        effectpreparation.ManagedPathEffect
	mutation      journalrecord.ManagedPathMutation
	effectIndex   int
	mutationIndex int
	relocation    bool
	phase         ManagedPathPhase
}

// Destination is the physical step's endpoint, including the old path on departure.
func (operation ManagedPathOperation) Destination() output.Destination {
	return operation.mutation.Destination()
}

func (operation ManagedPathOperation) mutatesHost() bool {
	switch operation.mutation.Kind() {
	case journalrecord.CaptureCreate, journalrecord.CaptureReplace, journalrecord.CaptureRemove:
		return true
	}
	return false
}

func (operation ManagedPathOperation) ScheduleReference() string {
	prefix := "apply/managed-publish"
	if operation.phase == ManagedPathRetirePhase {
		prefix = "apply/managed-retire"
	}
	return fmt.Sprintf("%s/%d", prefix, operation.effectIndex)
}

// ManagedPathSchedule retains journal order. Execution publishes the new
// endpoints before retiring old ones, without renumbering journal entries.
type ManagedPathSchedule struct {
	steps []ManagedPathOperation
}

func PlanManagedPaths(effects []effectpreparation.ManagedPathEffect) (ManagedPathSchedule, error) {
	steps := make([]ManagedPathOperation, 0, len(effects))
	var endpoints []journalrecord.ManagedPathMutation
	for i, effect := range effects {
		var err error
		endpoints, err = effect.AppendJournalMutations(endpoints[:0])
		if err != nil {
			return ManagedPathSchedule{}, fmt.Errorf("managed path effect[%d]: %w", i, err)
		}
		for j, mutation := range endpoints {
			phase := ManagedPathPublishPhase
			if j > 0 || mutation.Kind() == journalrecord.CaptureRemove || mutation.Kind() == journalrecord.CaptureHandoff {
				phase = ManagedPathRetirePhase
			}
			steps = append(steps, ManagedPathOperation{
				effect: effect, effectIndex: i, mutation: mutation, mutationIndex: len(steps),
				phase: phase, relocation: len(endpoints) == 2,
			})
		}
	}
	return ManagedPathSchedule{steps: steps}, nil
}

// JournalMutations returns the capture inputs indexed by execution progress.
func (schedule ManagedPathSchedule) JournalMutations() []journalrecord.ManagedPathMutation {
	mutations := make([]journalrecord.ManagedPathMutation, len(schedule.steps))
	for i, step := range schedule.steps {
		mutations[i] = step.mutation
	}
	return mutations
}

func (schedule ManagedPathSchedule) Operations(phase ManagedPathPhase) iter.Seq[ManagedPathOperation] {
	return func(yield func(ManagedPathOperation) bool) {
		for _, step := range schedule.steps {
			if step.phase == phase && !yield(step) {
				return
			}
		}
	}
}
