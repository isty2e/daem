package artifact

import "crypto/sha256"

// MemberDigests is a bounded, diagnostic-only projection of shipped file
// contents. Adding evidence never affects the release or installation digest.
// A missing group or exhausted budget is not evidence that a file is absent.
type MemberDigests struct {
	remaining int
	groups    map[string]map[string][sha256.Size]byte
}

func NewMemberDigests(limit int) *MemberDigests {
	return &MemberDigests{remaining: limit, groups: make(map[string]map[string][sha256.Size]byte)}
}

type MemberDigestCapture struct {
	owner   *MemberDigests
	group   string
	members TreeMembers
}

func (d *MemberDigests) Capture(group string, members TreeMembers) MemberDigestCapture {
	if d == nil || d.remaining <= 0 {
		return MemberDigestCapture{}
	}
	d.groups[group] = make(map[string][sha256.Size]byte)
	return MemberDigestCapture{d, group, members}
}

func (d *MemberDigests) Files(group string) (map[string][sha256.Size]byte, bool) {
	if d == nil {
		return nil, false
	}
	m := d.groups[group]
	return m, m != nil
}

func (c MemberDigestCapture) retain(name string) bool {
	if c.owner == nil || c.members.Known() && !c.members.Includes(name) {
		return false
	}
	d := c.owner
	if d.groups[c.group] == nil {
		return false
	}
	if n := len(name) + sha256.Size; n <= d.remaining {
		d.remaining -= n
		return true
	}
	delete(d.groups, c.group)
	return false
}
