package clipresent

import (
	"testing"

	"github.com/isty2e/daem/internal/target"
)

func TestCompactTargetTransitionKeepsOverlappingPlacementsDistinct(t *testing.T) {
	codex := lockChangeLocation{target.ScopeProject, target.TargetCodex}
	claude := lockChangeLocation{target.ScopeProject, target.TargetClaudeCode}
	group := lockChangeGroup{
		placementChanges: 1,
		before:           lockChangeSnapshot{locations: map[lockChangeLocation]int{codex: 2, claude: 1}},
		after:            lockChangeSnapshot{locations: map[lockChangeLocation]int{codex: 1}},
	}
	if _, compact := group.targetTransition(target.ScopeProject); compact {
		t.Fatal("coverage alone would hide one removed placement that also served a retained target")
	}

	group.before.locations[codex] = 1
	if change, compact := group.targetTransition(target.ScopeProject); !compact || change != "claude-code, codex -> codex" {
		t.Fatalf("unambiguous coverage change = %q, compact=%t", change, compact)
	}
}
