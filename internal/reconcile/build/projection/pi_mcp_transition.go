package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
)

// PiMCPRetentions selects the physical read and capture contract. An upgrade
// normally uses the new format. A retiring legacy sibling requires one removal
// plan in the recorded format, even when that sibling is already absent.
func PiMCPRetentions(desired []aggregate.SubjectContribution, states []durable.ManagedAggregateState, selected reconcile.SelectedProjections) map[aggregate.ProjectionAddress]aggregate.ProjectionContract {
	requested := make(map[aggregate.ProjectionAddress]aggregate.ProjectionContract)
	for _, item := range desired {
		if item.Contribution().CodecContractID() == aggregate.MCPCodecPiStdio && selected.Includes(item.SubjectID()) {
			requested[item.Contribution().Address()] = item.Contribution().Contract()
		}
	}
	retiring := make(map[aggregate.DocumentCodecKey]bool)
	retained := make(map[aggregate.ProjectionAddress]aggregate.ProjectionContract)
	for _, state := range states {
		prior := state.Contribution().Contract()
		if !selected.Includes(state.Subject()) || !prior.CodecContractID().IsLegacyPiMCP() {
			continue
		}
		if next, ok := requested[prior.Address()]; ok && aggregate.IsPiMCPUpgrade(prior, next) {
			retained[prior.Address()] = prior
		} else {
			retiring[prior.DocumentCodecKey()] = true
		}
	}
	for key, prior := range retained {
		if !retiring[prior.DocumentCodecKey()] {
			delete(retained, key)
		}
	}
	return retained
}

func piMCPCompositionFailures(groups map[aggregate.ProjectionAddress]*aggregateGroupInput) map[aggregate.DocumentAddress]string {
	legacy := make(map[aggregate.DocumentAddress]aggregate.CodecContractID)
	blocked := make(map[aggregate.DocumentAddress]string)
	for address, group := range groups {
		for _, state := range group.previous {
			codec := state.Contribution().CodecContractID()
			if !codec.IsLegacyPiMCP() {
				continue
			}
			if prior, ok := legacy[address.Document()]; ok && prior != codec {
				blocked[address.Document()] = "this Pi MCP document contains two different legacy formats; resolve each installation separately"
			}
			legacy[address.Document()] = codec
		}
	}
	for address, group := range groups {
		doc := address.Document()
		if _, ok := legacy[doc]; !ok || blocked[doc] != "" || group.contract.CodecContractID() != aggregate.MCPCodecPiStdio {
			continue
		}
		if len(group.previous) == 1 && len(group.desired) == 1 {
			prior, next := group.previous[0].Contribution(), group.desired[0].Contribution()
			if prior.Equal(next) || aggregate.IsPiMCPUpgrade(prior.Contract(), next.Contract()) {
				continue
			}
		}
		blocked[doc] = "finish upgrading or retiring the existing Pi MCP entries first; keep retained commands unchanged, then relock and apply other changes separately"
	}
	return blocked
}

func hasPiMCPUpgrade(projection aggregateProjectionDecision) bool {
	return len(projection.previous) == 1 && projection.desired != nil &&
		aggregate.IsPiMCPUpgrade(projection.previous[0].Contribution().Contract(), projection.desired.Contract())
}

func checkPiMCPUpgrade(
	projection aggregateProjectionDecision, document aggregate.Document, codecs aggregate.CodecCatalog,
) (reconcile.ActionReason, string, error) {
	previous := projection.previous[0]
	desired := projection.desired.Contributions()
	if len(desired) != 1 || desired[0].SubjectID() != previous.Subject() {
		return "", "", fmt.Errorf("Pi MCP upgrade must retain the managed subject")
	}
	prior, next := previous.Contribution(), desired[0].Contribution()
	other := prior.Contract()
	recorded := projection.contract.Equal(other)
	if recorded {
		other = next.Contract()
	}
	codec, ok := codecs.Lookup(other.CodecContractID())
	if !ok {
		return "", "", fmt.Errorf("Pi MCP codec %q is not admitted", other.CodecContractID())
	}
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{other})
	if err != nil {
		return "", "", err
	}
	view, failure := codec.Read(document, selection)
	if failure != nil {
		return reconcile.ReasonDriftedOutput, "cannot verify this entry in both Pi MCP formats; restore its previous value: " + failure.Error(), nil
	}
	old, current := view.States()[0], projection.before
	if recorded {
		old, current = current, old
	}
	if !old.Present() || old.CanonicalProjection() != prior.CanonicalContribution() {
		return reconcile.ReasonDriftedOutput, "existing Pi MCP entry differs from the prior management record; restore the previously managed entry before upgrading", nil
	}
	if !current.Present() || current.DeclaredProjection() != next.CanonicalContribution() {
		return reconcile.ReasonInvalidDesiredState, "keep the previous Pi MCP command, args and environment references; update them separately after the management upgrade", nil
	}
	return "", "", nil
}
