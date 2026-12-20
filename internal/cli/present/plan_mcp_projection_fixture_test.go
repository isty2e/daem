package clipresent

import (
	"testing"

	"github.com/isty2e/daem/test/testkit/aggregatefixture"

	"github.com/isty2e/daem/test/ownershiptest"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/codec"
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lock/snapshottest"
	"github.com/isty2e/daem/internal/reconcile"
	reconcileprojection "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/target"
)

func mcpProjectionPlan(t *testing.T) reconcile.Result {
	t.Helper()
	canonical, err := mcpcodec.CanonicalClaudeProjectMCPServerEntry(
		mcpcodec.ClaudeProjectMCPServerProjection{
			ServerID:        "context7",
			Command:         "npx",
			AdapterContract: aggregate.ClaudeProjectMCPStdioAdapterV1,
		},
	)
	if err != nil {
		t.Fatalf("CanonicalClaudeProjectMCPServerEntry returned error: %v", err)
	}
	contract := snapshottest.MCPProjection(t, snapshottest.MCPProjectionInput{
		PlacementID:         aggregate.MCPPlacementClaudeProject,
		ServerID:            "context7",
		LauncherCommand:     "npx",
		CanonicalProjection: string(canonical),
	})
	contribution, present, err := contract.ManagedAggregateContribution()
	if err != nil || !present {
		t.Fatalf("ManagedAggregateContribution = %#v, %t, %v", contribution, present, err)
	}
	projectionContract := contribution.Contribution().Contract()
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{projectionContract})
	if err != nil {
		t.Fatal(err)
	}
	codec, present := aggregatecodec.Catalog().Lookup(selection.CodecContractID())
	if !present {
		t.Fatalf("codec %q is not admitted", selection.CodecContractID())
	}
	before := aggregate.AbsentDocument()
	snapshot, failure := codec.Read(before, selection)
	if failure != nil {
		t.Fatal(failure)
	}
	evidence, err := observe.NewAggregateEvidence(before, snapshot, 0)
	if err != nil {
		t.Fatal(err)
	}
	selectedTargets, err := reconcile.NewSelectedTargets([]target.Target{target.TargetClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	decisions, err := (aggregatefixture.Plan{
		DocumentBinding: reconcileprojection.DocumentBinding{
			Locked:          snapshottest.Section(t, contract),
			Expected:        []lock.LockedSubjectContract{contract},
			Desired:         []aggregate.SubjectContribution{contribution},
			Settings:        ownershiptest.Unclaimed(evidence),
			SelectedTargets: selectedTargets,
			Codecs:          aggregatecodec.Catalog(),
		},
		Evidence: []observe.AggregateEvidence{evidence},
	}).Assess()
	if err != nil {
		t.Fatalf("assess document: %v", err)
	}
	return mustReconciliationPlan(t, nil, decisions)
}

func mcpProjectionRemovalPlan(t *testing.T, detail string) reconcile.Result {
	t.Helper()
	create := mcpProjectionPlan(t).Aggregates()[0]
	contract := create.Contracts()[0]
	desired, ok := create.Projections()[0].Desired()
	if !ok {
		t.Fatal("missing MCP contribution in create plan")
	}
	previous := desired.Contributions()[0].Contribution()

	removal, err := reconcile.NewAggregateDecision(reconcile.AggregateDecisionInput{
		Kind: reconcile.AggregateRemove, Reason: reconcile.ReasonRemovedFromManifest,
		DocumentAddress: contract.Address().Document(), CodecContractID: contract.CodecContractID(),
		Projections: []reconcile.AggregateProjectionDecisionInput{{
			Kind: reconcile.AggregateRemove, Reason: reconcile.ReasonRemovedFromManifest, Contract: contract,
			Subjects: []reconcile.AggregateSubjectDecisionInput{{
				Subject: create.Subjects()[0], Contract: contract, Previous: &previous,
				Kind: reconcile.AggregateRemove, Reason: reconcile.ReasonRemovedFromManifest,
				MutatesHost: true, Detail: detail,
			}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return mustReconciliationPlan(t, nil, []reconcile.AggregateDecision{removal})
}
