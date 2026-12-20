package cli_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/test/testkit"
	"github.com/isty2e/daem/test/testkit/nativefixture"
)

func TestRecoverRemovedGlobalSkill(t *testing.T) {
	for _, test := range []struct {
		name, removed, sibling, alias     string
		joint, removeBoth, missingSibling bool
	}{
		{name: "ordinary", removed: "café"},
		{name: "visible sibling", removed: "café", sibling: "cafe"},
		{name: "ordinary pair", removed: "café", sibling: "cafe", removeBoth: true},
		{name: "joint pair", removed: "config-ß", sibling: "config-ss-other", removeBoth: true, joint: true},
		{name: "ordinary missing sibling", removed: "café", sibling: "cafe", removeBoth: true, missingSibling: true},
		{name: "joint missing sibling", removed: "café", sibling: "cafe", removeBoth: true, missingSibling: true, joint: true},
		{name: "ordinary with competing claim", removed: "config-ß", alias: "config-ss"},
		{name: "joint with competing claim", removed: "config-ß", alias: "config-ss", joint: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			nativefixture.SetRecoveryEnvironment(t, root)
			workspace := filepath.Join(root, "workspace")
			skills := filepath.Join(os.Getenv("HOME"), ".agents", "skills")
			settings := filepath.Join(workspace, ".codex", "settings.toml")
			fixture := nativefixture.RecoveryFixture{
				Manifest:    filepath.Join(workspace, "daem.toml"),
				Destination: filepath.Join(skills, test.removed),
			}
			declare := func(name string) string {
				t.Helper()
				source := filepath.Join(workspace, "src", name)
				testkit.WriteFile(t, source, "SKILL.md", "---\nname: "+name+"\ndescription: sample\n---\n")
				return fmt.Sprintf("[[skill]]\nname=%q\nscope='global'\nsource={path=%q,mode='vendor'}\n", name, source)
			}
			const header = "version=1\ntargets=['codex']\n"
			original := header + declare(test.removed)
			install := func(manifest string) {
				t.Helper()
				testkit.WriteFile(t, workspace, "daem.toml", manifest)
				nativefixture.RunRecoveryCommand(t, fixture, "none", "lock")
				nativefixture.RunRecoveryCommand(t, fixture, "none", "apply", "--yes")
			}
			install(original)
			next := header
			if test.sibling != "" {
				sibling := declare(test.sibling)
				install(original + sibling)
				if test.missingSibling {
					testkit.AssertDirectoryEntryExistsExact(t, skills, test.sibling)
					if err := os.RemoveAll(filepath.Join(skills, test.sibling)); err != nil {
						t.Fatal(err)
					}
				}
				if !test.removeBoth {
					next += sibling
				}
			}
			boundary := "ordinary-before-state"
			if test.joint {
				testkit.WriteFile(t, workspace, "move.toml", "model='selected'\n")
				next += codexSettings("project", "settings.toml", "keys", "move.toml")
				boundary = "before-state"
			}
			testkit.WriteFile(t, workspace, "daem.toml", next)
			nativefixture.RunRecoveryCommand(t, fixture, "none", "lock")
			fixture.Paths, err = paths.Resolve(fixture.Manifest)
			if err != nil {
				t.Fatal(err)
			}
			alias := filepath.Join(skills, test.alias)
			if test.alias != "" {
				actual, err := os.Stat(fixture.Destination)
				if err != nil {
					t.Fatal(err)
				}
				other, err := os.Stat(alias)
				if os.IsNotExist(err) {
					t.Skip("the volume treats these spellings as distinct entries")
				}
				if err != nil || !os.SameFile(actual, other) {
					t.Fatal("alternate spelling does not identify the installed skill", err)
				}
			}
			registry := fixture.Paths.OwnershipRegistryPath
			host := []string{skills, settings, fixture.Paths.StatefilePath, registry}
			before := nativefixture.SnapshotRecoveryPaths(t, host...)
			code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, fixture, boundary, "apply", "--yes")
			if code != nativefixture.RecoveryExit {
				t.Fatalf("apply did not stop before State publication: %d %s %s", code, stdout, stderr)
			}
			testkit.AssertPathMissing(t, fixture.Destination)
			if test.removeBoth {
				testkit.AssertPathMissing(t, filepath.Join(skills, test.sibling))
			}
			nativefixture.RequireRecoveryDryRun(t, fixture, "needs_rollback")

			if test.alias != "" {
				originalRegistry := testkit.ReadFile(t, registry)
				addForeignSkillClaim(t, registry, originalRegistry, alias, filepath.Join(root, "other"))
				evidence := append(host, fixture.Paths.RecoveryDir)
				blocked := nativefixture.SnapshotRecoveryPaths(t, evidence...)
				for _, mode := range []string{"--dry-run", "--yes"} {
					code, stdout, stderr := nativefixture.InvokeRecoveryCommand(t, fixture, "none", "recover", mode)
					if code != 1 || stderr == "" {
						t.Errorf("recover %s did not refuse the competing claim: %d %s %s", mode, code, stdout, stderr)
					}
					if !maps.Equal(blocked, nativefixture.SnapshotRecoveryPaths(t, evidence...)) {
						t.Fatalf("recover %s changed host, State, ownership or journal before resolving the conflict", mode)
					}
				}
				if err := os.WriteFile(registry, originalRegistry, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			nativefixture.RunRecoveryCommand(t, fixture, "none", "recover", "--yes")
			if !maps.Equal(before, nativefixture.SnapshotRecoveryPaths(t, host...)) {
				t.Fatal("recovery did not restore the original skills, configuration, State and ownership")
			}
			if test.missingSibling {
				nativefixture.RunRecoveryCommand(t, fixture, "none", "apply", "--yes")
				testkit.AssertPathMissing(t, fixture.Destination)
				testkit.AssertPathMissing(t, filepath.Join(skills, test.sibling))
				if test.joint {
					nativefixture.RequireSharedValues(t, configdocument.TOML, testkit.ReadFile(t, settings), "model='selected'\n", true)
					testkit.AssertOwnershipClaimCount(t, fixture.Manifest, 1)
					nativefixture.RequireLifecycleMetadata(t, fixture.Manifest, true)
				} else {
					testkit.AssertOwnershipClaimCount(t, fixture.Manifest, 0)
				}
			}
			testkit.AssertNoRecoveryArtifacts(t, workspace)
		})
	}
}

// Seed a competing owner directly in the interrupted registry. A second apply
// would have to pass ordinary admission while the first operation is pending.
func addForeignSkillClaim(t *testing.T, registry string, content []byte, destination, workspace string) {
	t.Helper()
	image, err := store.UnmarshalImage(content)
	if err != nil {
		t.Fatal(err)
	}
	state := testkit.MustObservedPathReference(t, filepath.Join(workspace, ".daem", "state.json"))
	owner, err := stateauthority.New(state.Identity(), filepath.Join(workspace, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	entry := testkit.MustObservedPathReference(t, destination)
	address, err := ownership.NewManagedAddressFromLegacy(entry.Identity(), "")
	if err != nil {
		t.Fatal(err)
	}
	claim, err := ownership.NewActiveClaim(address, owner)
	if err != nil {
		t.Fatal(err)
	}
	current := image.Registry()
	updated, err := ownership.NewRegistryWithProtections(append(current.Claims(), claim), current.DocumentBindings(), current.PendingProtections())
	if err != nil {
		t.Fatal(err)
	}
	next, err := store.NewRegistryImage(updated, append(image.References(), state, entry))
	if err != nil {
		t.Fatal(err)
	}
	data, err := store.MarshalImage(next)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registry, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
