package lockfile

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
)

// Frozen with the pre-cutover lock writer at 2c30eb28. All three fixtures
// request the same stdio fields in both scopes; only Adapter has a carrier.
func recordedPiLock(t *testing.T, format string) []byte {
	t.Helper()
	wire, err := os.ReadFile("testdata/pi-" + format + "-v9.lock.toml")
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestRecordedPiMCPLockPreservesContract(t *testing.T) {
	current, err := DecodePlan(t.Context(), recordedPiLock(t, "shared"))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		format  string
		codec   aggregate.CodecContractID
		changes []lock.SubjectChange
	}{
		{"native", aggregate.MCPCodecPiNativeStdio, []lock.SubjectChange{lock.SubjectChangeRealization, lock.SubjectChangeReplay, lock.SubjectChangeOperations}},
		{"adapter", aggregate.MCPCodecPiAdapterStdio, []lock.SubjectChange{lock.SubjectChangeRealization, lock.SubjectChangeMCPProviderContribution, lock.SubjectChangeReplay, lock.SubjectChangeOperations}},
		{"shared", aggregate.MCPCodecPiStdio, nil},
	} {
		t.Run(test.format, func(t *testing.T) {
			wire := recordedPiLock(t, test.format)
			path := writeLockfileText(t, string(wire))
			file, err := Load(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, wire) {
				t.Fatalf("inspection changed lock: %v", err)
			}
			if got, err := Marshal(file); err != nil || !bytes.Equal(got, wire) {
				t.Fatalf("contract changed on round trip: %v", err)
			}
			for _, row := range current.Locked.Subjects() {
				old, ok := file.Locked.Subject(row.SubjectID())
				if !ok {
					t.Fatalf("missing subject: %s", row.SubjectID())
				}
				spec, _ := old.Realization()
				projection, ok := spec.ManagedAggregateContribution()
				if !ok || projection.CodecContractID() != test.codec {
					t.Fatalf("recorded projection = %#v", projection)
				}
				if _, has := old.MCPProviderContribution(); has != (test.codec == aggregate.MCPCodecPiAdapterStdio) {
					t.Fatal("wrong provider correlation")
				}
				if reasons := old.ChangeReasons(row); !slices.Equal(reasons, test.changes) {
					t.Fatalf("change reasons = %v, want %v", reasons, test.changes)
				}
			}
			// Earlier wire formats lack discovery. Schema 6 also uses content_path.
			body, _, ok := strings.Cut(string(wire), "  [locked.discovery]")
			if !ok {
				t.Fatal("missing discovery fixture")
			}
			for _, version := range []string{"6", "7", "8"} {
				earlier := strings.Replace(body, "version = 9", "version = "+version, 1)
				if version == "6" {
					earlier = strings.ReplaceAll(earlier, "key_path = ", "content_path = ")
				}
				got, err := DecodePlan(t.Context(), []byte(earlier))
				if err != nil {
					t.Fatalf("read v%s: %v", version, err)
				}
				assertLockedSubjectsEqual(t, got.Locked.Subjects(), file.Locked.Subjects())
			}
		})
	}
}

func TestRecordedPiMCPLockUsesOriginalNameRules(t *testing.T) {
	for _, format := range []string{"adapter", "native", "shared"} {
		wire := bytes.ReplaceAll(recordedPiLock(t, format), []byte("demo"), []byte("my.demo"))
		_, err := DecodePlan(t.Context(), wire)
		if (err == nil) != (format == "adapter") {
			t.Fatalf("%s lock with earlier server ID: %v", format, err)
		}
	}
}

func TestRecordedPiMCPLockRejectsInconsistentEvidence(t *testing.T) {
	for _, test := range []struct{ name, format, from, to string }{
		{"missing codec", "adapter", `codec_contract = "pi-mcp-adapter-stdio-v1"`, ``},
		{"missing current codec", "shared", `codec_contract = "pi-shared-mcp-stdio-v1"`, ``},
		{"unknown codec", "shared", `codec_contract = "pi-shared-mcp-stdio-v1"`, `codec_contract = "future"`},
		{"wrong codec", "native", `codec_contract = "pi-native-mcp-stdio-v1"`, `codec_contract = "pi-shared-mcp-stdio-v1"`},
		{"wrong route", "adapter", `pi-mcp-adapter-stdio.global.remove_binding`, `pi-mcp-adapter-stdio.project.remove_binding`},
		{"wrong route contract", "native", `route_adapter_contract_version = "pi-native-mcp-stdio-v1"`, `route_adapter_contract_version = "pi-shared-mcp-stdio-v1"`},
		{"wrong precondition", "native", `native_config_strict_json`, `global_adapter_config_strict_json`},
		{"wrong comparison", "shared", `compared_fields = ["args", "command", "env"]`, `compared_fields = ["args", "command", "disabled", "env"]`},
		{"missing foreign key", "adapter", `mcp_provider_contribution = `, `# mcp_provider_contribution = `},
		{"wrong foreign key", "adapter", `mcp-client`, `different-kind`},
		{"stale carrier", "adapter", `@%255E2.13.0`, `@%255E2.14.0`},
	} {
		t.Run(test.name, func(t *testing.T) {
			original := recordedPiLock(t, test.format)
			wire := bytes.Replace(original, []byte(test.from), []byte(test.to), 1)
			if bytes.Equal(wire, original) {
				t.Fatal("fixture mutation did not match")
			}
			if got, err := DecodePlan(t.Context(), wire); err == nil || got.Locked.Len() != 0 {
				t.Fatalf("invalid plan returned %d rows: %v", got.Locked.Len(), err)
			}
		})
	}
}

func TestStoredPiMCPCollectionRejectsMixedContractsAndDanglingReferences(t *testing.T) {
	load := func(format string) []lock.LockedSubjectContract {
		t.Helper()
		file, err := DecodePlan(t.Context(), recordedPiLock(t, format))
		if err != nil {
			t.Fatal(err)
		}
		return file.Locked.Subjects()
	}
	native, adapter, current := load("native"), load("adapter"), load("shared")
	if adapter[0].EntityID().Kind() != entity.KindExtension {
		t.Fatal("missing adapter fixture")
	}
	for _, rows := range [][]lock.LockedSubjectContract{
		{native[0], current[1]}, {adapter[0], adapter[1], native[1]}, {adapter[0], native[0]}, {adapter[1]},
	} {
		for range 2 {
			if section, err := lock.NewLockedSection(rows, nil); err == nil || section.Len() != 0 {
				t.Fatalf("inconsistent lock returned %d rows: %v", section.Len(), err)
			}
			slices.Reverse(rows)
		}
	}
}
