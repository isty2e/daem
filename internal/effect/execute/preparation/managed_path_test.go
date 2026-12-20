package preparation

import (
	"os"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/payload"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/outputtest"
)

func executablePath(t *testing.T, input reconcile.ManagedPathDecisionInput) ManagedPathEffect {
	t.Helper()
	decision, err := reconcile.NewManagedPathDecision(input)
	if err != nil {
		t.Fatal(err)
	}
	effects, err := ManagedPathEffects([]reconcile.ManagedPathDecision{decision})
	if err != nil || len(effects) != 1 {
		t.Fatalf("expected one executable decision, got %d: %v", len(effects), err)
	}
	return effects[0]
}

func TestManagedPathEffectChecksCurrentEvidence(t *testing.T) {
	previous := testManagedPathEffectState(t, "oracle", outputtest.Parse(t, ".agents/skills/oracle"))
	base := reconcile.ManagedPathDecisionInput{
		Kind: reconcile.ManagedPathReplace, Reason: reconcile.ReasonContentChanged,
		Subject: previous.Subject(), ConsumerTargets: previous.ConsumerTargets(),
		Scope: previous.Scope(), Destination: previous.Destination(),
		DesiredHash: testArtifactHash("new"), LiveHash: previous.ContentHash(),
		ContentKind: previous.ContentKind(), PermissionPolicy: previous.PermissionPolicy(), Previous: &previous,
	}
	executablePath(t, base)
	for name, change := range map[string]func(*reconcile.ManagedPathDecisionInput){
		"replace without live hash": func(in *reconcile.ManagedPathDecisionInput) { in.LiveHash = "" },
		"record without live hash":  func(in *reconcile.ManagedPathDecisionInput) { in.Kind = reconcile.ManagedPathRecord; in.LiveHash = "" },
		"malformed desired hash":    func(in *reconcile.ManagedPathDecisionInput) { in.DesiredHash = "sha256:short" },
		"malformed live hash": func(in *reconcile.ManagedPathDecisionInput) {
			in.LiveHash = artifact.ContentHash("sha512:" + strings.Repeat("a", 64))
		},
		"unsorted consumers": func(in *reconcile.ManagedPathDecisionInput) {
			in.ConsumerTargets = []target.Target{target.TargetOpenCode, target.TargetCodex}
		},
	} {
		in := base
		change(&in)
		decision, err := reconcile.NewManagedPathDecision(in)
		if err == nil {
			if _, err = ManagedPathEffects([]reconcile.ManagedPathDecision{decision}); err == nil {
				t.Errorf("accepted %s", name)
			}
		}
	}
	base.Destination = outputtest.Parse(t, ".agents/skills-v2/oracle")
	base.LiveHash = ""
	executablePath(t, base)
}

func TestManagedPathEffectCorrelatesCrossPlacementRelocation(t *testing.T) {
	previous := testManagedPathEffectStateAt(t, "oracle", "skill.project.opencode", []target.Target{target.TargetOpenCode}, outputtest.Parse(t, ".opencode/skills/oracle"))
	nextSubject := testManagedPathEffectSubject(t, "oracle", "skill.project.agents")
	input := reconcile.ManagedPathDecisionInput{
		Kind: reconcile.ManagedPathReplace, Reason: reconcile.ReasonContentChanged,
		Subject: nextSubject, ConsumerTargets: previous.ConsumerTargets(), Scope: previous.Scope(),
		Destination: outputtest.Parse(t, ".agents/skills/oracle"), DesiredHash: testArtifactHash("new"),
		ContentKind: previous.ContentKind(), PermissionPolicy: previous.PermissionPolicy(), Previous: &previous,
	}
	for name, change := range map[string]func(*reconcile.ManagedPathDecisionInput){
		"different entity": func(in *reconcile.ManagedPathDecisionInput) {
			in.Subject = testManagedPathEffectSubject(t, "review", "skill.project.agents")
		},
		"different consumers":    func(in *reconcile.ManagedPathDecisionInput) { in.ConsumerTargets = []target.Target{target.TargetCodex} },
		"same physical location": func(in *reconcile.ManagedPathDecisionInput) { in.Destination = previous.Destination() },
		"different content kind": func(in *reconcile.ManagedPathDecisionInput) {
			in.ContentKind = realization.PathProjectionFile
			in.PermissionPolicy = realization.PathPermissionsExact
			in.DesiredFileMode = 0o600
		},
	} {
		in := input
		change(&in)
		if _, err := reconcile.NewManagedPathDecision(in); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	effects := []ManagedPathEffect{executablePath(t, input)}
	mutations, err := ManagedPathJournalMutations(effects)
	if err != nil || len(mutations) != 2 || mutations[0].Kind() != journalrecord.CaptureCreate || mutations[0].Subject() != nextSubject ||
		mutations[1].Kind() != journalrecord.CaptureRemove || mutations[1].Subject() != previous.Subject() {
		t.Fatalf("expected creation and departure, got %+v: %v", mutations, err)
	}
	current, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{previous}})
	if err != nil {
		t.Fatal(err)
	}
	next, err := AfterManagedPaths(current, effects)
	if err != nil {
		t.Fatal(err)
	}
	if states := next.ManagedPaths(); len(states) != 1 || states[0].Subject() != nextSubject ||
		states[0].Destination() != input.Destination || states[0].ContentHash() != input.DesiredHash {
		t.Fatalf("unexpected relocation state: %+v", states)
	}
}

