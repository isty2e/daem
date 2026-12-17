package realization

import (
	"strings"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/topology"
)

// HookAssetAddress identifies one script installation within a state owner.
// The subject includes scope; the destination distinguishes versions.
type HookAssetAddress struct {
	Subject     topology.SubjectID
	Destination output.Destination
}

func CompareHookAssetAddress(a, b HookAssetAddress) int {
	if order := topology.CompareSubjectID(a.Subject, b.Subject); order != 0 {
		return order
	}
	return strings.Compare(a.Destination.String(), b.Destination.String())
}
