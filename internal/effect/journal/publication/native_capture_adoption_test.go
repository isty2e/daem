package publication

import (
	"fmt"
	"os"
	"reflect"
	"testing"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	aggregatecodec "github.com/isty2e/daem/internal/realization/aggregate/codec"
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/testkit/journalfixture"
)

func TestNativeCaptureWholeRecordCoversOnlyItsOwnExactKeyRetirement(t *testing.T) {
	for _, variant := range []string{"matched record", "no actor", "create", "replace", "previous whole", "foreign declaration", "other document", "uncorrelated destination", "uncorrelated hash", "uncorrelated mode"} {
		t.Run(variant, func(t *testing.T) {
			fixture := nativeJournalFixture(t)
			before := fixture.before
			pending, _ := captureProjectCompletionFacts(t, fixture.claims.owner, "unrelated")
			var err error
			before, err = before.WithPendingCarrierInstalls([]durablecarrier.PendingCarrierInstall{pending})
			if err != nil {
				t.Fatal(err)
			}
			row := before.ManagedAggregates()[0]
			owner, _, native := topologyprojection.AgentConfigKeyIdentity(row.Subject())
			if !native {
				t.Fatal("fixture has no real native key identity")
			}
			if variant == "foreign declaration" {
				owner, err = entity.New(entity.KindAgentConfig, "foreign")
				if err != nil {
					t.Fatal(err)
				}
			}
			document := row.Contribution().Contract().Address().Document()
			destination := document.AggregateRoot()
			other, err := output.Parse(destination.String() + "-other")
			if err != nil {
				t.Fatal(err)
			}
			if variant == "other document" {
				destination = other
			}
			subject, err := aggregate.AgentConfigDocumentSubject(owner, document.Target(), document.Scope())
			if err != nil {
				t.Fatal(err)
			}
			hash := artifact.HashFileContent([]byte(`{"model":true,"outside":1}`))
			whole, err := durable.NewManagedPathState(subject, []target.Target{document.Target()}, document.Scope(), destination, hash, realization.PathProjectionFile, realization.PathPermissionsExact, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := before.WithManagedPaths([]durable.ManagedPathState{whole}); variant != "other document" && err == nil {
				t.Fatal("fixture did not expose the invalid sequential key/whole overlap")
			}
			after, err := before.WithManagedProjections([]durable.ManagedPathState{whole}, nil)
			if err != nil || !reflect.DeepEqual(after.PendingCarrierInstalls(), before.PendingCarrierInstalls()) {
				t.Fatal("joint projection transition lost unrelated complete-state facts", err)
			}
			var mutations []journalrecord.CaptureMutation
			if variant != "no actor" {
				actionDestination, desiredHash, mode := destination, hash, os.FileMode(0o600)
				if variant == "uncorrelated destination" {
					actionDestination = other
				}
				if variant == "uncorrelated hash" {
					desiredHash = artifact.HashFileContent([]byte("different"))
				}
				if variant == "uncorrelated mode" {
					mode = 0o644
				}
				var mutation journalrecord.ManagedPathMutation
				exists, liveHash := true, hash
				switch variant {
				case "create":
					exists, liveHash = false, ""
					mutation, err = journalrecord.NewManagedPathCreateMutation(subject, whole.ConsumerTargets(), whole.Scope(), actionDestination, desiredHash, realization.PathProjectionFile, mode, nil)
				case "replace":
					mutation, err = journalrecord.NewManagedPathReplaceMutation(subject, whole.ConsumerTargets(), whole.Scope(), actionDestination, desiredHash, liveHash, realization.PathProjectionFile, mode, whole)
				default:
					var previous *durable.ManagedPathState
					if variant == "previous whole" {
						previous = &whole
					}
					mutation, err = journalrecord.NewManagedPathRecordMutation(subject, whole.ConsumerTargets(), whole.Scope(), actionDestination, desiredHash, liveHash, realization.PathProjectionFile, mode, previous)
				}
				if err != nil {
					t.Fatal(err)
				}
				evidence := journalfixture.PathEvidence(t, subject, actionDestination, exists, liveHash)
				mutations, err = journalrecord.NormalizeCaptureMutations([]journalrecord.ManagedPathMutation{mutation}, nil, []observe.ManagedPathEvidence{evidence})
				if err != nil {
					t.Fatal(err)
				}
			}
			err = validateNativeCaptureWork(before, after, nil, mutations, nil, aggregatecodec.Catalog())
			if (err == nil) != (variant == "matched record") {
				t.Fatal("capture confused exact adoption with unsupported key retirement", err)
			}
		})
	}
}

func TestNativeCapturePiUpgradeRequiresItsOwnUnchangedDocument(t *testing.T) {
	const stdio = `{"command":"node","args":[],"env":{}}`
	const native = `{"command":"node","args":[],"env":{},"enabled":true,"exposure":"codemode"}`
	const original = `{"mcpServers":{"migrate":` + native + `,"neighbor":` + stdio + `}}`
	const edited = `{"settings":{"outside":true},"mcpServers":{"migrate":` + native + `,"neighbor":` + stdio + `}}`
	before := selectionState(t, piMCPCaptureRow(t, "migrate", aggregate.MCPCodecPiNativeStdio, native))
	live := aggregate.ExistingDocument([]byte(original))
	codec, ok := mcpcodec.For(aggregate.MCPCodecPiStdio)
	if !ok {
		t.Fatal("shared Pi codec is missing")
	}

	for _, scenario := range []struct {
		name    string
		server  string
		expects string
		allowed bool
	}{
		{name: "same entry and file", server: "migrate", expects: original, allowed: true},
		{name: "different entry", server: "neighbor", expects: original},
		{name: "changed file outside entry", server: "migrate", expects: edited},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			row := piMCPCaptureRow(t, scenario.server, aggregate.MCPCodecPiStdio, stdio)
			contract := row.Contribution().Contract()
			selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{contract})
			if err != nil {
				t.Fatal(err)
			}
			observed, failure := codec.Read(live, selection)
			if failure != nil {
				t.Fatal(failure)
			}
			expectedDocument := aggregate.ExistingDocument([]byte(scenario.expects))
			expectedState, failure := codec.Read(expectedDocument, selection)
			if failure != nil {
				t.Fatal(failure)
			}
			expected, err := aggregate.NewRestoredDocument(expectedDocument, expectedState)
			if err != nil {
				t.Fatal(err)
			}
			mutation, err := journalrecord.NewManagedAggregateMutation(journalrecord.AggregateMutationRecord, row.Subject(), contract, live, observed, expected, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			mutations, err := journalrecord.NormalizeCaptureMutations(nil, []journalrecord.ManagedAggregateMutation{mutation}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := validateNativeCaptureWork(before, selectionState(t, row), nil, mutations, nil, aggregatecodec.Catalog()); (err == nil) != scenario.allowed {
				t.Fatalf("Pi record coverage allowed = %t, want %t: %v", err == nil, scenario.allowed, err)
			}
		})
	}
}

