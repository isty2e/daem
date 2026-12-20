package statefile

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/desired/entity"
	pathreferencecodec "github.com/isty2e/daem/internal/encoding/pathreference"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/outputtest"
)

func TestMixedInstalledTreeBaselinesUseVersionedStateImages(t *testing.T) {
	legacy := testV9Snapshot(t)
	hashes, err := artifact.NewDirectoryEvidenceBuilder().Hashes()
	if err != nil {
		t.Fatal(err)
	}
	subject := testV9ProjectionSubject(t, entity.KindSkill, "second", "skill.project.agents")
	row, err := durable.NewManagedPathState(subject, []target.Target{target.TargetCodex}, target.ScopeProject, outputtest.Parse(t, ".agents/skills/second"), hashes.Installed, realization.PathProjectionDirectory, realization.PathPermissionsNone, 0)
	if err != nil {
		t.Fatal(err)
	}
	mixed, err := legacy.WithManagedPaths(append(legacy.ManagedPaths(), row))
	if err != nil {
		t.Fatal(err)
	}
	requireVersionedStateImages(t, mixed, "14", "15", "10", "11")
}

func TestRetainedHookAssetStateImages(t *testing.T) {
	legacy := testV9Snapshot(t)
	targets := []target.Target{target.TargetCodex}
	placement, err := profile.HookAssetPlacementFor(target.ScopeProject, targets)
	if err != nil {
		t.Fatal(err)
	}
	digest := artifact.HashFileContent([]byte("script"))
	destination, err := placement.Destination("guard", digest)
	if err != nil {
		t.Fatal(err)
	}
	subject := testV9ProjectionSubject(t, entity.KindHookAsset, "guard", placement.ID())
	row, err := durable.NewManagedPathState(subject, targets, target.ScopeProject, destination, digest, realization.PathProjectionFile, realization.PathPermissionsExact, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	retained, err := row.RetainInstallation()
	if err != nil || retained.Equal(row) {
		t.Fatalf("retention must distinguish deletion authority: %v", err)
	}
	mixed, err := legacy.WithManagedPaths(append(legacy.ManagedPaths(), retained))
	if err != nil {
		t.Fatal(err)
	}
	requireVersionedStateImages(t, mixed, "20", "21", "18", "19")
	plain, err := Marshal(mixed)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"false", "null", "1"} {
		edited := bytes.Replace(plain, []byte(`"retain_installation": true`), []byte(`"retain_installation": `+bad), 1)
		if _, err := Decode(edited); err == nil {
			t.Fatalf("accepted invalid retention %s", bad)
		}
	}
}

