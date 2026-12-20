package setting

import (
	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func relocatingAggregateSubjects(
	desired []aggregate.SubjectContribution,
	previous []durable.ManagedAggregateState,
) map[topology.SubjectID]struct{} {
	installed := make(map[topology.SubjectID]aggregate.ProjectionAddress, len(previous))
	for _, state := range previous {
		installed[state.Subject()] = state.Contribution().Address()
	}
	kept := make(map[topology.SubjectID]struct{})
	newPlacements := make(map[aggregateDeclarationKey]struct{})
	relocating := make(map[topology.SubjectID]struct{})
	for _, item := range desired {
		subject := item.SubjectID()
		if prior, present := installed[subject]; present {
			if prior == item.Contribution().Address() {
				kept[subject] = struct{}{}
				continue
			}
			relocating[subject] = struct{}{}
		}
		if declaration, ok := ordinaryAggregateDeclaration(subject); ok {
			newPlacements[declaration] = struct{}{}
		}
	}
	for subject := range installed {
		if _, retained := kept[subject]; retained {
			continue
		}
		if declaration, ok := ordinaryAggregateDeclaration(subject); ok {
			if _, relocated := newPlacements[declaration]; relocated {
				relocating[subject] = struct{}{}
			}
		}
	}
	return relocating
}

type aggregateDeclarationKey struct {
	name string
	mcp  bool
}

func ordinaryAggregateDeclaration(subject topology.SubjectID) (aggregateDeclarationKey, bool) {
	if name, ok := topologymcp.ServerID(subject); ok {
		return aggregateDeclarationKey{name: name, mcp: true}, true
	}
	if id, ok := topologyprojection.EntityID(subject); ok {
		return aggregateDeclarationKey{name: id.String()}, true
	}
	return aggregateDeclarationKey{}, false
}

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

func piMCPCompositionFailures(groups map[aggregate.ProjectionAddress]*Group) map[aggregate.DocumentAddress]string {
	legacy := make(map[aggregate.DocumentAddress]aggregate.CodecContractID)
	blocked := make(map[aggregate.DocumentAddress]string)
	for address, group := range groups {
		for _, state := range group.Previous {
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
		if _, ok := legacy[doc]; !ok || blocked[doc] != "" || group.Contract.CodecContractID() != aggregate.MCPCodecPiStdio {
			continue
		}
		if len(group.Previous) == 1 && len(group.Desired) == 1 {
			prior, next := group.Previous[0].Contribution(), group.Desired[0].Contribution()
			if prior.Equal(next) || aggregate.IsPiMCPUpgrade(prior.Contract(), next.Contract()) {
				continue
			}
		}
		blocked[doc] = "finish upgrading or retiring the existing Pi MCP entries first; keep retained commands unchanged, then relock and apply other changes separately"
	}
	return blocked
}
