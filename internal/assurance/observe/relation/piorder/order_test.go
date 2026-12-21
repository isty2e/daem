package piorder_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	observepipackage "github.com/isty2e/daem/internal/assurance/observe/pipackage"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/observe/relation/piorder"
	"github.com/isty2e/daem/internal/assurance/observe/relation/selecteddoc"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

type orderSpec struct {
	id     string
	source string
}

func TestPiOrderPreservesRawRowsAndReportsPrecedenceChanges(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".pi", "settings.json")
	deep := strings.Repeat("[", 31) + "[]" + strings.Repeat("]", 31)
	content := []byte("{\r\n" +
		"  \"packages\": [\r\n" +
		"    { \"source\": \"npm:b@1\", \"autoload\": false, \"number\": 1e999 },\r\n" +
		"    \"npm:foreign@1\",\r\n" +
		"    \"npm:\\u0061@1\"\r\n" +
		"  ],\r\n" +
		"  \"nested\": " + deep + ",\r\n" +
		"  \"label\": \"그대로\"\r\n" +
		"}\r\n")
	writeSettingsBytes(t, path, content)
	input := mustOrderInput(
		t,
		observepipackage.SettingsInput{
			ProjectRoot: root,
			Scope:       target.ScopeProject,
		},
		root,
		target.ScopeProject,
		[]orderSpec{{id: "a", source: "npm:a@1"}, {id: "b", source: "npm:b@1"}},
	)

	observation, err := readFixtureOrder(input)
	if err != nil {
		t.Fatalf("ReadOrder: %v", err)
	}
	candidate := completedOrder(t, observation).Content()
	want := []byte("{\r\n" +
		"  \"packages\": [\r\n" +
		"    \"npm:\\u0061@1\",\r\n" +
		"    \"npm:foreign@1\",\r\n" +
		"    { \"source\": \"npm:b@1\", \"autoload\": false, \"number\": 1e999 }\r\n" +
		"  ],\r\n" +
		"  \"nested\": " + deep + ",\r\n" +
		"  \"label\": \"그대로\"\r\n" +
		"}\r\n")
	if !slices.Equal(candidate, want) {
		t.Fatalf("candidate = %q, want %q", candidate, want)
	}

	changes := observation.SelectedSequence().PrecedenceChanges()
	if len(changes) != 2 {
		t.Fatalf("precedence changes = %#v, want 2", changes)
	}
	if changes[0].ManagedWasBefore() == changes[0].ManagedWillBeBefore() ||
		changes[1].ManagedWasBefore() == changes[1].ManagedWillBeBefore() ||
		changes[0].ForeignIdentity() != "npm:foreign" ||
		changes[1].ForeignIdentity() != "npm:foreign" {
		t.Fatalf("precedence changes = %#v", changes)
	}
}

func TestReadOrderTreatsMissingSettingsAsNonCreatingEmptyEvidence(t *testing.T) {
	for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			root := t.TempDir()
			settings := observepipackage.SettingsInput{
				ConfigRoot:  filepath.Join(root, "agent"),
				WorkDir:     root,
				ProjectRoot: filepath.Join(root, "project"),
				Scope:       scope,
			}
			input := mustOrderInput(
				t,
				settings,
				root,
				scope,
				[]orderSpec{{id: "a", source: "npm:a@1"}},
			)
			observation, err := readFixtureOrder(input)
			if err != nil {
				t.Fatalf("ReadOrder: %v", err)
			}
			if completedOrder(t, observation).Exists() || len(observation.SelectedSequence().Original().OrderedRows()) != 0 {
				t.Fatal("ordering created missing settings or rows")
			}
		})
	}
}