func requireVersionedStateImages(t *testing.T, mixed durable.Snapshot, plainVersion, locatedVersion, olderPlain, olderLocated string) {
	t.Helper()
	plain, err := Marshal(mixed)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := pathauthority.NewReference(mixed.PendingCarrierInstalls()[0].Owner().StatefileAuthority(), filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	located, err := MarshalImage(mixed, ref)
	if err != nil {
		t.Fatal(err)
	}
	historic := bytes.Replace(located, []byte(`"version": 24`), []byte(`"version": `+locatedVersion), 1)
	if old, self, err := DecodePersisted(t.Context(), historic); err != nil || !self.Equal(ref) || !old.Equal(mixed) {
		t.Fatal("historic located State lost recorded facts", err)
	}
	for _, tc := range []struct {
		data               []byte
		version, downgrade string
	}{{plain, plainVersion, olderPlain}, {located, "24", olderLocated}} {
		persisted, _, err := DecodePersisted(t.Context(), tc.data)
		if err != nil || !persisted.Equal(mixed) {
			t.Fatalf("mixed state did not round trip: %v", err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(tc.data, &fields); err != nil {
			t.Fatal(err)
		}
		if string(fields["version"]) != tc.version {
			t.Fatalf("version = %s, want %s", fields["version"], tc.version)
		}
		fields["version"] = json.RawMessage(tc.downgrade)
		older, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := DecodePersisted(t.Context(), older); err == nil {
			t.Fatal("old grammar accepted new state facts")
		}
	}
}

func TestStateImageWirePreservesFactsAndVersionBarrier(t *testing.T) {
	complete := testV9Snapshot(t)
	native, err := durable.NewSnapshot(durable.SnapshotInput{NativeDocumentCommit: 1<<63 + 7})
	if err != nil {
		t.Fatal(err)
	}
	nativeFacts, err := durable.NewSnapshot(durable.SnapshotInput{
		NativeDocumentCommit: 19,
		ManagedPaths:         []durable.ManagedPathState{nativeDocumentCodecBaseline(t, target.TargetPi, target.ScopeGlobal, 0o600)},
		ManagedAggregates:    []durable.ManagedAggregateState{nativeAggregateState(t, "settings")},
	})
	if err != nil {
		t.Fatal(err)
	}
	settings, err := durable.NewClaudeHookSettings(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	hooks, err := durable.NewSnapshot(durable.SnapshotInput{
		ClaudeHookSettings: settings,
		ManagedAggregates:  []durable.ManagedAggregateState{testHookAggregateState(t, target.TargetClaudeCode, target.ScopeGlobal)},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		snapshot durable.Snapshot
		identity pathauthority.Exact
	}{
		{name: "empty", snapshot: durable.EmptySnapshot(), identity: pathtest.Exact(filepath.Join(t.TempDir(), "empty.json"))},
		{name: "native only", snapshot: native, identity: pathtest.Exact(filepath.Join(t.TempDir(), "native.json"))},
		{name: "native path and aggregate", snapshot: nativeFacts, identity: pathtest.Exact(filepath.Join(t.TempDir(), "native-facts.json"))},
		{name: "profile-bound Claude hooks", snapshot: hooks, identity: pathtest.Exact(filepath.Join(t.TempDir(), "hooks.json"))},
		{name: "every fact family", snapshot: complete, identity: complete.PendingCarrierInstalls()[0].Owner().StatefileAuthority()},
	} {
		t.Run(test.name, func(t *testing.T) {
			reference, err := pathauthority.NewReference(test.identity, filepath.Join(t.TempDir(), "SelectedState.json"))
			if err != nil {
				t.Fatal(err)
			}
			legacy, err := Marshal(test.snapshot)
			if err != nil {
				t.Fatal(err)
			}
			content, err := MarshalImage(test.snapshot, reference)
			if err != nil {
				t.Fatal(err)
			}
			persisted, self, err := DecodePersisted(t.Context(), content)
			if err != nil || !persisted.Equal(test.snapshot) || !self.Equal(reference) {
				t.Fatal("persisted facts lost the statefile reference", err)
			}
			reencoded, err := MarshalImage(persisted, self)
			if err != nil || !bytes.Equal(reencoded, content) {
				t.Fatal("state image encoding is not canonical", err)
			}
			legacyAfter, err := Marshal(persisted)
			if err != nil || !bytes.Equal(legacyAfter, legacy) {
				t.Fatal("state image changed default format bytes", err)
			}
			if _, err := Decode(content); err == nil {
				t.Fatal("default decoder silently adopted state images")
			}
		})
	}
}

func TestStateImageWireRequiresCompleteStrictEvidence(t *testing.T) {
	reference, err := pathauthority.NewReference(pathtest.Exact(filepath.Join(t.TempDir(), "state.json")), filepath.Join(t.TempDir(), "SelectedState.json"))
	if err != nil {
		t.Fatal(err)
	}
	content, err := MarshalImage(durable.EmptySnapshot(), reference)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(content, &fields); err != nil {
		t.Fatal(err)
	}
	var referenceFields map[string]json.RawMessage
	if err := json.Unmarshal(fields["statefile_reference"], &referenceFields); err != nil {
		t.Fatal(err)
	}
	delete(referenceFields, "locator")
	incompleteReference, err := json.Marshal(referenceFields)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name  string
		field string
		value json.RawMessage
	}{
		{name: "missing reference", field: "statefile_reference"},
		{name: "null reference", field: "statefile_reference", value: json.RawMessage("null")},
		{name: "missing locator", field: "statefile_reference", value: incompleteReference},
		{name: "missing fact family", field: "managed_paths"},
		{name: "unknown field", field: "unowned", value: json.RawMessage("true")},
		{name: "invalid native counter", field: "native_document_commit", value: json.RawMessage("-1")},
		{name: "legacy image cannot acquire a hook location", field: "claude_hook_settings", value: json.RawMessage(`"/work/settings.json"`)},
		{name: "retention required", field: "version", value: json.RawMessage("21")},
		{name: "hook evidence required", field: "version", value: json.RawMessage("23")},
		{name: "profile-aware image needs a location", field: "version", value: json.RawMessage(`13`)},
	} {
		t.Run(test.name, func(t *testing.T) {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(content, &fields); err != nil {
				t.Fatal(err)
			}
			if test.field == "claude_hook_settings" || test.field == "statefile_reference" && test.value == nil {
				fields["version"] = json.RawMessage("11")
			}
			if test.value == nil {
				delete(fields, test.field)
			} else {
				fields[test.field] = test.value
			}
			malformed, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := DecodePersisted(t.Context(), malformed); err == nil {
				t.Fatal("invalid physical State was admitted")
			}
		})
	}
	duplicate := bytes.Replace(content, []byte(`"version": 24`), []byte(`"version": 24, "version": 24`), 1)
	if _, _, err := DecodePersisted(t.Context(), duplicate); err == nil {
		t.Fatal("duplicate JSON field was admitted")
	}
	if _, _, err := DecodePersisted(t.Context(), bytes.Repeat([]byte(" "), int(maximumStatefileBytes)+1)); err == nil {
		t.Fatal("oversized state image was admitted")
	}
}

func assertStateImageWireRejectsReference(t *testing.T, content []byte, reference pathauthority.Reference) {
	t.Helper()
	var record map[string]json.RawMessage
	if err := json.Unmarshal(content, &record); err != nil {
		t.Fatal(err)
	}
	encoded, err := pathreferencecodec.Encode(reference)
	if err != nil {
		t.Fatal(err)
	}
	record["statefile_reference"], err = json.Marshal(encoded)
	if err != nil {
		t.Fatal(err)
	}
	malformed, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecodePersisted(t.Context(), malformed); err == nil {
		t.Fatal("wire reference granted a foreign owner")
	}
}
