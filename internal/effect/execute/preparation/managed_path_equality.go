package preparation

import "slices"

func (effect ManagedPathEffect) Equal(other ManagedPathEffect) bool {
	a, b := effect.facts(), other.facts()
	if effect.Kind() != other.Kind() || effect.RetiresAbsentPrevious() != other.RetiresAbsentPrevious() ||
		a.subject != b.subject || !slices.Equal(a.consumerTargets, b.consumerTargets) ||
		a.scope != b.scope || a.destination != b.destination || a.desiredHash != b.desiredHash || a.liveHash != b.liveHash ||
		a.previousLiveHash != b.previousLiveHash || !a.previousMembers.Equal(b.previousMembers) || !a.desiredMembers.Equal(b.desiredMembers) ||
		a.contentKind != b.contentKind || a.permissionPolicy != b.permissionPolicy ||
		a.desiredFileMode != b.desiredFileMode || a.liveFileMode != b.liveFileMode {
		return false
	}
	if (a.script == nil) != (b.script == nil) {
		return false
	}
	if a.script != nil && (a.script.WithdrawalOnly != b.script.WithdrawalOnly ||
		!slices.Equal(a.script.Prepared, b.script.Prepared) || !slices.Equal(a.script.Legacy, b.script.Legacy) ||
		!slices.Equal(a.script.Hosts, b.script.Hosts) || !slices.Equal(a.script.PreviousHosts, b.script.PreviousHosts)) {
		return false
	}
	if a.previous == nil || b.previous == nil {
		return a.previous == nil && b.previous == nil
	}
	return a.previous.Equal(*b.previous)
}
