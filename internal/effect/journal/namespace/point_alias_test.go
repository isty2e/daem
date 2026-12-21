package namespace

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	journaldocument "github.com/isty2e/daem/internal/effect/journal/document"
	"github.com/isty2e/daem/internal/realization/aggregate"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/target"
)

type pointAliasFixture struct {
	roots     Roots
	qualified QualifiedRoots
	reference output.RootReference
	selected  RootSelection
	input     journaldocument.AliasRoute
	pin       WriterPin
}

func TestSelectedNativeRootsMatchTheirLocatorKind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "point.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture := capturePointAliasFixture(t, path)
	directory := nativeNamespaceRoot(t, filepath.Dir(path))
	pointReference, err := output.NewRootReference("claude-account", "claude-account-point-v2")
	if err != nil {
		t.Fatal(err)
	}
	directoryReference, err := output.NewRootReference("claude-account", "claude-account-location-v1")
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		reference output.RootReference
		selection RootSelection
		valid     bool
	}{
		{pointReference, fixture.selected, true},
		{directoryReference, directory, true},
		{pointReference, directory, false},
		{directoryReference, fixture.selected, false},
	} {
		roots, err := (Roots{}).With(scenario.reference, scenario.selection)
		_, present := roots.Selection(scenario.reference)
		if scenario.valid != (err == nil) || present != scenario.valid {
			t.Fatal("native locator and retained selection acquired different kinds", scenario.reference, err)
		}
	}
}

func capturePointAliasFixture(t *testing.T, path string) pointAliasFixture {
	t.Helper()
	selected, err := CaptureEndpointRoot(t.Context(), [2]string{path, path}, imageBudget(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = selected.Close() })
	inputs, err := currentAliasInputs(t.Context(), []aggregate.DocumentAddress{nativeNamespaceAddress(t, target.TargetClaudeCode, target.ScopeGlobal, "~/.claude.json")})
	if err != nil {
		t.Fatal(err)
	}
	reference := inputs[0].Binding().RootReference()
	roots, err := (Roots{}).With(reference, selected)
	if err != nil {
		t.Fatal(err)
	}
	qualified, err := roots.Qualify(t.Context(), imageBudget(t))
	if err != nil {
		t.Fatal(err)
	}
	pin, err := NewBoundWriterPin(reference, qualified.grants[reference].Provenance(), configuration.PointSelf())
	if err != nil {
		t.Fatal(err)
	}
	return pointAliasFixture{
		roots: roots, qualified: qualified, reference: reference, selected: selected, pin: pin,
		input: inputs[0],
	}
}

func TestPointSelfRetainsItsCoordinateThroughNamespaceRequalification(t *testing.T) {
	for _, linked := range []bool{false, true} {
		name := "regular file"
		if linked {
			name = "final alias"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "point.json")
			content := []byte(`{"selected":true}`)
			referent := path
			if linked {
				referent = filepath.Join(t.TempDir(), "target.json")
			}
			if err := os.WriteFile(referent, content, 0o600); err != nil {
				t.Fatal(err)
			}
			if linked {
				if err := os.Symlink(referent, path); err != nil {
					t.Skipf("symlinks are unavailable: %v", err)
				}
			}
			fixture := capturePointAliasFixture(t, path)
			routes := []journaldocument.AliasRoute{fixture.input}
			namespace, err := Reobserve(t.Context(), routes, fixture.roots, fixtureProtection(t), journalTestFilesystem(), imageBudget(t), fixture.pin)
			if err != nil {
				t.Fatal(err)
			}
			routes[0] = journaldocument.AliasRoute{}
			pin := namespace.WriterPin()
			if reference, bound := pin.RootReference(); !bound || reference != fixture.reference || pin.Coordinate() != configuration.PointSelf() {
				t.Fatal("point pin lost its selected reference or became a child coordinate", pin)
			}
			root, destination, err := namespace.WriterBinding(t.Context(), imageBudget(t))
			if err != nil || root != fixture.selected.capturedRoot() {
				t.Fatal("point writer did not retain its qualified witness", err)
			}
			physical, err := destination.LexicalPath()
			if err != nil || physical != fixture.selected.endpoint.physical {
				t.Fatal("writer did not derive the point's physical destination", physical, err)
			}
			capability, err := namespace.AcquireReferent(t.Context(), imageBudget(t))
			if err != nil {
				t.Fatal(err)
			}
			observed, _, _, readErr := journalTestFilesystem().ReadRootedRegularFileUpTo(t.Context(), capability, 4096)
			closeErr := capability.Close()
			if readErr != nil || closeErr != nil || !bytes.Equal(observed, content) {
				t.Fatal("point acquisition changed its referent", readErr, closeErr)
			}
			aliases := namespace.Aliases()
			route, err := aliases[0].ObserveRoute(t.Context(), imageBudget(t))
			if err != nil || linked == route.Equal(namespace.Observation()) {
				t.Fatal("route observation conflated a final alias with its referent", err)
			}
		})
	}
}

