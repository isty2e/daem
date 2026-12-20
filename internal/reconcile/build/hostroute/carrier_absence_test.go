package hostroute

import (
	"path/filepath"
	"strings"
	"testing"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	observeclaudeplugin "github.com/isty2e/daem/internal/assurance/observe/claudeplugin"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/realization"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	"github.com/isty2e/daem/internal/target"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

func TestBuildCarrierAbsenceActionsSeparatesCandidateAuthorityFromOccupancy(t *testing.T) {
	previous, relation := statusClaudePluginExtensionLockfileWithScope(
		t,
		"context7",
		"context7@market",
		target.ScopeGlobal,
	)
	current := retainedCarrierFixtureFor(t, previous)
	foreign := retainedCarrierFixtureFor(t, previous)
	observations := exactCarrierAbsenceBatch(t, previous, relation)

	actions, err := BuildCarrierAbsenceActions(CarrierAbsenceInput{
		Intents:         carrierIntentsFromTestLock(t, lock.File{Version: lock.CurrentVersion}),
		SelectedTargets: statusClaudeSelection(t, "claude-code"),
		Observations:    observations,
		CurrentOwner:    current.claim.Owner(),
		AllClaims:       []durablecarrier.ManagedCarrierClaim{foreign.claim, current.claim},
	})
	if err != nil {
		t.Fatalf("BuildCarrierAbsenceActions: %v", err)
	}
	if len(actions) != 1 {
		t.Fatalf("actions = %#v, want only the current authority candidate", actions)
	}
	action := actions[0]
	if action.Claim().Owner().StatefileKey() != current.claim.Owner().StatefileKey() ||
		action.Decision() != carrierabsence.DecisionBlockShared ||
		len(action.RemainingDaemKnownConsumers()) != 1 {
		t.Fatalf("action = %#v, want current candidate blocked by foreign occupancy", action)
	}
}

func actionsWithoutAdmission(t *testing.T, input CarrierAbsenceInput, wantRoute bool) ([]carrierabsence.Action, error) {
	t.Helper()
	candidates, err := input.candidates()
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || needsRemovalRoute(candidates[0]) != wantRoute {
		t.Fatalf("want route request=%t for one candidate, got %+v", wantRoute, candidates)
	}
	return candidates.actions()
}

func TestBuildCarrierAbsenceActionsClassifiesDesiredStateBeforeObservationOrRoute(t *testing.T) {
	previous, _ := statusClaudePluginExtensionLockfile(t, "context7", "context7@market")
	fixture := retainedCarrierFixtureFor(t, previous)
	scopeMoved, _ := statusClaudePluginExtensionLockfileWithScope(t, "context7", "context7@market", target.ScopeGlobal)
	tests := []struct {
		name   string
		locked lock.File
		want   carrierabsence.Decision
	}{
		{name: "retained", locked: previous, want: carrierabsence.DecisionRetain},
		{name: "scope transition", locked: scopeMoved, want: carrierabsence.DecisionBlockTransition},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actions, err := actionsWithoutAdmission(t, CarrierAbsenceInput{
				Intents:         carrierIntentsFromTestLock(t, test.locked),
				SelectedTargets: statusClaudeSelection(t, "claude-code"),
				CurrentOwner:    fixture.claim.Owner(),
				AllClaims:       []durablecarrier.ManagedCarrierClaim{fixture.claim},
			}, false)
			if err != nil {
				t.Fatalf("BuildCarrierAbsenceActions: %v", err)
			}
			if len(actions) != 1 || actions[0].Decision() != test.want {
				t.Fatalf("actions = %#v, want %q", actions, test.want)
			}
			if _, present := actions[0].Observation(); present {
				t.Fatalf("%q action consumed absence observation", test.want)
			}
		})
	}
}

