package record

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/target"
)

func TestNativeWriterPartitionDistinguishesWritersUnderOneAnchor(t *testing.T) {
	fixture := nativeJournalFixture(t)
	wire := fixture.wire(t)
	first := wire.DocumentGroups[0]
	second := first
	second.Writer.Coordinate.Child = ".codex/config.toml"
	wire.DocumentGroups = append(wire.DocumentGroups, second)
	if err := checkNativeWriters(t.Context(), wire); err != nil {
		t.Fatal("disjoint writers collapsed to their anchor", err)
	}
	wire.DocumentGroups[1].Writer = first.Writer
	if err := checkNativeWriters(t.Context(), wire); err == nil {
		t.Fatal("admitted overlapping physical writers")
	}
}

func checkNativeWriters(ctx context.Context, wire nativeJournalRecord) error {
	if ctx == nil {
		return nativeRuntimeRecord{}.validateWriterSpellingPartition(ctx)
	}
	facts, groups, err := wire.lower(ctx)
	if err != nil {
		return err
	}
	record := nativeRuntimeRecord{nativeRecordBody: wire.nativeRecordBody, ManifestRootProvenance: persistedNativeRoot(facts.roots[facts.manifestReference]), DocumentGroups: groups}
	return record.validateWriterSpellingPartition(ctx)
}

func TestNativeWriterPartitionRefusesOverlappingEncodeAndDecode(t *testing.T) {
	journal, material := ordinaryEvidenceFixture(t, "2026-11-04T00:00:00Z")
	journal, err := journal.WithOrdinaryEvidence(material)
	if err != nil {
		t.Fatal(err)
	}
	content, err := journal.Encode(t.Context(), testStateCodec())
	if err != nil {
		t.Fatal("disjoint writer control could not encode", err)
	}
	if _, err := decodeNativeJournalRecord(t.Context(), content, testStateCodec()); err != nil {
		t.Fatal("disjoint writer control could not decode", err)
	}
	var forged nativeJournalRecord
	if err := json.Unmarshal(content, &forged); err != nil {
		t.Fatal(err)
	}
	forged.DocumentGroups[0].Writer.Root = forged.Manifest
	forged.DocumentGroups[0].Writer.Coordinate.Child = forged.Entries[0].Path
	journal.record.DocumentGroups[0].Writer = forged.DocumentGroups[0].Writer
	if content, err := journal.Encode(t.Context(), testStateCodec()); err == nil || content != nil {
		t.Error("strict record construction admitted overlapping physical writers")
	}
	content, err = json.Marshal(forged)
	if err != nil {
		t.Fatal(err)
	}
	if decoded, err := decodeNativeJournalRecord(t.Context(), content, testStateCodec()); err == nil || decoded.record.Version != 0 {
		t.Error("strict decoding admitted overlapping physical writers")
	}
}

func TestNativeWriterPartitionRejectsMalformedAndCanceledMetadata(t *testing.T) {
	fixture := nativeJournalFixture(t)
	for _, change := range []string{"writer escape", "relative root", "missing global binding", "noncanonical global path", "project global selector", "unbound global alias", "nil context", "canceled"} {
		t.Run(change, func(t *testing.T) {
			record := fixture.record
			record.DocumentGroups = slices.Clone(record.DocumentGroups)
			ctx := t.Context()
			var expected error
			switch change {
			case "writer escape":
				record.DocumentGroups[0].Writer.Coordinate.Child = "../outside"
			case "relative root":
				record.Roots = slices.Clone(record.Roots)
				record.Roots[0].Provenance.PhysicalRoot = "relative"
			case "missing global binding":
				record.Entries = []recoveryEntry{{Scope: string(target.ScopeGlobal), Path: "@pi-agent/other.json"}}
			case "noncanonical global path":
				record.Entries = []recoveryEntry{{Scope: string(target.ScopeGlobal), Path: "@pi-agent/other.json", GlobalPathBinding: &recoveryGlobalPathBinding{ResolvedPath: "relative"}}}
			case "project global selector":
				record.Entries = []recoveryEntry{{Scope: string(target.ScopeProject), Path: "@pi-agent/other.json"}}
			case "unbound global alias":
				record.DocumentGroups[0].Aliases = slices.Clone(record.DocumentGroups[0].Aliases)
				record.DocumentGroups[0].Aliases[0].Address = recoveryDocumentAliasRef{Target: string(target.TargetPi), Scope: string(target.ScopeGlobal), Destination: "@codex-home/other.json"}
			case "nil context":
				ctx = nil
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				expected = context.Canceled
			}
			if err := checkNativeWriters(ctx, record); err == nil || expected != nil && !errors.Is(err, expected) {
				t.Fatalf("invalid/canceled metadata admitted a writer partition: %v", err)
			}
		})
	}
}

