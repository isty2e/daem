package profile

import (
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/target"
	topologyhook "github.com/isty2e/daem/internal/topology/hook"
)

// PossibleHookInputs inverts complete placement suffixes before shell interpretation.
// A suffix can occur in a larger word and is never proof of a substitution.
func PossibleHookInputs(command string, scope target.Scope) []realization.HookAssetAddress {
	placement, err := RecordedHookAssetPlacement(scope, nil)
	if err != nil {
		return nil
	}
	prefix := "/" + placement.Root().RelativePath() + "/"
	var result []realization.HookAssetAddress
	for {
		_, tail, found := strings.Cut(command, prefix)
		if !found {
			break
		}
		command = tail
		name, rest, ok := strings.Cut(tail, "/")
		if !ok {
			break
		}
		digest, last, ok := strings.Cut(rest, "/")
		if !ok || !strings.HasPrefix(last, hookAssetFileName) {
			continue
		}
		id, err := entity.New(entity.KindHookAsset, name)
		if err != nil {
			continue
		}
		dest, err := output.Parse(placement.Root().String() + "/" + name + "/" + digest + "/" + hookAssetFileName)
		if err != nil {
			continue
		}
		if _, err = placement.ContentHash(name, dest); err != nil {
			continue
		}
		subject, err := topologyhook.AssetSubjectID(id, scope)
		if err == nil {
			result = append(result, realization.HookAssetAddress{Subject: subject, Destination: dest})
		}
	}
	slices.SortFunc(result, realization.CompareHookAssetAddress)
	return slices.Compact(result)
}