func TestManagedPathEffectValidatesExactModeWithoutFamilyAssumptions(t *testing.T) {
	id, err := entity.New(entity.KindExtension, "future-exact")
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.Subject(id, "future.project.exact")
	if err != nil {
		t.Fatal(err)
	}
	base := reconcile.ManagedPathDecisionInput{
		Kind: reconcile.ManagedPathCreate, Reason: reconcile.ReasonMissingOutput,
		Subject: subject, ConsumerTargets: []target.Target{target.TargetCodex},
		Scope: target.ScopeProject, Destination: outputtest.Parse(t, ".daem/future-exact"),
		DesiredHash: testArtifactHash("future"), ContentKind: realization.PathProjectionFile,
	}
	for _, test := range []struct {
		name    string
		policy  realization.PathPermissionPolicy
		mode    os.FileMode
		wantErr string
	}{
		{name: "exact zero", policy: realization.PathPermissionsExact, mode: 0},
		{name: "exact 0640", policy: realization.PathPermissionsExact, mode: 0o640},
		{name: "exact 0750", policy: realization.PathPermissionsExact, mode: 0o750},
		{name: "exact type bits", policy: realization.PathPermissionsExact, mode: os.ModeSetuid | 0o700, wantErr: "permission bits only"},
		{name: "class noncanonical", policy: realization.PathPermissionsExecutableClass, mode: 0o640, wantErr: "canonical publish mode"},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := base
			input.PermissionPolicy, input.DesiredFileMode = test.policy, test.mode
			decision, err := reconcile.NewManagedPathDecision(input)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ManagedPathEffects([]reconcile.ManagedPathDecision{decision})
			if test.wantErr == "" {
				if err != nil {
					t.Fatalf("validate returned error: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("validate error = %v, want %q", err, test.wantErr)
			}
		})
	}
}

func TestManagedPathPayloadRejectsContentVariantAndExactModeMismatch(t *testing.T) {
	previous := testExactManagedPathEffectState(t)
	view, err := access.OpenView(t.TempDir())
	if err != nil {
		t.Fatalf("OpenView returned error: %v", err)
	}
	directoryHash, err := view.Hash(t.Context())
	if err != nil {
		t.Fatalf("View.Hash returned error: %v", err)
	}
	directoryIdentity, err := artifact.NewExactIdentity(
		"test:payload-variant",
		"",
		artifact.ArtifactKindDirectory,
		directoryHash,
	)
	if err != nil {
		t.Fatalf("NewExactIdentity returned error: %v", err)
	}
	directoryPayload, err := payload.NewDirectoryPayload(
		t.Context(),
		previous.Subject(),
		directoryIdentity,
		view,
	)
	if err != nil {
		t.Fatalf("NewDirectoryPayload returned error: %v", err)
	}
	filePayload, err := payload.NewFilePayload(previous.Subject(), []byte("file"), 0o600)
	if err != nil {
		t.Fatalf("NewFilePayload returned error: %v", err)
	}

	for _, test := range []struct {
		name    string
		kind    realization.PathProjectionContentKind
		mode    os.FileMode
		value   payload.Payload
		wantErr string
	}{
		{"directory for file", realization.PathProjectionFile, 0o600, directoryPayload, "non-file payload"},
		{"file for directory", realization.PathProjectionDirectory, 0, filePayload, "non-directory payload"},
		{"wrong mode", realization.PathProjectionFile, 0o640, filePayload, "payload mode 0600 does not match planned mode 0640"},
	} {
		t.Run(test.name, func(t *testing.T) {
			set, err := payload.NewPayloadSet([]payload.Payload{test.value}, nil)
			if err != nil {
				t.Fatal(err)
			}
			policy := realization.PathPermissionsExact
			if test.kind == realization.PathProjectionDirectory {
				policy = realization.PathPermissionsNone
			}
			effect := executablePath(t, reconcile.ManagedPathDecisionInput{
				Kind: reconcile.ManagedPathCreate, Reason: reconcile.ReasonMissingOutput, Subject: previous.Subject(),
				Scope: previous.Scope(), ConsumerTargets: previous.ConsumerTargets(), Destination: previous.Destination(),
				DesiredHash: test.value.Hash(), ContentKind: test.kind, PermissionPolicy: policy, DesiredFileMode: test.mode,
			})
			if _, err := ManagedPathPayload(effect, set); err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("managedPathPayload error = %v, want containing %q", err, test.wantErr)
			}
		})
	}
}