func TestReobserveRejectsInvalidRoutesBeforeReading(t *testing.T) {
	fixture := capturePointAliasFixture(t, filepath.Join(t.TempDir(), "point.json"))
	other := nativeNamespaceAddress(t, target.TargetPi, target.ScopeGlobal, "@pi-agent/point.json")
	if _, err := journaldocument.NewAliasRoute(other, fixture.input.Binding()); err == nil {
		t.Fatal("point policy transferred to an unrelated alias")
	}
	for _, inputs := range [][]journaldocument.AliasRoute{{{}}, {fixture.input, fixture.input}} {
		reader := &nativeNamespaceReader{RootedReader: journalTestFilesystem()}
		if result, err := Reobserve(t.Context(), inputs, fixture.roots, fixtureProtection(t), reader, imageBudget(t), fixture.pin); err == nil || result.Observation().Validate() == nil || len(reader.capabilities) != 0 {
			t.Fatal("incomplete or duplicate routes reached capability observation", err)
		}
	}
}

func TestPointPinsDoNotAuthorizeDirectoryChildrenOrDisplaceContainingWriters(t *testing.T) {
	parent := t.TempDir()
	path := filepath.Join(parent, "point.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture := capturePointAliasFixture(t, path)
	grant := fixture.qualified.grants[fixture.reference]
	boundRoots := map[output.RootReference]struct{}{fixture.reference: {}}
	for _, child := range []string{"point.json", "sibling.json"} {
		coordinate, err := configuration.NewDirectoryChild(child)
		if err != nil {
			t.Fatal(err)
		}
		pin, err := NewBoundWriterPin(fixture.reference, grant.Provenance(), coordinate)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := nativeDocumentWriterGrant(fixture.qualified.grants, boundRoots, fixture.selected.endpoint.physical, grant.endpoint, &pin); !errors.Is(err, ErrNoTrustedWriterRoot) {
			t.Fatal("point witness authorized a saved directory child", child, err)
		}
	}

	directory := nativeNamespaceRoot(t, parent)
	container, err := output.NewRootReference("independent-container", "directory-fixture-v1")
	if err != nil {
		t.Fatal(err)
	}
	roots, err := fixture.roots.With(container, directory)
	if err != nil {
		t.Fatal(err)
	}
	coordinate, err := configuration.NewDirectoryChild("point.json")
	if err != nil {
		t.Fatal(err)
	}
	pin, err := NewBoundWriterPin(container, grant.Provenance(), coordinate)
	if err != nil {
		t.Fatal(err)
	}
	value, err := Reobserve(t.Context(), []journaldocument.AliasRoute{fixture.input}, roots, fixtureProtection(t), journalTestFilesystem(), imageBudget(t), pin)
	if err != nil || value.WriterPin().Coordinate() != coordinate || value.Aliases()[0].Location().Coordinate() != configuration.PointSelf() {
		t.Fatal("point alias excluded an independently selected containing writer", err)
	}
}

func TestPointLiteralRouteParticipatesInMembershipAndReservation(t *testing.T) {
	literalRoot := t.TempDir()
	if err := os.Mkdir(filepath.Join(literalRoot, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	literal := filepath.Join(literalRoot, "sessions", "point.json")
	referent := filepath.Join(t.TempDir(), "target.json")
	if err := os.WriteFile(referent, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(referent, literal); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	fixture := capturePointAliasFixture(t, literal)
	value, err := Reobserve(t.Context(), []journaldocument.AliasRoute{fixture.input}, fixture.roots, fixtureProtection(t), journalTestFilesystem(), imageBudget(t), fixture.pin)
	if err != nil {
		t.Fatal(err)
	}
	reference, err := configuration.RootReferenceForScope(target.TargetPi, target.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	selector, err := NewReservationSelector(reference, literalRoot)
	if err != nil {
		t.Fatal(err)
	}
	observer := newPhysicalObserver(ReservationSelectors{}, imageBudget(t))
	facts, err := observer.rootDocuments(t.Context(), value.Aliases(), selector, target.TargetPi, configuration.NativeDirectory)
	if err != nil || !slices.Contains(facts.global, reference) {
		t.Fatal("literal point alias disappeared from directory membership", facts.global, err)
	}
	policies, err := configuration.NativeExclusionPolicies()
	if err != nil {
		t.Fatal(err)
	}
	for _, policy := range policies {
		if policy.Target() != target.TargetPi {
			continue
		}
		facets, err := policy.Facets()
		if err != nil {
			t.Fatal(err)
		}
		for _, facet := range facets {
			if facet.Reference() != reference {
				continue
			}
			if _, reserved := facet.ReservationAt("sessions/point.json"); !reserved {
				t.Fatal("fixture route is not reserved")
			}
			if err := observer.requireFacet(t.Context(), protectionAliases(value.Aliases()), target.TargetPi, facet, selector); !errors.Is(err, configuration.ErrReserved) {
				t.Fatal("point referent outside the reservation hid its reserved literal alias", err)
			}
			return
		}
	}
	t.Fatal("fixture has no Pi reservation facet")
}
