package hookcodec_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
)

func TestCompareHandlerRequiresIndependentIdentity(t *testing.T) {
	placement, codec, selection := hookCodecFixture(t)
	recorded := oneHook(t, placement, "Stop", "", "recorded")
	desired := oneHook(t, placement, "Stop", "", "locked")
	peer := oneHook(t, placement, "Stop", "", "peer")
	for _, test := range []struct {
		name, handlers string
		peers          []aggregate.ManagedContribution
		want           hookcodec.HandlerObservation
	}{
		{"exact plus unrelated", `{"type":"command","command":"recorded"},{"type":"command","command":"unmanaged"}`, nil, hookcodec.HandlerExact},
		{"exact recorded peer excludes sole candidate", `{"type":"command","command":"peer"}`, []aggregate.ManagedContribution{peer}, hookcodec.HandlerAbsent},
		{"one edited candidate", `{"type":"command","command":"edited"}`, nil, hookcodec.HandlerUnresolved},
		{"desired content is not identity", `{"type":"command","command":"locked"}`, nil, hookcodec.HandlerUnresolved},
		{"two identical candidates", `{"type":"command","command":"recorded"},{"type":"command","command":"recorded"}`, nil, hookcodec.HandlerUnresolved},
		{"indistinguishable recorded peer", `{"type":"command","command":"recorded"}`, []aggregate.ManagedContribution{recorded}, hookcodec.HandlerUnresolved},
		{"one extra duplicate of a peer", `{"type":"command","command":"peer"},{"type":"command","command":"peer"}`, []aggregate.ManagedContribution{peer}, hookcodec.HandlerUnresolved},
	} {
		t.Run(test.name, func(t *testing.T) {
			document := hookDoc(`{"hooks":{"Stop":[{"hooks":[` + test.handlers + `]}]}}`)
			before, failure := codec.Read(document, selection)
			if failure != nil {
				t.Fatal(failure)
			}
			got, err := hookcodec.CompareHandler(before.States()[0], recorded, desired, test.peers)
			if err != nil || got.Before != test.want || got.Desired != desired.CanonicalContribution() ||
				got.MatchesDesired || got.DesiredMatchesRecorded || (got.Actual != "") != (test.want == hookcodec.HandlerExact) {
				t.Fatalf("comparison = %+v, %v; want %s with only qualified selected detail", got, err, test.want)
			}
			if test.want == hookcodec.HandlerUnresolved {
				if _, err := hookcodec.PlanHandlerReplacement(document, recorded, desired, test.peers); !errors.Is(err, hookcodec.ErrHandlerUnresolved) {
					t.Fatalf("unresolved preview error = %v", err)
				}
			}
		})
	}
	movedEdited := hookDoc(`{"hooks":{"PreToolUse":[{"matcher":"new","hooks":[{"type":"command","command":"recorded"}]}]}}`)
	if _, err := hookcodec.PlanHandlerReplacement(movedEdited, recorded, desired, nil); !errors.Is(err, hookcodec.ErrHandlerUnresolved) {
		t.Fatalf("edited event+matcher was treated as proven absence: %v", err)
	}
}

func TestHandlerReplacementPreservesFreshPeersAndDisplacedLiteral(t *testing.T) {
	placement, _, _ := hookCodecFixture(t)
	recorded := oneHook(t, placement, "Stop", "", "recorded")
	desired := oneHook(t, placement, "Stop", "", "locked")
	const old = `{"timeout":0,"command":"recorded", "type":"command"}`
	const before = `{"native":1e+02,"hooks":{"Stop":[{"hooks":[{"type":"command","command":"left"},` + old + `,{"type":"command","command":"right"}]},{"hooks":[{"type":"command","command":"other group"}]}]}}`
	plan := hookPlan(t, hookDoc(before), recorded, desired)
	fresh := strings.Replace(before, `"command":"left"`, `"command":"fresh peer"`, 1)
	patched, proof, err := plan.Patch(hookDoc(fresh))
	if err != nil || proof == nil {
		t.Fatalf("Patch: %v", err)
	}
	want := strings.Replace(fresh, old, `{"type":"command","command":"locked"}`, 1)
	assertHookDocument(t, patched, want)
	recovery := roundTripHookCompensation(t, proof, recorded.Contract())
	afterPeerEdit := strings.Replace(want, `"command":"right"`, `"command":"latest right"`, 1)
	restored, err := recovery.Restore(hookDoc(afterPeerEdit), recorded.Contract())
	if err != nil {
		t.Fatal(err)
	}
	wantRestored := strings.Replace(afterPeerEdit, `{"type":"command","command":"locked"}`, old, 1)
	assertHookDocument(t, restored, wantRestored)
	stable, err := recovery.Restore(restored, recorded.Contract())
	if err != nil {
		t.Fatal(err)
	}
	assertHookDocument(t, stable, wantRestored)
	if _, _, err := plan.Patch(hookDoc(strings.Replace(fresh, "recorded", "late selected edit", 1))); !errors.Is(err, hookcodec.ErrHandlerStale) {
		t.Fatalf("late selected edit error = %v", err)
	}
	if _, err := recovery.Restore(hookDoc(strings.Replace(afterPeerEdit, "locked", "edited desired", 1)), recorded.Contract()); !errors.Is(err, hookcodec.ErrHandlerUnresolved) {
		t.Fatalf("unknown recovery state error = %v", err)
	}
	if _, _, err := plan.Patch(hookDoc(strings.Replace(fresh, "fresh peer", "locked", 1))); !errors.Is(err, hookcodec.ErrHandlerUnresolved) {
		t.Fatalf("late desired collision error = %v", err)
	}
}

