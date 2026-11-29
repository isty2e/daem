package publication

import (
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
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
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
				evidence := testManagedPathEvidence(t, subject, actionDestination, exists, liveHash)
				mutations, err = journalrecord.NormalizeCaptureMutations([]journalrecord.ManagedPathMutation{mutation}, nil, []observe.ManagedPathEvidence{evidence})
				if err != nil {
					t.Fatal(err)
				}
			}
			err = validateNativeCaptureWork(before, after, nil, mutations, nil)
			if (err == nil) != (variant == "matched record") {
				t.Fatal("capture confused exact adoption with unsupported key retirement", err)
			}
		})
	}
}

func TestNativeCapturePiSharedTransitionRequiresItsOwnUnchangedDocument(t *testing.T) {
	const stdio = `{"command":"node","args":[],"env":{}}`
	const native = `{"command":"node","args":[],"env":{},"enabled":true,"exposure":"codemode"}`
	const original = `{"mcpServers":{"migrate":` + native + `,"neighbor":` + stdio + `}}`
	const edited = `{"settings":{"outside":true},"mcpServers":{"migrate":` + native + `,"neighbor":` + stdio + `}}`
	before := selectionState(t, piMCPCaptureRow(t, "migrate", aggregate.MCPCodecPiNativeStdio, native))
	live := aggregate.ExistingDocument([]byte(original))
	codec, ok := mcpcodec.For(aggregate.MCPCodecPiSharedStdio)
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
			row := piMCPCaptureRow(t, scenario.server, aggregate.MCPCodecPiSharedStdio, stdio)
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
			if err := validateNativeCaptureWork(before, selectionState(t, row), nil, mutations, nil); (err == nil) != scenario.allowed {
				t.Fatalf("shared Record coverage allowed = %t, want %t: %v", err == nil, scenario.allowed, err)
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
