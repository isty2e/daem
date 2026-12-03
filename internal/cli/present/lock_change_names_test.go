package clipresent

import (
	"testing"

	lock "github.com/isty2e/daem/internal/realization/lock"
)

func TestFormatLockChangeReasonsKeepsLabelsInSuppliedOrder(t *testing.T) {
	t.Parallel()

	reasons := []lock.SubjectChange{
		lock.SubjectChangeEntityID, lock.SubjectChangeSourceID, lock.SubjectChangeResolvedRef,
		lock.SubjectChangeArtifactKind, lock.SubjectChangeContentHash, lock.SubjectChangeExactSupply,
		lock.SubjectChangeExactFileUse, lock.SubjectChangeRealization, lock.SubjectChangeDerivation,
		lock.SubjectChangeRepairRecipe, lock.SubjectChangeDelegatePlan, lock.SubjectChangeMCPEnvironmentSources,
		lock.SubjectChangeMCPProviderContribution, lock.SubjectChangeSkillSetMember, lock.SubjectChangeOwnership,
		lock.SubjectChangeOnAbsent, lock.SubjectChangeReplay, lock.SubjectChangeOperations, lock.SubjectChangeContract,
	}
	const want = "entity_id,source_id,resolved_ref,kind,content_hash,exact_supply," +
		"exact_file_use,realization,derivation,repair_recipe,delegate_plan,mcp_environment_sources," +
		"mcp_provider_contribution,skill_set_member,ownership,on_absent,replay,operations,locked_contract"
	if got := formatLockChangeReasons(reasons); got != want {
		t.Fatalf("change labels = %q, want %q", got, want)
	}
}
