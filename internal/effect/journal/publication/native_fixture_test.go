package publication

import (
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	"github.com/isty2e/daem/internal/output/ownership"
)

func nativeFixtureClaims(t *testing.T, owner stateauthority.Authority, namespace journalnamespace.DocumentNamespace, snapshot durable.Snapshot) []ownership.Claim {
	t.Helper()
	exact, known := namespace.Observation().Exact()
	if !known {
		t.Fatal("claim fixture requires its actual exact namespace")
	}
	index, err := journaldocument.IndexSnapshot(t.Context(), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	footprints, err := index.Footprints(t.Context(), namespace.Addresses())
	if err != nil {
		t.Fatal(err)
	}
	var claims []ownership.Claim
	for footprint := range footprints {
		claims = append(claims, documentActiveClaim(t, documentClaimFixture{owner: owner, exact: exact}, footprint))
	}
	return claims
}
