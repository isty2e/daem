package durable

import (
	"testing"
	"time"

	durableattempt "github.com/isty2e/daem/internal/assurance/durable/attempt"
	"github.com/isty2e/daem/internal/topology"
)

func TestSnapshotWithoutManagedProjectionsPreservesUnselectedFacts(t *testing.T) {
	firstPath := testManagedPath(t, "release", ".agents/skills/release")
	otherPath := testManagedPath(t, "keep", ".agents/skills/keep")
	firstAggregate := testManagedAggregate(t, "release", "check release")
	otherAggregate := testManagedAggregate(t, "keep", "check keep")
	attempt := testDelegateAttempt(t, time.Unix(10, 0))
	before, err := NewSnapshot(SnapshotInput{
		ManagedPaths:      []ManagedPathState{firstPath, otherPath},
		ManagedAggregates: []ManagedAggregateState{firstAggregate, otherAggregate},
		DelegateAttempts:  []durableattempt.DelegateAttempt{attempt},
	})
	if err != nil {
		t.Fatal(err)
	}

	after, err := before.WithoutManagedProjections([]topology.SubjectID{firstAggregate.Subject(), firstPath.Subject()})
	if err != nil {
		t.Fatal(err)
	}
	want, err := NewSnapshot(SnapshotInput{
		ManagedPaths:      []ManagedPathState{otherPath},
		ManagedAggregates: []ManagedAggregateState{otherAggregate},
		DelegateAttempts:  []durableattempt.DelegateAttempt{attempt},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !after.Equal(want) || len(before.ManagedPaths()) != 2 || len(before.ManagedAggregates()) != 2 {
		t.Fatal("projection retirement changed facts outside the selection")
	}
}

func TestSnapshotWithoutManagedProjectionsRefusesWholeBatchOnAbsentSubject(t *testing.T) {
	retained := testManagedPath(t, "keep", ".agents/skills/keep")
	missing := testManagedPath(t, "other", ".agents/skills/other")
	before, err := NewSnapshot(SnapshotInput{ManagedPaths: []ManagedPathState{retained}})
	if err != nil {
		t.Fatal(err)
	}

	after, err := before.WithoutManagedProjections([]topology.SubjectID{retained.Subject(), missing.Subject()})
	if err == nil || !after.Equal(EmptySnapshot()) || len(before.ManagedPaths()) != 1 {
		t.Fatalf("stale selection returned partial state: err = %v", err)
	}
}
