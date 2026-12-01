package durable

// HasRecordedCodexHome reports whether this snapshot needs an encoding that
// preserves the location of a Codex plugin claim or pending operation.
func (snapshot Snapshot) HasRecordedCodexHome() bool {
	if !snapshot.OrdinaryCodexHome().IsZero() {
		return true
	}
	for _, item := range snapshot.pendingCarrierInstalls {
		if !item.CodexHome().IsZero() {
			return true
		}
	}
	for _, item := range snapshot.pendingCarrierRemovals {
		if !item.Claim().CodexHome().IsZero() {
			return true
		}
	}
	for _, item := range snapshot.managedCarrierClaims {
		if !item.CodexHome().IsZero() {
			return true
		}
	}
	return false
}