func TestHandlerReplacementMovesEventAndMatcherWithoutMovingPeers(t *testing.T) {
	placement, _, _ := hookCodecFixture(t)
	recorded := oneHook(t, placement, "PreToolUse", "read", "recorded")
	for _, test := range []struct{ event, name string }{{"PreToolUse", "matcher"}, {"Stop", "event"}} {
		t.Run(test.name, func(t *testing.T) {
			desired := oneHook(t, placement, test.event, "write", "locked")
			const before = `{"hooks":{"PreToolUse":[{"matcher":"read","hooks":[{"type":"command","command":"left"},{"type":"command","command":"recorded"},{"type":"command","command":"right"}]},{"matcher":"write","hooks":[{"type":"command","command":"existing"}]}]}}`
			plan := hookPlan(t, hookDoc(before), recorded, desired)
			patched, proof, err := plan.Patch(hookDoc(before))
			if err != nil || proof == nil {
				t.Fatalf("Patch: %v", err)
			}
			withoutOld := strings.Replace(before, `{"type":"command","command":"recorded"},`, "", 1)
			const inserted = `{"matcher":"write","hooks":[{"type":"command","command":"locked"}]}`
			var want string
			if test.event == "Stop" {
				want = strings.TrimSuffix(withoutOld, `}}`) + `,"Stop":[` + inserted + `]}}`
			} else {
				want = strings.TrimSuffix(withoutOld, `]}}`) + `,` + inserted + `]}}`
			}
			assertHookDocument(t, patched, want)
			fresh := hookDoc(strings.Replace(want, `"command":"right"`, `"command":"right edited"`, 1))
			result, err := proof.Restore(fresh, recorded.Contract())
			if err != nil {
				t.Fatal(err)
			}
			assertHookDocument(t, result, strings.Replace(before, `"command":"right"`, `"command":"right edited"`, 1))
			if _, err := proof.Restore(hookDoc(strings.Replace(string(fresh.Content()), `"command":"left"`, `"command":"left edited"`, 1)), recorded.Contract()); !errors.Is(err, hookcodec.ErrHandlerUnresolved) {
				t.Fatalf("lost insertion anchors error = %v", err)
			}
		})
	}
}