func TestReadOrderRejectsDuplicateAndEquivalentLoadIdentities(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "duplicate exact", content: `{"packages":["npm:a@1","npm:a@1"]}`},
		{name: "exact plus equivalent", content: `{"packages":["npm:a@1","npm:a@2"]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeSettings(t, filepath.Join(root, ".pi", "settings.json"), test.content)
			input := mustOrderInput(
				t,
				observepipackage.SettingsInput{
					ProjectRoot: root,
					Scope:       target.ScopeProject,
				},
				root,
				target.ScopeProject,
				[]orderSpec{{id: "a", source: "npm:a@1"}},
			)
			_, err := readFixtureOrder(input)
			if err == nil || !strings.Contains(err.Error(), "appears more than once") {
				t.Fatalf("ReadOrder error = %v", err)
			}
		})
	}
}

func TestReadOrderSupportsNPMGitAndLocalObjectRows(t *testing.T) {
	root := t.TempDir()
	localSource := filepath.Join(root, "plugins", "local")
	storedLocal, err := filepath.Rel(filepath.Join(root, ".pi"), localSource)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".pi", "settings.json")
	writeSettings(t, path, `{
  "packages": [
    "npm:@acme/tool@1",
    {"source":"github:acme/tool#v1","autoload":true},
    `+strconv.Quote(storedLocal)+`
  ]
}`)
	input := mustOrderInput(
		t,
		observepipackage.SettingsInput{
			ProjectRoot: root,
			Scope:       target.ScopeProject,
		},
		root,
		target.ScopeProject,
		[]orderSpec{
			{id: "local", source: localSource},
			{id: "git", source: "github:acme/tool#v1"},
			{id: "npm", source: "npm:@acme/tool@1"},
		},
	)

	observation, err := readFixtureOrder(input)
	if err != nil {
		t.Fatalf("ReadOrder: %v", err)
	}
	candidate := completedOrder(t, observation).Content()
	want := `{
  "packages": [
    ` + strconv.Quote(storedLocal) + `,
    {"source":"github:acme/tool#v1","autoload":true},
    "npm:@acme/tool@1"
  ]
}`
	if string(candidate) != want {
		t.Fatalf("candidate = %q, want %q", candidate, want)
	}
}

func TestReadOrderProjectsConstraintToOnlyPresentManagedMembers(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".pi", "settings.json")
	writeSettings(t, path, `{"packages":["npm:c@1","npm:foreign@1","npm:a@1"]}`)
	input := mustOrderInput(
		t,
		observepipackage.SettingsInput{
			ProjectRoot: root,
			Scope:       target.ScopeProject,
		},
		root,
		target.ScopeProject,
		[]orderSpec{
			{id: "a", source: "npm:a@1"},
			{id: "b", source: "npm:b@1"},
			{id: "c", source: "npm:c@1"},
		},
	)

	observation, err := readFixtureOrder(input)
	if err != nil {
		t.Fatalf("ReadOrder: %v", err)
	}
	candidate := completedOrder(t, observation).Content()
	if got := decodePackageStrings(t, candidate); !slices.Equal(
		got,
		[]string{"npm:a@1", "npm:foreign@1", "npm:c@1"},
	) {
		t.Fatalf("projected packages = %v", got)
	}
}

func TestReadOrderKeepsZeroAndSingleManagedSequencesStable(t *testing.T) {
	tests := []struct {
		name     string
		packages string
	}{
		{name: "empty", packages: `[]`},
		{name: "one managed among foreign", packages: `["npm:foreign@1","npm:a@1"]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			content := `{"packages":` + test.packages + `,"retained":-0}`
			writeSettings(t, filepath.Join(root, ".pi", "settings.json"), content)
			input := mustOrderInput(
				t,
				observepipackage.SettingsInput{
					ProjectRoot: root,
					Scope:       target.ScopeProject,
				},
				root,
				target.ScopeProject,
				[]orderSpec{{id: "a", source: "npm:a@1"}},
			)

			observation, err := readFixtureOrder(input)
			if err != nil {
				t.Fatalf("ReadOrder: %v", err)
			}
			candidate := completedOrder(t, observation).Content()
			changes := observation.SelectedSequence().PrecedenceChanges()
			if observation.SelectedSequence().Changed() || string(candidate) != content ||
				len(changes) != 0 {
				t.Fatalf(
					"stable order = changed:%t candidate:%q risks:%v",
					observation.SelectedSequence().Changed(),
					candidate,
					changes,
				)
			}
		})
	}
}

