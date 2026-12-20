package preparation

import "slices"

// Equal compares executable work, excluding the planner's explanation and selection inputs.
func (a ManagedPathEffect) Equal(b ManagedPathEffect) bool {
	if a.Kind() != b.Kind() || a.RetiresAbsentPrevious() != b.RetiresAbsentPrevious() ||
		a.Subject() != b.Subject() || !slices.Equal(a.ConsumerTargets(), b.ConsumerTargets()) ||
		a.Scope() != b.Scope() || a.Destination() != b.Destination() || a.DesiredHash() != b.DesiredHash() || a.LiveHash() != b.LiveHash() ||
		a.PreviousLiveHash() != b.PreviousLiveHash() || !a.PreviousMembers().Equal(b.PreviousMembers()) || !a.DesiredMembers().Equal(b.DesiredMembers()) ||
		a.ContentKind() != b.ContentKind() || a.PermissionPolicy() != b.PermissionPolicy() ||
		a.DesiredFileMode() != b.DesiredFileMode() || a.LiveFileMode() != b.LiveFileMode() {
		return false
	}
	as, aScript := a.Script()
	bs, bScript := b.Script()
	if aScript != bScript || aScript && (as.WithdrawalOnly != bs.WithdrawalOnly ||
		!slices.Equal(as.Prepared, bs.Prepared) || !slices.Equal(as.Legacy, bs.Legacy) ||
		!slices.Equal(as.Hosts, bs.Hosts) || !slices.Equal(as.PreviousHosts, bs.PreviousHosts)) {
		return false
	}
	ap, recorded := a.PreviousState()
	bp, otherRecorded := b.PreviousState()
	return recorded == otherRecorded && (!recorded || ap.Equal(bp))
}
