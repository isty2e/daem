package control

import (
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
)

// ReturnChecks only concern a proposed host deletion. A stale recipe
// rules out deletion even if another possible supplier was unavailable.
type ReturnChecks map[topology.SubjectID]reconcile.ActionReason

type Membership uint8

const (
	Unavailable Membership = iota
	Absent
	Stale
)

func (checks ReturnChecks) Observe(subject topology.SubjectID, membership Membership) {
	switch membership {
	case Stale:
		checks[subject] = reconcile.ReasonStaleLock
	case Absent:
		// This source cannot clear another source's finding.
	default:
		if checks[subject] == "" {
			checks[subject] = reconcile.ReasonMissingLiveObservation
		}
	}
}