func TestReadOrderRejectsIncoherentConstraintAndRelationSelection(t *testing.T) {
	root := t.TempDir()
	writeSettings(t, filepath.Join(root, ".pi", "settings.json"), `{"packages":["npm:a@1"]}`)
	valid := mustOrderInput(
		t,
		observepipackage.SettingsInput{
			ProjectRoot: root,
			Scope:       target.ScopeProject,
		},
		root,
		target.ScopeProject,
		[]orderSpec{{id: "a", source: "npm:a@1"}},
	)
	other := mustOrderInput(
		t,
		valid.Settings,
		root,
		target.ScopeProject,
		[]orderSpec{{id: "b", source: "npm:b@1"}},
	)

	missing := valid
	missing.Relations = nil
	duplicate := valid
	duplicate.Relations = append(
		append([]observerelation.CorrelationKey(nil), valid.Relations...),
		valid.Relations[0],
	)
	extra := valid
	extra.Relations = append(
		append([]observerelation.CorrelationKey(nil), valid.Relations...),
		other.Relations[0],
	)
	mismatched := valid
	wrongIdentity, err := hostrelation.NewHostLoadIdentity("npm:other")
	if err != nil {
		t.Fatal(err)
	}
	wrongMember, err := hostrelation.NewRelationOrderMember(
		valid.Constraint.Members()[0].Subject(),
		wrongIdentity,
	)
	if err != nil {
		t.Fatal(err)
	}
	mismatched.Constraint, err = hostrelation.NewRelationOrderConstraint(
		valid.Constraint.ClassID(),
		valid.Constraint.MemberIdentityContract(),
		valid.Constraint.RuntimeMeaning(),
		[]hostrelation.RelationOrderMember{wrongMember},
	)
	if err != nil {
		t.Fatal(err)
	}
	wrongClass := valid
	classID, err := hostrelation.NewOrderClassID("extension:pi:forged:packages")
	if err != nil {
		t.Fatal(err)
	}
	wrongClass.Constraint, err = hostrelation.NewRelationOrderConstraint(
		classID,
		valid.Constraint.MemberIdentityContract(),
		valid.Constraint.RuntimeMeaning(),
		valid.Constraint.Members(),
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name  string
		input settingsOrderFixture
	}{
		{name: "missing relation", input: missing},
		{name: "duplicate relation", input: duplicate},
		{name: "extra relation", input: extra},
		{name: "mismatched load identity", input: mismatched},
		{name: "wrong profile class", input: wrongClass},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := readFixtureOrder(test.input); err == nil {
				t.Fatal("ReadOrder accepted incoherent order input")
			}
		})
	}
}

func TestReadOrderExhaustiveSmallSequencesPreserveFixedSlotsAndIdempotency(t *testing.T) {
	const (
		a = "npm:a@1"
		b = "npm:b@1"
		x = "npm:x@1"
		y = "npm:y@1"
	)
	root := t.TempDir()
	settingsPath := filepath.Join(root, ".pi", "settings.json")
	for _, physical := range permutations([]string{a, b, x, y}) {
		for _, desired := range [][]orderSpec{
			{{id: "a", source: a}, {id: "b", source: b}},
			{{id: "b", source: b}, {id: "a", source: a}},
		} {
			content, err := json.Marshal(map[string]any{
				"packages": physical,
				"unknown":  []string{"retained"},
			})
			if err != nil {
				t.Fatal(err)
			}
			writeSettingsBytes(t, settingsPath, content)
			input := mustOrderInput(
				t,
				observepipackage.SettingsInput{
					ProjectRoot: root,
					Scope:       target.ScopeProject,
				},
				root,
				target.ScopeProject,
				desired,
			)
			observation, err := readFixtureOrder(input)
			if err != nil {
				t.Fatalf("ReadOrder physical=%v desired=%v: %v", physical, desired, err)
			}
			candidate := completedOrder(t, observation).Content()
			candidatePackages := decodePackageStrings(t, candidate)
			for index, source := range physical {
				if source == x || source == y {
					if candidatePackages[index] != source {
						t.Fatalf(
							"foreign row moved: physical=%v candidate=%v index=%d",
							physical,
							candidatePackages,
							index,
						)
					}
				}
			}
			managed := make([]string, 0, 2)
			for _, source := range candidatePackages {
				if source == a || source == b {
					managed = append(managed, source)
				}
			}
			if want := []string{desired[0].source, desired[1].source}; !slices.Equal(managed, want) {
				t.Fatalf("managed order = %v, want %v", managed, want)
			}

			writeSettingsBytes(t, settingsPath, candidate)
			repeated, err := readFixtureOrder(input)
			if err != nil {
				t.Fatalf("repeated ReadOrder: %v", err)
			}
			if repeated.SelectedSequence().Changed() || len(repeated.SelectedSequence().PrecedenceChanges()) != 0 {
				t.Fatalf("reordering did not converge: %v", candidatePackages)
			}
		}
	}
}

