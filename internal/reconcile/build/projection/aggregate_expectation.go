package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/topology"
)

func (input AggregateInput) expectedAggregateSubjects(
	selection reconcile.SelectedTargets,
) (map[topology.SubjectID]aggregate.SubjectContribution, []setting.Withheld, error) {
	values, locked := input.Expected, input.Locked
	projections := input.SelectedProjections
	expected := make(map[topology.SubjectID]aggregate.SubjectContribution, len(values))
	blocked := make([]setting.Withheld, 0)
	for index, contract := range values {
		if !projections.Includes(contract.SubjectID()) || input.Settings.Incorporated(contract.SubjectID()) {
			continue
		}
		contribution, ok, err := aggregateContributionFromLocked(contract)
		if err != nil {
			return nil, nil, fmt.Errorf("expected aggregate[%d]: %w", index, err)
		}
		if !ok || !selection.Contains(contribution.Contribution().Target()) {
			continue
		}
		subject := contribution.SubjectID()
		if _, duplicate := expected[subject]; duplicate {
			return nil, nil, fmt.Errorf("duplicate expected aggregate subject %q", subject)
		}
		expected[subject] = contribution
		actual, present := locked.Subject(subject)
		switch {
		case !present:
			blocked = append(blocked, setting.Withheld{
				Item: contribution, Reason: reconcile.ReasonMissingLock,
				Detail: "expected aggregate contribution is absent from lock",
			})
		case !actual.Equal(contract):
			detail := "locked aggregate contribution does not match manifest lowering"
			prior, ok, err := actual.ManagedAggregateContribution()
			if err != nil {
				return nil, nil, err
			}
			if ok && aggregate.IsPiMCPUpgrade(prior.Contribution().Contract(), contribution.Contribution().Contract()) {
				detail = "run daem lock again even if the manifest is unchanged: Pi MCP now manages only the file entry; explicit packages stay declared"
			}
			blocked = append(blocked, setting.Withheld{
				Item: contribution, Reason: reconcile.ReasonStaleLock,
				Detail: detail,
			})
		}
	}
	for _, contract := range locked.Subjects() {
		if !projections.Includes(contract.SubjectID()) || input.Settings.Incorporated(contract.SubjectID()) {
			continue
		}
		contribution, ok, err := aggregateContributionFromLocked(contract)
		if err != nil {
			return nil, nil, err
		}
		if !ok || !selection.Contains(contribution.Contribution().Target()) {
			continue
		}
		if _, admitted := input.Codecs.Lookup(contribution.Contribution().CodecContractID()); !admitted {
			continue
		}
		if _, declared := expected[contract.SubjectID()]; !declared {
			blocked = append(blocked, setting.Withheld{
				Item: contribution, Reason: reconcile.ReasonUnexpectedLockSubject,
				Detail: "locked aggregate contribution is not declared by the manifest",
			})
		}
	}
	return expected, blocked, nil
}
