package projection

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/observe"
	ownershipobserve "github.com/isty2e/daem/internal/assurance/observe/ownership"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/pathauthority/pathtest"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/codec"
	"github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	"github.com/isty2e/daem/test/outputtest"
)

type projectLocation struct {
	exact   pathauthority.Exact
	missing pathauthority.Provisional
}

func (l projectLocation) Exact() (pathauthority.Exact, bool) { return l.exact, !l.exact.IsZero() }
func (l projectLocation) Provisional() (pathauthority.Provisional, bool) {
	return l.missing, !l.missing.IsZero()
}

func TestProjectHookRequiresOwnershipCheckBeforeOfferingAdoption(t *testing.T) {
	guard := aggregateHookContract(t, "guard", "echo guard")
	desired := aggregateItems(t, guard)
	contract := desired[0].Contribution().Contract()
	live := aggregateDocumentFor(t, contract, desired)
	input := documentFixture{
		Locked: aggregateLockedSection(t, guard), Expected: []lock.LockedSubjectContract{guard},
		Desired: desired, Evidence: []observe.AggregateEvidence{aggregateEvidence(t, contract, live)},
		SelectedTargets: planSelectedTargets(t, target.TargetCodex), Codecs: aggregatecodec.Catalog(),
	}
	decisions, err := assessFixture(input)
	if err != nil {
		t.Fatal(err)
	}
	if got := onlyAggregateDecision(t, decisions).Reason(); got != reconcile.ReasonOwnershipObservationMissing {
		t.Fatalf("unchecked hook exposed a deferrable conflict: %s", got)
	}
}