func TestBuildCarrierAbsenceActionsRetiresFreshExactAbsenceWithoutRoute(t *testing.T) {
	previous, relation := statusClaudePluginExtensionLockfile(t, "context7", "context7@market")
	fixture := retainedCarrierFixtureFor(t, previous)
	inventory := mustStatusClaudePluginInventory(t, observeclaudeplugin.InventorySpec{
		Availability: observerelation.InventorySupported,
		Freshness:    observerelation.EvidenceFresh,
	})
	observations := mustStatusClaudeObservationBatch(
		t,
		previous.Locked.Subjects()[0].SubjectID(),
		relation,
		inventory,
	)
	actions, err := actionsWithoutAdmission(t, CarrierAbsenceInput{
		Intents:         carrierIntentsFromTestLock(t, lock.File{Version: lock.CurrentVersion}),
		SelectedTargets: statusClaudeSelection(t, "claude-code"),
		Observations:    observations,
		CurrentOwner:    fixture.claim.Owner(),
		AllClaims:       []durablecarrier.ManagedCarrierClaim{fixture.claim},
	}, false)
	if err != nil {
		t.Fatalf("BuildCarrierAbsenceActions: %v", err)
	}
	if len(actions) != 1 ||
		actions[0].Decision() != carrierabsence.DecisionRetireAlreadyAbsent ||
		!actions[0].StateOnly() ||
		!actions[0].RetiresClaim() {
		t.Fatalf("actions = %#v, want state-only retirement", actions)
	}
}

func TestBuildCarrierAbsenceActionsSettlesPendingRemovalWithoutRouteRetry(t *testing.T) {
	previous, relation := statusClaudePluginExtensionLockfile(t, "context7", "context7@market")
	fixture := retainedCarrierFixtureFor(t, previous)
	pending := pendingCarrierRemovalFor(t, fixture.claim)
	inventory := mustStatusClaudePluginInventory(t, observeclaudeplugin.InventorySpec{
		Availability: observerelation.InventorySupported,
		Freshness:    observerelation.EvidenceFresh,
	})
	observations := mustStatusClaudeObservationBatch(
		t,
		previous.Locked.Subjects()[0].SubjectID(),
		relation,
		inventory,
	)
	actions, err := actionsWithoutAdmission(t, CarrierAbsenceInput{
		Intents:         carrierIntentsFromTestLock(t, lock.File{Version: lock.CurrentVersion}),
		SelectedTargets: statusClaudeSelection(t, "claude-code"),
		Observations:    observations,
		CurrentOwner:    fixture.claim.Owner(),
		AllClaims:       []durablecarrier.ManagedCarrierClaim{fixture.claim},
		PendingRemovals: []durablecarrier.PendingCarrierRemoval{pending},
	}, false)
	if err != nil {
		t.Fatalf("BuildCarrierAbsenceActions: %v", err)
	}
	if len(actions) != 1 ||
		actions[0].Decision() != carrierabsence.DecisionVerifyPendingRemoval ||
		!actions[0].VerifiesPendingRemoval() ||
		actions[0].StateOnly() {
		t.Fatalf("actions = %#v, want pending-removal verification", actions)
	}
}

func TestBuildCarrierAbsenceActionsBlocksRetainedPendingRemoval(t *testing.T) {
	previous, _ := statusClaudePluginExtensionLockfile(t, "context7", "context7@market")
	fixture := retainedCarrierFixtureFor(t, previous)
	actions, err := BuildCarrierAbsenceActions(CarrierAbsenceInput{
		Intents:         carrierIntentsFromTestLock(t, previous),
		SelectedTargets: statusClaudeSelection(t, "claude-code"),
		CurrentOwner:    fixture.claim.Owner(),
		AllClaims:       []durablecarrier.ManagedCarrierClaim{fixture.claim},
		PendingRemovals: []durablecarrier.PendingCarrierRemoval{
			pendingCarrierRemovalFor(t, fixture.claim),
		},
	})
	if err != nil {
		t.Fatalf("BuildCarrierAbsenceActions: %v", err)
	}
	if len(actions) != 1 ||
		actions[0].Decision() != carrierabsence.DecisionBlockPending ||
		!actions[0].BlocksOrdinaryApply() {
		t.Fatalf("actions = %#v, want retained-pending block", actions)
	}
}