func TestDocumentWriterPartitionAccumulatorKeepsGroupAndEmptySemantics(t *testing.T) {
	var empty WriterPartition
	if err := empty.Validate(t.Context()); err != nil {
		t.Fatal("empty writer partition was refused", err)
	}
	parent := filepath.Join(t.TempDir(), "parent")
	for _, sameGroup := range []bool{true, false} {
		var partition WriterPartition
		childGroup := 1
		if sameGroup {
			childGroup = 0
		}
		if err := partition.Add(filepath.Join(parent, "child"), childGroup); err != nil {
			t.Fatal(err)
		}
		if err := partition.Add(parent, 0); err != nil {
			t.Fatal(err)
		}
		if err := partition.Validate(t.Context()); (err == nil) != sameGroup {
			t.Fatal("writer grouping changed overlap admission", sameGroup, err)
		}
	}
	var absent *WriterPartition
	if absent.Add(parent, 0) == nil || absent.Validate(t.Context()) == nil || empty.Validate(nil) == nil {
		t.Fatal("missing writer accumulator or context was admitted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := empty.Validate(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("writer accumulator discarded cancellation", err)
	}
}

func TestDocumentWriterPartitionCopiesRetainEveryCollectedPath(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "parent")
	var original WriterPartition
	if err := original.Add(parent, 0); err != nil {
		t.Fatal(err)
	}
	copied := original
	if err := original.Add(filepath.Join(parent, "child"), 1); err != nil {
		t.Fatal(err)
	}
	if err := copied.Add(parent+"-sibling", 2); err != nil {
		t.Fatal(err)
	}
	if original.Validate(t.Context()) == nil || copied.Validate(t.Context()) == nil {
		t.Fatal("a copied writer collection lost an observed cross-group conflict")
	}
}

func TestNativeWriterPartitionPathOrdering(t *testing.T) {
	for _, test := range []struct {
		name    string
		paths   []documentWriterPath
		refuses bool
	}{
		{name: "one group aliases", paths: []documentWriterPath{{components: []string{"a"}, group: 0}, {components: []string{"a", "b"}, group: 0}, {components: []string{"a"}, group: 0}}},
		{name: "ordinary projection siblings", paths: []documentWriterPath{{components: []string{"a"}, group: -1}, {components: []string{"a"}, group: -1}}},
		{name: "distinct case-sensitive equality keys", paths: []documentWriterPath{{components: []string{"settings.json"}, group: 0}, {components: []string{"SETTINGS.JSON"}, group: -1}}},
		{name: "disjoint sibling names", paths: []documentWriterPath{{components: []string{"a", "b"}, group: 0}, {components: []string{"a-b"}, group: -1}}},
		{name: "different volumes", paths: []documentWriterPath{{volume: "one", components: []string{"a"}, group: 0}, {volume: "two", components: []string{"a"}, group: -1}}},
		{name: "same physical file", paths: []documentWriterPath{{components: []string{"a"}, group: 0}, {components: []string{"a"}, group: -1}}, refuses: true},
		{name: "different native groups", paths: []documentWriterPath{{components: []string{"a"}, group: 0}, {components: []string{"a"}, group: 1}}, refuses: true},
		{name: "ordinary ancestor", paths: []documentWriterPath{{components: []string{"a"}, group: -1}, {components: []string{"a", "b"}, group: 0}}, refuses: true},
		{name: "native ancestor", paths: []documentWriterPath{{components: []string{"a"}, group: 0}, {components: []string{"a", "b"}, group: -1}}, refuses: true},
		{name: "same owner descendants retain covering owner", paths: []documentWriterPath{{components: []string{"a"}, group: 0}, {components: []string{"a", "b"}, group: 0}, {components: []string{"a", "c"}, group: -1}}, refuses: true},
		{name: "lexical sibling must not hide ancestor", paths: []documentWriterPath{{components: []string{"a"}, group: -1}, {components: []string{"a-b"}, group: 1}, {components: []string{"a", "b"}, group: 0}}, refuses: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var permute func([]documentWriterPath, int)
			permute = func(paths []documentWriterPath, position int) {
				if position == len(paths) {
					if err := validateDocumentWriterPaths(t.Context(), slices.Clone(paths)); (err != nil) != test.refuses {
						t.Fatalf("path partition depends on input ordering or has wrong overlap result: %v", err)
					}
					return
				}
				for index := position; index < len(paths); index++ {
					paths[position], paths[index] = paths[index], paths[position]
					permute(paths, position+1)
					paths[position], paths[index] = paths[index], paths[position]
				}
			}
			permute(slices.Clone(test.paths), 0)
		})
	}
}

