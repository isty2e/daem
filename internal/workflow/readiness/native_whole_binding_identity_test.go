package readiness

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/stateauthority"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	"github.com/isty2e/daem/internal/effect/journal/namespace/namespacetest"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/outputtest"
)

func TestNativeWholeAdoptionUsesBindingOwnerDestinationAndNamespace(t *testing.T) {
	for _, test := range []struct {
		name    string
		blocked bool
	}{
		{"foreign same destination", true},
		{"foreign other alias", true},
		{"same owner other alias", true},
		{"foreign unrelated namespace", false},
		{"same owner changed provenance", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newNativePlanningFixture(t, target.ScopeProject, "extension-settings/test.json")
			registry, err := fixture.observation.Registry.Load(t.Context())
			if err != nil || len(registry.Claims()) != 1 || !registry.Claims()[0].OwnedBy(fixture.observation.Owner) {
				t.Fatal("expected only the current owner to have a claim", err)
			}
			root := namespacetest.LegacyRoot(t, fixture.observation.Roots, output.RootProject).SelectedPath
			owner := fixture.observation.Owner
			destination := outputtest.Parse(t, ".pi/peer.json")
			physical := fixture.hostPath
			bindings := registry.DocumentBindings()
			switch test.name {
			case "foreign same destination":
				owner = foreignOwner(t)
				destination = fixture.observation.Aliases[0].AggregateRoot()
			case "foreign other alias":
				owner = foreignOwner(t)
			case "foreign unrelated namespace":
				owner = foreignOwner(t)
				physical = filepath.Join(root, "unrelated.json")
				requireNativePreparationFile(t, physical, fixture.original)
			case "same owner changed provenance":
				owner, err = stateauthority.New(owner.StatefileAuthority(), filepath.Join(root, "moved-manifest.toml"))
				if err != nil {
					t.Fatal(err)
				}
				destination = fixture.observation.Aliases[0].AggregateRoot()
				bindings = nil
			}
			binding := fixture.projectBinding(t, owner, destination, physical)
			registry, err = ownership.NewRegistry(registry.Claims(), append(bindings, binding)...)
			if err != nil {
				t.Fatal(err)
			}
			content, err := ownershipstore.Marshal(registry)
			if err != nil {
				t.Fatal(err)
			}
			requireNativePreparationFile(t, fixture.registryPath, content)
			fixture.observe(t)
			stateBefore, err := os.ReadFile(fixture.paths.StatefilePath)
			if err != nil {
				t.Fatal(err)
			}
			if _, file := fixture.adoption(t, true); file.IsBlocked() != test.blocked {
				t.Fatal("whole adoption conflated binding identity, provenance or physical namespace")
			}
			hostAfter, hostErr := os.ReadFile(fixture.hostPath)
			registryAfter, registryErr := os.ReadFile(fixture.registryPath)
			stateAfter, stateErr := os.ReadFile(fixture.paths.StatefilePath)
			if hostErr != nil || registryErr != nil || stateErr != nil || !bytes.Equal(hostAfter, fixture.original) || !bytes.Equal(registryAfter, content) || !bytes.Equal(stateAfter, stateBefore) {
				t.Fatal("read-only assessment changed the file, registry or state")
			}
			facts, err := fixture.input.Documents.Evidence().Ownership(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			fragment, err := facts.Document(t.Context(), fixture.observation.Aliases[0])
			if err != nil || len(fragment.Aliases()) != 1 {
				t.Fatal("stored binding destination became an unobserved namespace alias", err)
			}
			if test.name == "same owner changed provenance" && (len(fragment.CurrentBindings()) != 1 || !fragment.CurrentBindings()[0].Equal(binding)) {
				t.Fatal("binding projection replaced exact diagnostic provenance")
			}
		})
	}
}

func (fixture nativePreparationFixture) projectBinding(t *testing.T, owner stateauthority.Authority, destination output.Destination, physical string) ownership.DocumentBinding {
	t.Helper()
	obs := fixture.observation
	root := namespacetest.LegacyRoot(t, obs.Roots, output.RootProject).SelectedPath
	alias := filepath.Join(root, destination.RelativePath())
	if alias != physical {
		if err := os.MkdirAll(filepath.Dir(alias), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(physical, alias); err != nil {
			t.Fatal(err)
		}
	}
	address, err := aggregate.NewDocumentAddress(target.TargetPi, target.ScopeProject, destination)
	if err != nil {
		t.Fatal(err)
	}
	namespace, err := journalnamespace.Observe(t.Context(), []aggregate.DocumentAddress{address}, obs.Roots, obs.Protection, obs.Filesystem, obs.Budget)
	if err != nil {
		t.Fatal(err)
	}
	exact, present := namespace.Observation().Exact()
	if !present {
		t.Fatal("binding requires an exact document")
	}
	binding, err := ownership.NewDocumentBinding(owner, destination, exact)
	if err != nil {
		t.Fatal(err)
	}
	return binding
}