func TestManagedPathEffectCorrelatesRecordAndRemoveHashesIndependentlyOfMode(t *testing.T) {
	previous := testExactManagedPathEffectState(t)
	for _, kind := range []reconcile.ManagedPathDecisionKind{reconcile.ManagedPathRecord, reconcile.ManagedPathRemove} {
		input := reconcile.ManagedPathDecisionInput{
			Kind: kind, Subject: previous.Subject(), Scope: previous.Scope(), Destination: previous.Destination(),
			LiveHash: previous.ContentHash(), LiveFileMode: 0o755, ContentKind: previous.ContentKind(), PermissionPolicy: previous.PermissionPolicy(),
		}
		if kind == reconcile.ManagedPathRecord {
			input.Reason, input.ConsumerTargets = reconcile.ReasonStateStale, previous.ConsumerTargets()
			input.DesiredHash, input.DesiredFileMode = previous.ContentHash(), 0o700
		} else {
			input.Reason, input.Previous = reconcile.ReasonRemovedFromManifest, &previous
		}
		executablePath(t, input)
		input.LiveHash = testArtifactHash("foreign")
		decision, err := reconcile.NewManagedPathDecision(input)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ManagedPathEffects([]reconcile.ManagedPathDecision{decision}); err == nil {
			t.Errorf("%s admitted an unrelated live hash", kind)
		}
	}
}

func testExactManagedPathEffectState(t *testing.T) durable.ManagedPathState {
	t.Helper()
	id, err := entity.New(entity.KindHookAsset, "guard")
	if err != nil {
		t.Fatal(err)
	}
	placement, err := profile.HookAssetPlacementFor(target.ScopeProject, []target.Target{target.TargetCodex})
	if err != nil {
		t.Fatal(err)
	}
	subject, err := topologyprojection.Subject(id, placement.ID())
	if err != nil {
		t.Fatal(err)
	}
	state, err := durable.NewManagedPathState(
		subject,
		[]target.Target{target.TargetCodex},
		target.ScopeProject,
		outputtest.Parse(t, ".daem/hook-assets/guard/sha256-test/asset"),
		testArtifactHash("current"),
		realization.PathProjectionFile,
		realization.PathPermissionsExact,
		0o700,
	)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func testManagedPathEffectState(t *testing.T, name string, destination output.Destination) durable.ManagedPathState {
	t.Helper()
	return testManagedPathEffectStateAt(
		t,
		name,
		"skill.project.agents",
		[]target.Target{target.TargetCodex},
		destination,
	)
}

func testManagedPathEffectStateAt(
	t *testing.T,
	name string,
	placementID string,
	consumers []target.Target,
	destination output.Destination,
) durable.ManagedPathState {
	t.Helper()
	subject := testManagedPathEffectSubject(t, name, placementID)
	state, err := durable.NewManagedPathState(
		subject,
		consumers,
		target.ScopeProject,
		destination,
		testArtifactHash("old"),
		realization.PathProjectionDirectory,
		realization.PathPermissionsNone,
		0,
	)
	if err != nil {
		t.Fatalf("NewManagedPathState returned error: %v", err)
	}
	return state
}

func testManagedPathEffectSubject(t *testing.T, name string, placementID string) topology.SubjectID {
	t.Helper()
	id, err := entity.New(entity.KindSkill, name)
	if err != nil {
		t.Fatalf("entity.New returned error: %v", err)
	}
	subject, err := topologyprojection.Subject(id, placementID)
	if err != nil {
		t.Fatalf("projection.Subject returned error: %v", err)
	}
	return subject
}