func TestBuildCarrierAbsenceActionsRejectsInvalidPendingRemovalSet(t *testing.T) {
	previous, _ := statusClaudePluginExtensionLockfile(t, "context7", "context7@market")
	fixture := retainedCarrierFixtureFor(t, previous)
	other := retainedCarrierFixtureFor(t, previous)
	pending := pendingCarrierRemovalFor(t, fixture.claim)
	for _, test := range []struct {
		name         string
		currentOwner stateauthority.Authority
		claims       []durablecarrier.ManagedCarrierClaim
		pending      []durablecarrier.PendingCarrierRemoval
		want         string
	}{
		{
			name:         "orphan",
			currentOwner: fixture.claim.Owner(),
			pending:      []durablecarrier.PendingCarrierRemoval{pending},
			want:         "no exact active claim",
		},
		{
			name:         "foreign owner",
			currentOwner: other.claim.Owner(),
			claims:       []durablecarrier.ManagedCarrierClaim{fixture.claim, other.claim},
			pending:      []durablecarrier.PendingCarrierRemoval{pending},
			want:         "foreign state authority",
		},
		{
			name:         "duplicate",
			currentOwner: fixture.claim.Owner(),
			claims:       []durablecarrier.ManagedCarrierClaim{fixture.claim},
			pending:      []durablecarrier.PendingCarrierRemoval{pending, pending},
			want:         "duplicates one owner relation",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := BuildCarrierAbsenceActions(CarrierAbsenceInput{
				Intents:         carrierIntentsFromTestLock(t, lock.File{Version: lock.CurrentVersion}),
				SelectedTargets: statusClaudeSelection(t, "claude-code"),
				CurrentOwner:    test.currentOwner,
				AllClaims:       test.claims,
				PendingRemovals: test.pending,
			})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestBuildCarrierAbsenceActionsDefaultsToHonestRouteBlock(t *testing.T) {
	previous, relation := statusClaudePluginExtensionLockfile(t, "context7", "context7@market")
	fixture := retainedCarrierFixtureFor(t, previous)
	actions, err := actionsWithoutAdmission(t, CarrierAbsenceInput{
		Intents:         carrierIntentsFromTestLock(t, lock.File{Version: lock.CurrentVersion}),
		SelectedTargets: statusClaudeSelection(t, "claude-code"),
		Observations:    exactCarrierAbsenceBatch(t, previous, relation),
		CurrentOwner:    fixture.claim.Owner(),
		AllClaims:       []durablecarrier.ManagedCarrierClaim{fixture.claim},
	}, true)
	if err != nil {
		t.Fatalf("BuildCarrierAbsenceActions: %v", err)
	}
	if len(actions) != 1 || actions[0].Decision() != carrierabsence.DecisionBlockRoute {
		t.Fatalf("actions = %#v, want route block", actions)
	}
}

func TestBuildCarrierAbsenceActionsValidatesAllClaimsBeforeFiltering(t *testing.T) {
	previous, _ := statusClaudePluginExtensionLockfile(t, "context7", "context7@market")
	fixture := retainedCarrierFixtureFor(t, previous)
	_, err := BuildCarrierAbsenceActions(CarrierAbsenceInput{
		Intents:         carrierIntentsFromTestLock(t, lock.File{Version: lock.CurrentVersion}),
		SelectedTargets: statusClaudeSelection(t, "codex"),
		CurrentOwner:    fixture.claim.Owner(),
		AllClaims:       []durablecarrier.ManagedCarrierClaim{{}},
	})
	if err == nil || !strings.Contains(err.Error(), "carrier absence claim[0]") {
		t.Fatalf("error = %v, want invalid claim rejection", err)
	}
}

type retainedCarrierFixture struct {
	claim durablecarrier.ManagedCarrierClaim
}

func retainedCarrierFixtureFor(t *testing.T, locked lock.File) retainedCarrierFixture {
	t.Helper()
	contract := locked.Locked.Subjects()[0]
	realizationSpec, ok := contract.Realization()
	if !ok {
		t.Fatal("carrier fixture has no realization")
	}
	relation, ok := realizationSpec.DelegatedRelation()
	if !ok {
		t.Fatal("carrier fixture has no delegated relation")
	}
	carrierKey, admitted, err := lock.DelegatedRelationCarrierKey(contract)
	if err != nil || !admitted {
		t.Fatalf("DelegatedRelationCarrierKey = (%#v, %t, %v)", carrierKey, admitted, err)
	}
	carrier, err := extensiontopology.NewCarrier(carrierKey)
	if err != nil {
		t.Fatalf("NewCarrier: %v", err)
	}
	identity, err := durablecarrier.NewManagedCarrierIdentity(
		carrier,
		contract.SubjectID(),
		relation.ExpectedRelation(),
	)
	if err != nil {
		t.Fatalf("NewManagedCarrierIdentity: %v", err)
	}
	root := t.TempDir()
	owner, err := stateauthority.New(pathtest.Exact(
		filepath.Join(root, ".daem", "state.json"),
	),

		filepath.Join(root, "daem.toml"))
	if err != nil {
		t.Fatalf("stateauthority.New: %v", err)
	}
	request, err := lock.DelegatedOperationRequest(contract, lock.OperationInstall)
	if err != nil {
		t.Fatalf("DelegatedOperationRequest: %v", err)
	}
	claim, err := durablecarrier.NewManagedCarrierClaim(
		owner,
		identity,
		request,
		durablecarrier.ClaimProvenanceInstalledObserved,
	)
	if err != nil {
		t.Fatalf("NewManagedCarrierClaim: %v", err)
	}
	return retainedCarrierFixture{claim: claim}
}

func exactCarrierAbsenceBatch(
	t *testing.T,
	previous lock.File,
	relation realization.DelegatedRelation,
) observerelation.Batch {
	t.Helper()
	expected := relation.ExpectedRelation()
	hostScope := observeclaudeplugin.HostScopeProject
	if relation.Scope() == target.ScopeGlobal {
		hostScope = observeclaudeplugin.HostScopeUser
	}
	row := mustStatusManagedRowWithHostScope(
		t,
		string(expected.SubjectKey()),
		string(expected.ManagedInstanceKey()),
		hostScope,
	)
	inventory := mustStatusClaudePluginInventory(t, observeclaudeplugin.InventorySpec{
		Availability: observerelation.InventorySupported,
		Freshness:    observerelation.EvidenceFresh,
		Rows:         []observeclaudeplugin.Row{row},
	})
	return mustStatusClaudeObservationBatch(
		t,
		previous.Locked.Subjects()[0].SubjectID(),
		relation,
		inventory,
	)
}

func pendingCarrierRemovalFor(
	t *testing.T,
	claim durablecarrier.ManagedCarrierClaim,
) durablecarrier.PendingCarrierRemoval {
	t.Helper()
	route, err := ResolveCurrentCarrierRemovalRoute(claim)
	if err != nil || route.Status() != carrierabsence.RouteAdmitted {
		t.Fatalf("pending removal needs an admitted route: %v, %v", route.Status(), err)
	}
	baselines, err := durablecarrier.NewEffectBaselineSet(nil)
	if err != nil {
		t.Fatalf("NewEffectBaselineSet: %v", err)
	}
	pending, err := durablecarrier.NewPendingCarrierRemoval(
		claim,
		route.Request(),
		route.Operation().EffectPostconditions(),
		baselines,
	)
	if err != nil {
		t.Fatalf("NewPendingCarrierRemoval: %v", err)
	}
	return pending
}
