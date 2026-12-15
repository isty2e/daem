package build

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/target"
)

func TestDiscoveryKeySetReadbackAndOfflineEdits(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "prefs.json")
	spec := nativeLocalSource(t, root, "prefs.json", []byte("{\"model\":1}"), 0o600)
	config := nativeDocumentConfig(t, "prefs", spec, target.TargetCodex, target.ScopeProject, "prefs.json", agentconfig.OwnershipKeys, agentconfig.SyntaxJSON)
	declarations := desired.Spec{AgentConfigs: []agentconfig.Config{config}}
	resolver := nativeDocumentResolver(t, root)
	original := discoveryCandidate(t, declarations, resolver, DiscoveryRequest{})
	src, _ := original.Locked.ExactSupplySubject(config.ID())
	model := excludeDiscoveryKey(t, config, "/model")

	// Take valid replacement rows from the same placement. Leave the original
	// source identity, policy and recorded digest untouched in every case.
	for name, body := range map[string]string{
		"lost last row":        "{}",
		"same count other key": "{\"timeout\":1}",
		"same key other value": "{\"model\":2}",
		"extra row":            "{\"model\":1,\"timeout\":2}",
	} {
		t.Run(name, func(t *testing.T) {
			writeFile(t, root, "prefs.json", body)
			edited := discoveryCandidate(t, declarations, resolver, DiscoveryRequest{Previous: &original})
			rows := []lock.LockedSubjectContract{src}
			for _, row := range edited.Locked.Subjects() {
				if _, isSource := row.ExactSupply(); !isSource {
					rows = append(rows, row)
				}
			}
			section, err := lock.NewLockedSection(rows, nil)
			if err != nil {
				t.Fatal(err)
			}
			substituted, err := lock.NewDiscoveryFile(section, nil, desired.UnmanagedSet{})
			if err != nil {
				t.Fatal(err)
			}
			wire := bytes.Replace(encodePathLock(t, substituted), []byte(substituted.Locked.DiscoveryDigest()), []byte(original.Locked.DiscoveryDigest()), 1)
			if bad, err := lockfile.DecodeForDiscovery(t.Context(), wire); err == nil || bad.Version != 0 {
				t.Fatal("accepted a different projection set for the recorded expansion")
			}
		})
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	env := lockEnvironment(t, declarations)
	empty, err := ContractKeyLock(env, original, model)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := lockfile.DecodeForDiscovery(t.Context(), encodePathLock(t, empty))
	if err != nil || decoded.Locked.Len() != 1 || !decoded.Locked.ExcludedKeys().Equal(model) {
		t.Fatalf("offline readback lost evidence of an empty projection set: %v", err)
	}
	if _, err := ContractKeyLock(env, decoded, model); err == nil {
		t.Fatal("a repeated exclusion hid an unrelated prior policy change")
	}

	changed := nativeDocumentConfig(t, "prefs", spec, target.TargetCodex, target.ScopeProject, "another.json", agentconfig.OwnershipKeys, agentconfig.SyntaxJSON)
	if _, err := ContractKeyLock(lockEnvironment(t, desired.Spec{AgentConfigs: []agentconfig.Config{changed}}), original, model); err == nil {
		t.Fatal("contracted a stale placement")
	}

	excluded := declarations
	excluded.Unmanaged = model
	for name, body := range map[string]string{"removed": "{}", "unrelated sibling": "{\"model\":1,\"timeout\":2}"} {
		t.Run(name, func(t *testing.T) {
			writeFile(t, root, "prefs.json", body)
			got, err := RestoreKeyLock(t.Context(), lockEnvironment(t, excluded), decoded, model, resolver, Options{}, nativeDocumentLimits())
			if err == nil || got.Version != 0 {
				t.Fatal("restored an absent key or enrolled an unrelated sibling")
			}
		})
	}
}