func TestPiMCPUpgradeCaptureReplaysOnlyAuthorizedRemovals(t *testing.T) {
	const server = `{"command":"node","enabled":true,"exposure":"codemode"}`
	const original = `{"mcpServers":{"keep":` + server + `,"drop":` + server + `},"unowned":true}`
	keep := piMCPCaptureRow(t, "keep", aggregate.MCPCodecPiNativeStdio, server)
	drop := piMCPCaptureRow(t, "drop", aggregate.MCPCodecPiNativeStdio, server)
	current := piMCPCaptureRow(t, "keep", aggregate.MCPCodecPiStdio, `{"command":"node"}`)
	before := selectionState(t, keep, drop)
	contracts := []aggregate.ProjectionContract{keep.Contribution().Contract(), drop.Contribution().Contract()}
	selection, err := aggregate.NewSelection(contracts)
	if err != nil {
		t.Fatal(err)
	}
	reader, _ := mcpcodec.For(aggregate.MCPCodecPiNativeStdio)
	live := aggregate.ExistingDocument([]byte(original))
	old, failure := reader.Read(live, selection)
	if failure != nil {
		t.Fatal(failure)
	}
	retain, _ := old.State(contracts[0])
	remove, _ := old.State(contracts[1])
	record, err := aggregate.NewPiMCPRetention(retain)
	if err != nil {
		t.Fatal(err)
	}
	retire, err := aggregate.NewProjectionIntent(remove, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := aggregate.NewPlan(old, []aggregate.ProjectionIntent{record, retire})
	if err != nil {
		t.Fatal(err)
	}
	result, failure := reader.Render(live, plan)
	if failure != nil {
		t.Fatal(failure)
	}

	for _, scenario := range []string{"verified removal", "unrelated edit", "wrong after value", "wrong before value", "missing retirement", "wrong subject"} {
		t.Run(scenario, func(t *testing.T) {
			expected := result
			initial := before
			after := selectionState(t, current)
			switch scenario {
			case "unrelated edit":
				changed := aggregate.ExistingDocument(append(result.Document().Content(), ' '))
				expected, err = aggregate.NewRestoredDocument(changed, result.Expected())
				if err != nil {
					t.Fatal(err)
				}
			case "wrong after value":
				after = selectionState(t, piMCPCaptureRow(t, "keep", aggregate.MCPCodecPiStdio, `{"command":"local"}`))
			case "wrong before value":
				initial = selectionState(t, keep, piMCPCaptureRow(t, "drop", aggregate.MCPCodecPiNativeStdio, `{"command":"other","enabled":true,"exposure":"codemode"}`))
			case "wrong subject":
				after = selectionState(t, piMCPCaptureRow(t, "drop", aggregate.MCPCodecPiStdio, `{"command":"node"}`))
			}
			var changes []journalrecord.ManagedAggregateMutation
			for i, row := range []durable.ManagedAggregateState{keep, drop} {
				kind := journalrecord.AggregateMutationRecord
				if i == 1 {
					if scenario == "missing retirement" {
						continue
					}
					kind = journalrecord.AggregateMutationRemove
				}
				mutation, err := journalrecord.NewManagedAggregateMutation(kind, row.Subject(), contracts[i], live, old, expected, 0o640)
				if err != nil {
					t.Fatal(err)
				}
				changes = append(changes, mutation)
			}
			captures, err := journalrecord.NormalizeCaptureMutations(nil, changes, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = validateNativeCaptureWork(initial, after, nil, captures, nil, aggregatecodec.Catalog())
			if (err == nil) != (scenario == "verified removal") {
				t.Fatalf("Pi MCP upgrade capture: %v", err)
			}
		})
	}
}

func piMCPCaptureRow(t *testing.T, server string, codec aggregate.CodecContractID, canonical string) durable.ManagedAggregateState {
	t.Helper()
	placement, ok := aggregate.MCPPlacementForCodec(aggregate.MCPPlacementPiProject, codec)
	if !ok {
		t.Fatalf("Pi project placement is missing for %s", codec)
	}
	contribution, err := placement.Contribution(server, canonical)
	if err != nil {
		t.Fatal(err)
	}
	reader, _ := mcpcodec.For(codec)
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{contribution.Contract()})
	if err != nil {
		t.Fatal(err)
	}
	raw := fmt.Sprintf(`{"mcpServers":{%q:%s}}`, server, canonical)
	snapshot, failure := reader.Read(aggregate.ExistingDocument([]byte(raw)), selection)
	if failure != nil {
		t.Fatal(failure)
	}
	contribution, err = placement.Contribution(server, snapshot.States()[0].DeclaredProjection())
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologymcp.ProjectionSubject(placement.Target(), placement.Scope(), server)
	if err != nil {
		t.Fatal(err)
	}
	row, err := durable.NewManagedAggregateState(subject, contribution)
	if err != nil {
		t.Fatal(err)
	}
	return row
}
