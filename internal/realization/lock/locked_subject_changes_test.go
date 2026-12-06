package lock

import (
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/desired/entity"
	desiredmcp "github.com/isty2e/daem/internal/desired/mcp"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
)

func TestLockedSubjectChangeReasonsCombineSupplyAndDerivation(t *testing.T) {
	t.Parallel()

	value := func(source string) LockedSubjectContract {
		t.Helper()
		supply := mustContractExactIdentity(t, source)
		derivation, err := NewDirectResolutionDerivation(supply)
		if err != nil {
			t.Fatal(err)
		}
		contract, err := NewExactSupplySubjectContract(ExactSupplySubjectInput{
			EntityID:    mustContractEntityID(t, entity.KindSkill, "review"),
			SubjectID:   mustTopologySubjectID(t, topology.SubjectResource, "skill", "review"),
			ExactSupply: supply,
			Derivation:  derivation,
		})
		if err != nil {
			t.Fatal(err)
		}
		return contract
	}

	before := value("old")
	after := value("new")
	if got := before.ChangeReasons(after); !slices.Equal(got, []SubjectChange{SubjectChangeSourceID, SubjectChangeContentHash, SubjectChangeDerivation}) {
		t.Fatalf("change reasons = %v, want source, content, and derivation in order", got)
	}
	if got := after.ChangeReasons(value("new")); len(got) != 0 {
		t.Fatalf("equal contracts have change reasons %v", got)
	}
}

func TestLockedSubjectChangeReasonsForAdmittedPiMCPContracts(t *testing.T) {
	t.Parallel()

	const server = "review"
	const launcher = "node"
	id := mustContractEntityID(t, entity.KindMCPServer, server)
	projection, err := topologymcp.ProjectionSubject(target.TargetPi, target.ScopeProject, server)
	if err != nil {
		t.Fatal(err)
	}
	executable, err := topologymcp.ExecutableSubject(launcher)
	if err != nil {
		t.Fatal(err)
	}
	graph := mustTopologyGraph(t, []topology.SubjectID{projection, executable}, []topology.Edge{
		topology.NewEdge(topology.EdgeLaunchesVia, projection, executable),
	})

	snapshot := func(codec aggregate.CodecContractID, contribution string) File {
		t.Helper()

		subject, err := NewMCPProjectionSubjectContract(MCPProjectionSubjectInput{
			Graph:               graph,
			EntityID:            id,
			PlacementID:         aggregate.MCPPlacementPiProject,
			CodecContractID:     codec,
			ServerID:            server,
			RequestedOnAbsent:   desiredmcp.OnAbsentRemoveBinding,
			LauncherCommand:     launcher,
			CanonicalProjection: contribution,
		})
		if err != nil {
			t.Fatalf("construct %s subject: %v", codec, err)
		}
		section, err := NewLockedSection([]LockedSubjectContract{subject}, nil)
		if err != nil {
			t.Fatalf("admit %s lock: %v", codec, err)
		}

		return File{Version: CurrentVersion, Locked: section}
	}

	before := snapshot(aggregate.MCPCodecPiSharedStdio, `{"command":"node","args":[],"env":{}}`)
	after := snapshot(aggregate.MCPCodecPiNativeStdio, `{"command":"node","args":[],"env":{},"enabled":true,"exposure":"codemode"}`)
	entries := BuildDelta(before, after).Entries()
	if len(entries) != 1 || entries[0].Status != DeltaStatusChanged {
		t.Fatalf("delta = %+v, want one changed subject", entries)
	}

	want := []SubjectChange{SubjectChangeRealization, SubjectChangeReplay, SubjectChangeOperations}
	if got := entries[0].Before.ChangeReasons(entries[0].After); !slices.Equal(got, want) {
		t.Fatalf("change reasons = %v, want %v", got, want)
	}
}

func TestExactSupplyChangesDistinguishFacetPresenceFromComponents(t *testing.T) {
	t.Parallel()

	hash := artifact.HashFileContent([]byte("same content"))
	file, err := artifact.NewExactIdentity("source", "ref", artifact.ArtifactKindFile, hash)
	if err != nil {
		t.Fatal(err)
	}
	directory, err := artifact.NewExactIdentity("source", "ref", artifact.ArtifactKindDirectory, hash)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name          string
		before, after *artifact.ExactIdentity
		want          []SubjectChange
	}{
		{"both absent", nil, nil, nil},
		{"facet added", nil, &file, []SubjectChange{SubjectChangeExactSupply}},
		{"facet removed", &file, nil, []SubjectChange{SubjectChangeExactSupply}},
		{"equal", &file, &file, nil},
		{"artifact kind only", &file, &directory, []SubjectChange{SubjectChangeArtifactKind}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := exactSupplyChanges(test.before, test.after); !slices.Equal(got, test.want) {
				t.Fatalf("change reasons = %v, want %v", got, test.want)
			}
		})
	}
}

func TestExactIdentityChangeReasonsIncludeNamedAndResidualChanges(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name    string
		changes artifact.ExactIdentityChanges
		want    []SubjectChange
	}{
		{"equal", artifact.ExactIdentityChanges{}, nil},
		{"source", artifact.ExactIdentityChanges{SourceID: true}, []SubjectChange{SubjectChangeSourceID}},
		{"revision", artifact.ExactIdentityChanges{ResolvedRef: true}, []SubjectChange{SubjectChangeResolvedRef}},
		{"kind", artifact.ExactIdentityChanges{Kind: true}, []SubjectChange{SubjectChangeArtifactKind}},
		{"hash", artifact.ExactIdentityChanges{ContentHash: true}, []SubjectChange{SubjectChangeContentHash}},
		{"unclassified", artifact.ExactIdentityChanges{Unclassified: true}, []SubjectChange{SubjectChangeExactSupply}},
		{
			name:    "all in order",
			changes: artifact.ExactIdentityChanges{SourceID: true, ResolvedRef: true, Kind: true, ContentHash: true, Unclassified: true},
			want:    []SubjectChange{SubjectChangeSourceID, SubjectChangeResolvedRef, SubjectChangeArtifactKind, SubjectChangeContentHash, SubjectChangeExactSupply},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := exactIdentityChangeReasons(test.changes); !slices.Equal(got, test.want) {
				t.Fatalf("change reasons = %v, want %v", got, test.want)
			}
		})
	}
}