func TestHandlerReplacementCompensatesOnlyNewStructuralParents(t *testing.T) {
	placement, _, _ := hookCodecFixture(t)
	selected := oneHook(t, placement, "Stop", "", "restored")
	for _, source := range []aggregate.Document{
		aggregate.AbsentDocument(),
		hookDoc(`{"other":1}`),
		hookDoc(`{"hooks":{}}`),
		hookDoc(`{"hooks":{"Stop":[]}}`),
	} {
		plan := hookPlan(t, source, selected, selected)
		if plan.Comparison().Before != hookcodec.HandlerAbsent {
			t.Fatalf("missing handler not identified in %q", source.Content())
		}
		patched, proof, err := plan.Patch(source)
		if err != nil || proof == nil {
			t.Fatalf("Patch(%q): %v", source.Content(), err)
		}
		restored, err := proof.Restore(patched, selected.Contract())
		if err != nil || !bytes.Equal(restored.Content(), source.Content()) || restored.Exists() != source.Exists() {
			t.Fatalf("Restore(%q) = %q, %v", source.Content(), restored.Content(), err)
		}
		const hostNeighbor = `,{"type":"command","command":"new neighbor"}`
		fresh := hookDoc(strings.Replace(string(patched.Content()), `"command":"restored"}]`, `"command":"restored"}`+hostNeighbor+`]`, 1))
		restored, err = proof.Restore(fresh, selected.Contract())
		if err != nil || !strings.Contains(string(restored.Content()), "new neighbor") || strings.Contains(string(restored.Content()), `"restored"`) {
			t.Fatalf("Restore with host-added peer lost the peer: %q, %v", restored.Content(), err)
		}
	}
	if _, err := hookcodec.PlanHandlerReplacement(hookDoc(`{"hooks":{"Stop":null}}`), selected, selected, nil); err == nil {
		t.Fatal("unsupported empty event shape admitted")
	}
	current := hookDoc(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"restored"}]}]}}`)
	plan := hookPlan(t, current, selected, selected)
	if patched, proof, err := plan.Patch(current); err != nil || proof != nil || !bytes.Equal(patched.Content(), current.Content()) {
		t.Fatalf("exact no-op rewrote or required compensation: %v", err)
	}
}

func TestHandlerReplacementAbsenceRequiresRecordedPeersOnRestart(t *testing.T) {
	placement, _, _ := hookCodecFixture(t)
	selected := oneHook(t, placement, "Stop", "", "selected")
	peer := oneHook(t, placement, "Stop", "", "peer")
	const source = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"peer"}]}]}}`
	plan, err := hookcodec.PlanHandlerReplacement(hookDoc(source), selected, selected, []aggregate.ManagedContribution{peer})
	if err != nil {
		t.Fatal(err)
	}
	patched, proof, err := plan.Patch(hookDoc(source))
	if err != nil || proof == nil {
		t.Fatalf("Patch: %v", err)
	}
	before, err := roundTripHookCompensation(t, proof, selected.Contract()).Restore(hookDoc(source), selected.Contract())
	if err != nil {
		t.Fatal(err)
	}
	assertHookDocument(t, before, source)
	fresh := hookDoc(strings.Replace(string(patched.Content()), `"command":"peer"`, `"command":"fresh peer"`, 1))
	restored, err := proof.Restore(fresh, selected.Contract())
	if err != nil {
		t.Fatal(err)
	}
	assertHookDocument(t, restored, strings.Replace(source, `"command":"peer"`, `"command":"fresh peer"`, 1))
	if _, err := proof.Restore(hookDoc(strings.Replace(source, `"command":"peer"`, `"command":"possibly selected"`, 1)), selected.Contract()); !errors.Is(err, hookcodec.ErrHandlerUnresolved) {
		t.Fatalf("a fresh unrecognized candidate is not proven absence: %v", err)
	}
}

func TestHandlerReplacementRejectsAmbiguousCompensationSlot(t *testing.T) {
	placement, _, _ := hookCodecFixture(t)
	recorded := oneHook(t, placement, "Stop", "", "recorded")
	desired := oneHook(t, placement, "PreToolUse", "", "locked")
	const peer = `{"hooks":[{"type":"command","command":"peer"}]}`
	const old = `{"hooks":[{"type":"command","command":"recorded"}]}`
	original := hookDoc(`{"hooks":{"Stop":[` + peer + `,` + old + `,` + peer + `,` + peer + `]}}`)
	if _, err := hookcodec.PlanHandlerReplacement(original, recorded, desired, nil); !errors.Is(err, hookcodec.ErrHandlerUnresolved) {
		t.Fatalf("indistinguishable compensation slots should refuse forward preview; got %v", err)
	}
}

func oneHook(t *testing.T, placement aggregate.HookPlacement, event, matcher, command string) aggregate.ManagedContribution {
	t.Helper()
	return hookContributionSet(t, placement, hookContributionSpec{name: "single", event: event, matcher: matcher, command: command}).Contributions()[0].Contribution()
}

func hookDoc(content string) aggregate.Document { return aggregate.ExistingDocument([]byte(content)) }

func hookPlan(t *testing.T, document aggregate.Document, old, desired aggregate.ManagedContribution) hookcodec.HandlerReplacement {
	t.Helper()
	plan, err := hookcodec.PlanHandlerReplacement(document, old, desired, nil)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func assertHookDocument(t *testing.T, document aggregate.Document, want string) {
	t.Helper()
	if !document.Exists() || string(document.Content()) != want {
		t.Fatalf("document = %s, want %s", document.Content(), want)
	}
}

func roundTripHookCompensation(t *testing.T, proof *hookcodec.HandlerCompensation, contract aggregate.ProjectionContract) hookcodec.HandlerCompensation {
	t.Helper()
	raw, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	var replay hookcodec.HandlerCompensation
	if err := json.Unmarshal(raw, &replay); err != nil {
		t.Fatal(err)
	}
	if err := replay.Validate(contract); err != nil {
		t.Fatal(err)
	}
	return replay
}