func TestProjectInterference(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	self := aggregateOwnershipAuthority(t, root, "self")
	foreign := aggregateOwnershipAuthority(t, root, "foreign")
	document, err := aggregate.NewDocumentAddress(target.TargetPi, target.ScopeProject, outputtest.Parse(t, ".pi/settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	parent := pathtest.DarwinCaseSensitive(filepath.Join(root, "cfg"))
	file := pathtest.DarwinCaseSensitive(filepath.Join(parent.Key(), "Café"))
	missing, err := pathauthority.NewProvisional(file.Key(), file.Witness(), parent.Key(), parent.Witness())
	if err != nil {
		t.Fatal(err)
	}
	exact, provisional := projectLocation{exact: file}, projectLocation{missing: missing}
	a, b := outputtest.KeyFootprint(t, "a"), outputtest.KeyFootprint(t, "b")
	whole := output.WholePathFootprint()

	claim := func(path pathauthority.Exact, unit output.Footprint, owner stateauthority.Authority, reserved bool) ownership.Claim {
		t.Helper()
		address, err := ownership.NewManagedAddress(path, unit)
		if err != nil {
			t.Fatal(err)
		}
		var c ownership.Claim
		if reserved {
			c, err = ownership.NewReservedClaim(address, owner, "pending")
		} else {
			c, err = ownership.NewActiveClaim(address, owner)
		}
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	child := pathtest.DarwinCaseSensitive(filepath.Join(file.Key(), "member"))
	incompatible, err := pathauthority.NewExact(parent.Key(), strings.TrimSuffix(parent.Witness(), "s")+"i")
	if err != nil {
		t.Fatal(err)
	}
	activeA, activeB := claim(file, a, foreign, false), claim(file, b, foreign, false)
	reservedA, reservedB := claim(file, a, self, true), claim(file, b, self, true)
	own := claim(file, a, self, false)
	t.Run("attribute a global claim at an absent file", func(t *testing.T) {
		request, err := aggregate.NewDocumentAddress(target.TargetOpenCode, target.ScopeGlobal, outputtest.Parse(t, "~/.config/opencode/prefs.json"))
		if err != nil {
			t.Fatal(err)
		}
		unknown := observe.RegistrationRecord{RequiresBinding: true}
		bound := observe.RegistrationRecord{RequiresBinding: true, Binding: file}
		unrelated := observe.RegistrationHistory{a: nil, b: {unknown}}
		for _, tc := range []struct {
			name    string
			claim   ownership.Claim
			records observe.RegistrationHistory
			want    reconcile.ActionReason
		}{
			{"different key", own, unrelated, reconcile.ReasonOwnershipStateConflict},
			{"missing binding", own, observe.RegistrationHistory{a: {unknown}}, reconcile.ReasonOwnershipObservationMissing},
			{"independent match", own, observe.RegistrationHistory{a: {unknown, bound}}, reconcile.ReasonOwnershipConflict},
			{"ancestor only", claim(parent, whole, self, false), unrelated, reconcile.ReasonOwnershipConflict},
		} {
			facts := observe.ControlFacts{Registrations: tc.records}
			registry, err := ownership.NewRegistry([]ownership.Claim{tc.claim})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ownershipobserve.Compare(&facts, observe.DocumentUnit(request, a), provisional, registry); err != nil {
				t.Fatal(err)
			}
			got := setting.NewControl(self, facts).Inspect(topology.SubjectID{}, request, a)
			if got.Reason != tc.want {
				t.Errorf("%s: got %s (%s), want %s", tc.name, got.Reason, got.Detail, tc.want)
			}
		}
	})
	t.Run("a missing registered document is not a proposed second installation", func(t *testing.T) {
		sibling := pathtest.DarwinCaseSensitive(filepath.Join(parent.Key(), "other", "prefs"))
		registry, err := ownership.NewRegistry([]ownership.Claim{own, claim(sibling, whole, self, false)})
		if err != nil {
			t.Fatal(err)
		}
		var facts observe.ControlFacts
		if _, err := ownershipobserve.Compare(&facts, observe.DocumentUnit(document, a), provisional, registry); err != nil {
			t.Fatal(err)
		}
		dest := outputtest.Parse(t, "~/.codex/skills/other")
		if _, err := ownershipobserve.Compare(&facts, observe.PathUnit(dest), projectLocation{exact: sibling}, registry); err != nil {
			t.Fatal(err)
		}
		history := observe.SettingHistory{RegistrationRequired: true, Registration: own.Address()}
		for _, tc := range []struct {
			recordOnly bool
			want       reconcile.ActionReason
		}{
			{false, reconcile.ReasonOwnershipObservationMissing},
			{true, ""},
		} {
			history.AbsentRecordOnly = tc.recordOnly
			facts.Record(document, a, history)
			checks := setting.NewControl(self, facts).Physical
			key := checks.Setting(document, a, topology.SubjectID{}, false)
			tree, _ := checks.Path(target.ScopeGlobal, dest, true)
			if key.Reason != tc.want || tree.Reason != tc.want {
				t.Fatalf("record-only %t: key %s, tree %s, want %s", tc.recordOnly, key.Reason, tree.Reason, tc.want)
			}
		}
	})
	if reason := setting.NewControl(self, observe.ControlFacts{}).Inspect(topology.SubjectID{}, document, a).Reason; reason != reconcile.ReasonOwnershipObservationMissing {
		t.Fatalf("unchecked project key: %s", reason)
	}
	for _, tc := range []struct {
		name       string
		location   projectLocation
		unit       output.Footprint
		claims     []ownership.Claim
		registered bool
		want       reconcile.ActionReason
	}{
		{"checked empty", exact, a, nil, false, ""},
		{"shared ancestor", exact, a, []ownership.Claim{claim(parent, whole, foreign, false)}, false, reconcile.ReasonOwnershipConflict},
		{"shared descendant", exact, whole, []ownership.Claim{claim(child, whole, foreign, false)}, false, reconcile.ReasonOwnershipConflict},
		{"changed ancestor semantics", exact, a, []ownership.Claim{claim(incompatible, whole, foreign, false)}, false, reconcile.ReasonOwnershipObservationMissing},
		{"changed provisional ancestor semantics", provisional, a, []ownership.Claim{claim(incompatible, whole, foreign, false)}, false, reconcile.ReasonOwnershipObservationMissing},
		{"child below missing tree", provisional, whole, []ownership.Claim{claim(child, whole, foreign, false)}, false, reconcile.ReasonOwnershipObservationMissing},
		{"disjoint", exact, a, []ownership.Claim{activeB}, false, ""},
		{"parent key", exact, outputtest.KeyFootprint(t, "a", "sub"), []ownership.Claim{activeA}, false, reconcile.ReasonOwnershipConflict},
		{"foreign reservation", exact, a, []ownership.Claim{claim(file, a, foreign, true)}, false, reconcile.ReasonOwnershipConflict},
		{"own global", exact, a, []ownership.Claim{own}, false, reconcile.ReasonOwnershipConflict},
		{"own native", exact, a, []ownership.Claim{own}, true, ""},
		{"native and foreign", exact, whole, []ownership.Claim{own, activeB}, true, reconcile.ReasonOwnershipConflict},
		{"own reservation", exact, a, []ownership.Claim{reservedA}, false, reconcile.ReasonOwnershipReserved},
		{"reservation sorts first", exact, whole, []ownership.Claim{reservedA, activeB}, false, reconcile.ReasonOwnershipConflict},
		{"foreign sorts first", exact, whole, []ownership.Claim{activeA, reservedB}, false, reconcile.ReasonOwnershipConflict},
		{"provisional ancestor", provisional, a, []ownership.Claim{claim(parent, whole, foreign, false)}, false, reconcile.ReasonOwnershipConflict},
		{"provisional exact key", provisional, a, []ownership.Claim{activeA}, false, reconcile.ReasonOwnershipConflict},
		{"provisional disjoint", provisional, a, []ownership.Claim{activeB}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var facts observe.ControlFacts
			registry, err := ownership.NewRegistry(tc.claims)
			if err != nil {
				t.Fatal(err)
			}
			if tc.registered {
				facts.Record(document, a, observe.SettingHistory{RegistrationRequired: true, Registration: own.Address()})
			}
			if _, err := ownershipobserve.Compare(&facts, observe.DocumentUnit(document, tc.unit), tc.location, registry); err != nil {
				t.Fatal(err)
			}
			var subject topology.SubjectID
			if tc.unit == whole && tc.registered {
				id, _ := entity.New(entity.KindAgentConfig, "prefs")
				declaration, err := aggregate.AgentConfigDocumentSubject(id, document.Target(), document.Scope())
				if err != nil {
					t.Fatal(err)
				}
				facts.NoteConfiguration(document, a, declaration)
				subject = declaration
			}
			finding := setting.NewControl(self, facts).Inspect(subject, document, tc.unit)
			got, detail := finding.Reason, finding.Detail
			if got != tc.want || tc.want == reconcile.ReasonOwnershipConflict && tc.unit == whole && !strings.Contains(detail, foreign.ManifestPath()) {
				t.Fatalf("got %s (%s), want %s", got, detail, tc.want)
			}
		})
	}
}
