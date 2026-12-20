package extension

// IsPiGitCommitPinChangeTo admits a ref-only change, not a repository alias or
// target/scope change, even when native Pi would reuse the same checkout.
func (carrier Carrier) IsPiGitCommitPinChangeTo(next Carrier) bool {
	return carrier.key.Target() == next.key.Target() && carrier.key.Scope() == next.key.Scope() &&
		carrier.checkout.ChangesPinTo(next.checkout)
}

// PiGitIdentity is a ref-independent conflict key, not exact relation authority.
func (carrier Carrier) PiGitIdentity() (string, bool) {
	return carrier.checkout.Repository()
}
