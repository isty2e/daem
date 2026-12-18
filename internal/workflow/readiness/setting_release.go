package readiness

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

func excludedSetting(policy desired.UnmanagedSet, state durable.ManagedAggregateState) bool {
	value := state.Contribution()
	if name, ok := topologymcp.ServerID(state.Subject()); ok {
		id, err := entity.New(entity.KindMCPServer, name)
		return err == nil && policy.ExcludesResource(id, value.Scope(), value.Target())
	}
	if id, key, ok := topologyprojection.AgentConfigKeyIdentity(state.Subject()); ok {
		return policy.ExcludesKey(id, value.Scope(), value.Target(), key)
	}
	id, ok := topologyprojection.EntityID(state.Subject())
	return ok && id.Kind() == entity.KindHook && policy.ExcludesResource(id, value.Scope(), value.Target())
}

type settingReleaseSelection struct {
	members  []setting.ReleaseMember
	retiring []reconcile.PathRelease
	ordinary []aggregate.ProjectionAddress
}

func selectSettingReleases(ctx context.Context, input Input, before durable.Snapshot, targets reconcile.SelectedTargets, local bool) (settingReleaseSelection, error) {
	var selection settingReleaseSelection
	policy := input.Environment.Unmanaged()
	for _, state := range before.ManagedPaths() {
		subject := state.Subject()
		if !aggregate.IsAgentConfigDocumentSubject(subject) {
			continue
		}
		consumers := state.ConsumerTargets()
		if len(consumers) != 1 {
			return settingReleaseSelection{}, fmt.Errorf("dedicated configuration %q requires one recorded target", subject)
		}
		doc, err := aggregate.NewDocumentAddress(consumers[0], state.Scope(), state.Destination())
		if err != nil {
			return settingReleaseSelection{}, err
		}
		id, _ := topologyprojection.EntityID(subject)
		selected := input.SelectedProjections.Includes(subject) && targets.Contains(doc.Target()) && policy.ExcludesResource(id, doc.Scope(), doc.Target())
		selection.members = append(selection.members, setting.ReleaseMember{
			Subject: subject, Document: doc, Unit: output.WholePathFootprint(), Authority: setting.RecordedBinding, Selected: selected,
		})
		if selected {
			selection.retiring = append(selection.retiring, reconcile.NewPathRelease(state, nil))
		}
	}

	for _, state := range before.ManagedAggregates() {
		if err := ctx.Err(); err != nil {
			return settingReleaseSelection{}, err
		}
		subject := state.Subject()
		value := state.Contribution()
		doc := value.Address().Document()
		included := input.SelectedProjections.Includes(subject)
		member := setting.ReleaseMember{
			Subject: subject, Document: doc, Unit: value.Footprint(),
			Selected: included && targets.Contains(doc.Target()) && excludedSetting(policy, state),
		}
		if _, _, native := topologyprojection.AgentConfigKeyIdentity(subject); native {
			member.Authority = setting.RecordedBinding
		} else {
			if !local || included {
				selection.ordinary = append(selection.ordinary, value.Address())
			}
			member.Authority = setting.RecordOnly
			if doc.Scope() == target.ScopeGlobal {
				member.Authority = setting.RegisteredClaim
				_, mcp := topologymcp.ServerID(subject)
				member.KeepsBinding = mcp && configuration.RetainsMCPBinding(doc)
			}
		}
		selection.members = append(selection.members, member)
		if member.Selected {
			selection.retiring = append(selection.retiring, reconcile.NewSettingRelease(state))
		}
	}

	for _, row := range selection.retiring {
		if _, present := input.Lockfile.Locked.Subject(row.Subject()); present {
			return settingReleaseSelection{}, fmt.Errorf("excluded setting %q is still active in the lock; run daem lock", row.Subject())
		}
	}
	return selection, ctx.Err()
}

func (selection settingReleaseSelection) include(ctx context.Context, owner stateauthority.Authority, facts observe.SettingClaims, evidence observe.SettingRelease, plan *reconcileprojection.ManagedPathRelease) error {
	if len(selection.retiring) == 0 {
		return nil
	}
	control := setting.NewControl(owner, facts)
	documents, err := control.Release(ctx, evidence, selection.members)
	if err != nil {
		return err
	}
	if len(documents) != 0 {
		var claims []ownership.Claim
		if plan.Outputs != nil {
			claims = plan.Outputs.UnboundClaims()
		}
		release, err := ownership.NewOwnOutputRelease(owner, claims, documents)
		if err != nil {
			return err
		}
		plan.Outputs = &release
	}

	subjects := make([]topology.SubjectID, 0, len(selection.retiring))
	for _, row := range selection.retiring {
		subjects = append(subjects, row.Subject())
	}
	after, err := plan.After.WithoutManagedProjections(subjects)
	if err != nil {
		return err
	}
	plan.After = after
	plan.Retiring = append(plan.Retiring, selection.retiring...)
	return nil
}
