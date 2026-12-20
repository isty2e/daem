package extension

import "strings"

// GitCheckout separates the repository a host can touch from the exact
// locator and commit needed to authorize a pin change.
type GitCheckout struct {
	repository string
	locator    string
	commit     string
}

func ParseGitCheckout(spelling string) GitCheckout {
	source, ok := ParseGitSource(spelling)
	if !ok {
		return GitCheckout{}
	}
	checkout := GitCheckout{repository: source.Identity()}
	if source.CredentialFree() && fullCommitPin(source.ref) {
		if locator, exact := strings.CutSuffix(spelling, source.ref); exact {
			checkout.locator, checkout.commit = locator, source.ref
		}
	}
	return checkout
}

func (checkout GitCheckout) Repository() (string, bool) {
	return checkout.repository, checkout.repository != ""
}

// ChangesPinTo requires two full pins and the same exact locator. Aliased
// repositories can conflict without allowing a change of transport or address.
func (checkout GitCheckout) ChangesPinTo(next GitCheckout) bool {
	return checkout.commit != "" && next.commit != "" && checkout.commit != next.commit &&
		checkout.locator == next.locator
}

func fullCommitPin(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, character := range value {
		if !(character >= '0' && character <= '9' || character >= 'a' && character <= 'f') {
			return false
		}
	}
	return true
}