func mustOrderInput(
	t *testing.T,
	settings observepipackage.SettingsInput,
	commandRoot string,
	scope target.Scope,
	specs []orderSpec,
) settingsOrderFixture {
	t.Helper()
	capability, admitted := profile.Profile(target.TargetPi).ExtensionOrder(
		desiredextension.CarrierPiPackage,
		scope,
	)
	if !admitted {
		t.Fatalf("Pi %s order capability is absent", scope)
	}
	members := make([]hostrelation.RelationOrderMember, 0, len(specs))
	home, err := os.UserHomeDir()
	if err != nil {
		home = commandRoot
	}
	ctx, err := extensiontopology.NewLocalSourceContext(commandRoot, home)
	if err != nil {
		t.Fatal(err)
	}
	relations := make([]observerelation.CorrelationKey, 0, len(specs))
	for _, spec := range specs {
		subject, err := topology.NewSubjectID(
			topology.SubjectHostRelation,
			"pi.package-carrier",
			spec.id,
		)
		if err != nil {
			t.Fatal(err)
		}
		subjectKey, err := hostrelation.NewSubjectKey(spec.source)
		if err != nil {
			t.Fatal(err)
		}
		managedKey, err := hostrelation.NewManagedInstanceKey("host-relation:v1:" + spec.id)
		if err != nil {
			t.Fatal(err)
		}
		expected, err := hostrelation.NewExpectedRelation(subjectKey, managedKey)
		if err != nil {
			t.Fatal(err)
		}
		key, err := observerelation.NewCorrelationKey(subject, expected)
		if err != nil {
			t.Fatal(err)
		}
		identity, err := observepipackage.HostLoadIdentityForInput(
			spec.source,
			commandRoot,
			scope,
		)
		if err != nil {
			t.Fatal(err)
		}
		loadIdentity, err := hostrelation.NewHostLoadIdentity(identity)
		if err != nil {
			t.Fatal(err)
		}
		member, err := hostrelation.NewRelationOrderMember(subject, loadIdentity)
		if err != nil {
			t.Fatal(err)
		}
		relations = append(relations, key)
		members = append(members, member)
	}
	constraint, err := hostrelation.NewRelationOrderConstraint(
		capability.ClassID(),
		capability.MemberIdentityContract(),
		capability.RuntimeMeaning(),
		members,
	)
	if err != nil {
		t.Fatal(err)
	}
	return settingsOrderFixture{Settings: settings, LoadedOrderInput: piorder.LoadedOrderInput{
		Scope: scope, Capability: capability, CommandContext: ctx, Constraint: constraint, Relations: relations,
	}}
}

func decodePackageStrings(t *testing.T, content []byte) []string {
	t.Helper()
	var document struct {
		Packages []string `json:"packages"`
	}
	if err := json.Unmarshal(content, &document); err != nil {
		t.Fatal(err)
	}
	return document.Packages
}

func completedOrder(t *testing.T, observation piorder.OrderObservation) aggregate.Document {
	t.Helper()
	edit, err := selecteddoc.NewPiDocumentEdit(observation)
	if err != nil {
		t.Fatal(err)
	}
	limits := configdocument.Limits{MaximumBytes: piorder.MaximumSettingsBytes, MaximumDepth: 64}
	completed, err := selecteddoc.CompleteSelectedImage(t.Context(), edit.Original(), limits, nil, []selecteddoc.SelectedDocumentEdit{edit})
	if err != nil {
		t.Fatal(err)
	}
	return completed.Expected()
}

func permutations(values []string) [][]string {
	if len(values) == 0 {
		return [][]string{{}}
	}
	result := make([][]string, 0)
	for index, value := range values {
		rest := append([]string(nil), values[:index]...)
		rest = append(rest, values[index+1:]...)
		for _, suffix := range permutations(rest) {
			result = append(result, append([]string{value}, suffix...))
		}
	}
	return result
}
