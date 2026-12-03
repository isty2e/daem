//go:build darwin || linux

package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/stateauthority"
	clipresent "github.com/isty2e/daem/internal/cli/present"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	daempaths "github.com/isty2e/daem/internal/paths"
	refreshworkflow "github.com/isty2e/daem/internal/workflow/refresh"
	"github.com/isty2e/daem/test/ownershiptest"
)

func TestMissingStateGuidanceMatchesObservedCause(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	manifest := writeCodexCLIRefreshFixture(t)
	paths, err := daempaths.Resolve(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fixture := ownershiptest.ArmPermissionRecovery(t, paths, ".codex/config.toml")
	documents := fixture.Protection.Documents()
	registry := readReleaseRegistry(t, paths)
	address, err := ownership.NewManagedAddressFromLegacy(documents[0].PathAuthority(), "")
	if err != nil {
		t.Fatal(err)
	}

	reserved, err := ownership.NewReservedClaim(address, fixture.Owner, "interrupted-apply")
	if err != nil {
		t.Fatal(err)
	}
	active, err := ownership.NewActiveClaim(address, fixture.Owner)
	if err != nil {
		t.Fatal(err)
	}
	priorState, err := mutation.ObservePersistedDirectoryEntryAuthority(filepath.Join(paths.StateDir, "prior-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	priorOwner, err := fixture.Owner.WithStatefile(priorState.Exact())
	if err != nil {
		t.Fatal(err)
	}
	ambiguous, err := ownership.NewActiveClaim(address, priorOwner)
	if err != nil {
		t.Fatal(err)
	}

	registryBytes := func(claim ownership.Claim, protections ...ownership.PendingProtection) []byte {
		t.Helper()
		recorded, err := ownership.NewRegistryWithProtections([]ownership.Claim{claim}, registry.DocumentBindings(), protections)
		if err != nil {
			t.Fatal(err)
		}
		content, err := ownershipstore.Marshal(recorded)
		if err != nil {
			t.Fatal(err)
		}
		return content
	}
	foreignProtection := func(protectionManifest string) []byte {
		t.Helper()
		owner, err := stateauthority.New(fixture.Owner.StatefileAuthority(), protectionManifest)
		if err != nil {
			t.Fatal(err)
		}
		protection, err := ownership.NewArmedProtection(owner, fixture.Protection.Invocation(), fixture.Protection.Correlation(), documents)
		if err != nil {
			t.Fatal(err)
		}
		return registryBytes(active, protection)
	}

	visibleManifest := filepath.Join(paths.ManifestRoot, "other workspace.toml")
	const withheldName = "withheld-permission-owner"
	withheldManifest := filepath.Join(paths.ManifestRoot, withheldName+"\nmanifest.toml")
	permissionRemedy := []string{"recover --dry-run", "manifest that owns the pending protection"}
	for _, test := range []struct {
		name        string
		content     []byte
		instruction []string
		remediation []string
		withheld    string
	}{
		{
			name: "reserved claims", content: registryBytes(reserved),
			instruction: []string{"reserved claims", "matching recovery records"},
			remediation: []string{"reserved claims", "matching recovery records"},
		},
		{
			name: "ambiguous owner", content: registryBytes(ambiguous),
			instruction: []string{"HOME/XDG selection", "state backup"},
			remediation: []string{"HOME/XDG selection", "state backup"},
		},
		{
			name: "unverified registry", content: []byte("{"),
			instruction: []string{"restore access", "ownership registry"},
			remediation: []string{"restore access", "ownership registry"},
		},
		{
			name: "visible protection owner", content: foreignProtection(visibleManifest),
			instruction: []string{"recover --dry-run", visibleManifest},
			remediation: permissionRemedy,
		},
		{
			name: "withheld protection owner", content: foreignProtection(withheldManifest),
			instruction: []string{"recover --dry-run", "original selection"},
			remediation: permissionRemedy, withheld: withheldName,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := os.WriteFile(paths.OwnershipRegistryPath, test.content, 0o600); err != nil {
				t.Fatal(err)
			}

			result, err := refreshworkflow.PlanDryRun(t.Context(), refreshworkflow.CommandInput{
				ManifestPath: manifest, ExtensionID: "documents",
			}, refreshworkflow.PlanOptions{})
			if err == nil || result.ResultClass != refreshworkflow.ResultRefused ||
				result.ReasonCode != refreshworkflow.ReasonMutationAuthority || result.Attempted {
				t.Fatalf("refresh did not refuse the missing baseline: %+v (%v)", result, err)
			}
			if !slices.ContainsFunc(result.Remediation, func(message string) bool {
				return containsMissingStateGuidanceTerms(message, test.remediation)
			}) {
				t.Fatalf("refresh remediation = %q, want %q", result.Remediation, test.remediation)
			}

			diagnostic, ok := clipresent.MissingStateFailureDiagnostic(err)
			if !ok || !slices.ContainsFunc(diagnostic.Guidance(), func(hint clipresent.Guidance) bool {
				return hint.Kind() == clipresent.GuidanceInstruction &&
					containsMissingStateGuidanceTerms(hint.Message(), test.instruction)
			}) {
				t.Fatalf("CLI guidance %q does not direct the user to %q", diagnostic.HumanText(), test.instruction)
			}
			if slices.ContainsFunc(diagnostic.Guidance(), func(hint clipresent.Guidance) bool {
				argv := hint.Argv()
				return hint.Kind() == clipresent.GuidanceCommand && len(argv) >= 2 && argv[0] == "daem" && argv[1] == "recover"
			}) {
				t.Fatalf("refusal offered runnable recovery instead of requiring the original selection or records: %s", diagnostic.HumanText())
			}
			if test.withheld != "" && strings.Contains(diagnostic.HumanText(), test.withheld) {
				t.Fatal("CLI disclosed an unrenderable protection owner")
			}
		})
	}
}

func containsMissingStateGuidanceTerms(message string, terms []string) bool {
	for _, term := range terms {
		if !strings.Contains(message, term) {
			return false
		}
	}
	return true
}