func TestNativeWriterPartitionDoesNotInventGlobalAliasRoutes(t *testing.T) {
	for _, writer := range []string{"mcp.json", "mcp_extra.json"} {
		t.Run(writer, func(t *testing.T) {
			fixture := nativeJournalFixture(t)
			group := &fixture.record.DocumentGroups[0]
			group.Writer.Coordinate.Child = "physical/config.json"
			fixture.record.Entries = []recoveryEntry{{
				Scope: string(target.ScopeGlobal), Path: "@pi-agent/mcp.json",
				GlobalPathBinding: &recoveryGlobalPathBinding{ResolvedPath: filepath.Join(fixture.record.Roots[0].Provenance.PhysicalRoot, writer)},
			}}
			if err := checkNativeWriters(t.Context(), fixture.record); err != nil {
				t.Fatalf("global alias route inferred without its selected-root prefix: %v", err)
			}
		})
	}
}

func TestNativeWriterPartitionProtectsSelectedRoutesAndIndependentRoots(t *testing.T) {
	fixture := nativeJournalFixture(t)
	group := &fixture.record.DocumentGroups[0]
	group.Writer.Coordinate.Child = "physical/config.json"
	aliasRoot := fixture.record.Roots[0].Provenance
	alias := group.Aliases[0]
	alias.Address = recoveryDocumentAliasRef{Target: string(target.TargetPi), Scope: string(target.ScopeProject), Destination: ".pi/custom.json"}
	address, err := alias.Address.canonical()
	if err != nil {
		t.Fatal(err)
	}
	fixture.claims.alias = address
	fixture.bindAlias(t, aliasRoot)
	aliasPath := filepath.Join(aliasRoot.PhysicalRoot, filepath.FromSlash(address.AggregateRoot().RelativePath()))
	for _, test := range []struct {
		name    string
		writer  string
		refuses bool
	}{
		{name: "selected alias route", writer: aliasPath, refuses: true},
		{name: "selected alias parent", writer: filepath.Dir(aliasPath), refuses: true},
		{name: "physical referent", writer: filepath.Join(aliasRoot.PhysicalRoot, "physical", "config.json"), refuses: true},
		{name: "physical parent", writer: filepath.Join(aliasRoot.PhysicalRoot, "physical"), refuses: true},
		{name: "different selected root", writer: filepath.Join(t.TempDir(), "independent.json")},
	} {
		t.Run(test.name, func(t *testing.T) {
			record := fixture.record
			record.Entries = []recoveryEntry{{Scope: string(target.ScopeGlobal), Path: "@pi-agent/ordinary.json", GlobalPathBinding: &recoveryGlobalPathBinding{ResolvedPath: test.writer}}}
			if err := checkNativeWriters(t.Context(), record); (err != nil) != test.refuses {
				t.Fatalf("rooted writer/selected route partition: %v", err)
			}
		})
	}
}
