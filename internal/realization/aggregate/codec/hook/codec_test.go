package hookcodec_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/encoding/hookdocument"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/aggregate/codec"
	"github.com/isty2e/daem/internal/realization/aggregate/codec/hook"
	"github.com/isty2e/daem/internal/realization/aggregate/hook"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	testscale "github.com/isty2e/daem/test/scale"
)

func TestHookCodecPreservesUnselectedNativeContentAndNoopBytes(t *testing.T) {
	for _, placement := range aggregate.ImplementedHookPlacements() {
		t.Run(string(placement.ID()), func(t *testing.T) {
			codec, found := hookcodec.For(placement.CodecContractID())
			if !found {
				t.Fatal("hook placement has no codec")
			}
			desired := hookContributionSet(
				t, placement,
				hookContributionSpec{name: "stop", event: "Stop", command: "updated"},
				hookContributionSpec{name: "keep", event: "PreToolUse", matcher: "Write", command: "keep"},
			)
			selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{desired.Contributions()[0].Contribution().Contract()})
			if err != nil {
				t.Fatal(err)
			}
			foreign := `"foreign" : [1e+02,{"token":"\u0061"}]`
			unchangedEvent := `"PreToolUse" : [{"matcher":"Write","hooks":[{"type":"command","command":"keep"}]}]`
			original := aggregate.ExistingDocument([]byte(`{` + foreign + `,"hooks":{` + unchangedEvent + `,"Stop":[{"hooks":[{"type":"command","command":"original"}]}]}}`))
			before, failure := codec.Read(original, selection)
			if failure != nil {
				t.Fatal(failure)
			}
			rendered := renderHookSet(t, codec, selection, original, desired)
			restored, failure := codec.Restore(rendered, before)
			if failure != nil {
				t.Fatal(failure)
			}
			for _, document := range []aggregate.Document{rendered, restored.Document()} {
				if !strings.Contains(string(document.Content()), foreign) || !strings.Contains(string(document.Content()), unchangedEvent) {
					t.Fatalf("hook edit rewrote unchanged native content: %s", document.Content())
				}
			}
			readBack, failure := codec.Read(restored.Document(), selection)
			if failure != nil || !readBack.Equal(before) {
				t.Fatal("hook restoration did not recover its selected baseline", failure)
			}
			stable := renderHookSet(t, codec, selection, rendered, desired)
			if !bytes.Equal(stable.Content(), rendered.Content()) {
				t.Fatal("no-op hook rendering changed native bytes")
			}
		})
	}
}

func TestHookCodecFoldsSubjectSortedContributionsAndPreservesSiblings(t *testing.T) {
	placement, codec, selection := hookCodecFixture(t)
	before, failure := codec.Read(
		aggregate.ExistingDocument([]byte(`{"env":{"TOKEN":"keep"}}`)),
		selection,
	)
	if failure != nil {
		t.Fatalf("Read: %v", failure)
	}

	desired := hookContributionSet(
		t, placement,
		hookContributionSpec{name: "zeta", event: "Stop", command: "make test"},
		hookContributionSpec{name: "alpha", event: "PreToolUse", matcher: "Write", command: "make fmt"},
	)
	intent, err := aggregate.NewProjectionIntent(before.States()[0], &desired)
	if err != nil {
		t.Fatalf("NewProjectionIntent: %v", err)
	}
	plan, err := aggregate.NewPlan(before, []aggregate.ProjectionIntent{intent})
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	rendered, failure := codec.Render(
		aggregate.ExistingDocument([]byte(`{"env":{"TOKEN":"keep"}}`)),
		plan,
	)
	if failure != nil {
		t.Fatalf("Render: %v", failure)
	}
	content := string(rendered.Document().Content())
	var host struct {
		Env   map[string]string          `json:"env"`
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(rendered.Document().Content(), &host); err != nil || host.Env["TOKEN"] != "keep" || len(host.Hooks) != 2 || host.Hooks["PreToolUse"] == nil || host.Hooks["Stop"] == nil {
		t.Fatalf("rendered hook set lost a selected event or sibling: %s (%v)", content, err)
	}
	if !rendered.Expected().States()[0].Present() {
		t.Fatal("rendered expected projection is absent")
	}

	readBack, failure := codec.Read(rendered.Document(), selection)
	if failure != nil {
		t.Fatalf("Read(rendered): %v", failure)
	}
	if readBack.States()[0].CanonicalProjection() != rendered.Expected().States()[0].CanonicalProjection() {
		t.Fatal("rendered postcondition does not match codec reread")
	}
	baseline, err := codec.CanonicalProjection(desired)
	if err != nil || baseline != readBack.States()[0].CanonicalProjection() {
		t.Fatal("hook set baseline does not match the hooks read from the rendered document", err)
	}
}

func TestHookCodecPartialAndFinalRemoval(t *testing.T) {
	placement, codec, selection := hookCodecFixture(t)
	all := hookContributionSet(
		t, placement,
		hookContributionSpec{name: "alpha", event: "Stop", command: "alpha"},
		hookContributionSpec{name: "beta", event: "Stop", command: "beta"},
	)
	document := renderHookSet(t, codec, selection, aggregate.AbsentDocument(), all)
	before, failure := codec.Read(document, selection)
	if failure != nil {
		t.Fatalf("Read: %v", failure)
	}

	one := hookContributionSet(t, placement, hookContributionSpec{name: "beta", event: "Stop", command: "beta"})
	partialIntent, err := aggregate.NewProjectionIntent(before.States()[0], &one)
	if err != nil {
		t.Fatalf("NewProjectionIntent(partial): %v", err)
	}
	partialPlan, err := aggregate.NewPlan(before, []aggregate.ProjectionIntent{partialIntent})
	if err != nil {
		t.Fatalf("NewPlan(partial): %v", err)
	}
	partial, failure := codec.Render(document, partialPlan)
	if failure != nil {
		t.Fatalf("Render(partial): %v", failure)
	}
	partialBefore, failure := codec.Read(partial.Document(), selection)
	if failure != nil {
		t.Fatalf("Read(partial): %v", failure)
	}
	occupancy, err := codec.ClassifyContributionOccupancy(partialBefore.States()[0], all)
	if err != nil {
		t.Fatal(err)
	}
	for _, contribution := range all.Contributions() {
		want := aggregate.ContributionAbsent
		if contribution.SubjectID() == one.Contributions()[0].SubjectID() {
			want = aggregate.ContributionPresent
		}
		if actual, covered := occupancy.State(contribution.SubjectID()); !covered || actual != want {
			t.Fatal("partial hook removal changed the wrong contribution", actual, covered)
		}
	}
	removeIntent, err := aggregate.NewProjectionIntent(partialBefore.States()[0], nil)
	if err != nil {
		t.Fatalf("NewProjectionIntent(remove): %v", err)
	}
	removePlan, err := aggregate.NewPlan(partialBefore, []aggregate.ProjectionIntent{removeIntent})
	if err != nil {
		t.Fatalf("NewPlan(remove): %v", err)
	}
	removed, failure := codec.Render(partial.Document(), removePlan)
	if failure != nil {
		t.Fatalf("Render(remove): %v", failure)
	}
	if removed.Document().Exists() {
		t.Fatalf("final removal retained empty document: %s", removed.Document().Content())
	}
}

func TestHookCodecObservesContributionOccupancyWithoutInventingIdentity(t *testing.T) {
	placement, codec, selection := hookCodecFixture(t)
	alpha := hookContributionSpec{name: "alpha", event: "Stop", command: "alpha"}
	beta := hookContributionSpec{name: "beta", event: "Stop", command: "beta"}
	desired := hookContributionSet(t, placement, alpha, beta)
	document := renderHookSet(
		t,
		codec,
		selection,
		aggregate.AbsentDocument(),
		hookContributionSet(t, placement, alpha),
	)
	snapshot, failure := codec.Read(document, selection)
	if failure != nil {
		t.Fatalf("Read: %v", failure)
	}
	occupancy, err := codec.ClassifyContributionOccupancy(snapshot.States()[0], desired)
	if err != nil {
		t.Fatalf("ClassifyContributionOccupancy: %v", err)
	}
	items := desired.Contributions()
	if state, covered := occupancy.State(items[0].SubjectID()); !covered || state != aggregate.ContributionPresent {
		t.Fatalf("alpha occupancy = %q covered=%t, want present", state, covered)
	}
	if state, covered := occupancy.State(items[1].SubjectID()); !covered || state != aggregate.ContributionAbsent {
		t.Fatalf("beta occupancy = %q covered=%t, want absent", state, covered)
	}

	duplicateDesired := hookContributionSet(
		t,
		placement,
		hookContributionSpec{name: "first", event: "Stop", command: "same"},
		hookContributionSpec{name: "second", event: "Stop", command: "same"},
	)
	duplicateDocument := renderHookSet(
		t,
		codec,
		selection,
		aggregate.AbsentDocument(),
		hookContributionSet(
			t,
			placement,
			hookContributionSpec{name: "physical", event: "Stop", command: "same"},
		),
	)
	duplicateSnapshot, failure := codec.Read(duplicateDocument, selection)
	if failure != nil {
		t.Fatalf("Read(duplicate): %v", failure)
	}
	duplicateOccupancy, err := codec.ClassifyContributionOccupancy(
		duplicateSnapshot.States()[0],
		duplicateDesired,
	)
	if err != nil {
		t.Fatalf("ClassifyContributionOccupancy(duplicate): %v", err)
	}
	for _, item := range duplicateDesired.Contributions() {
		if state, covered := duplicateOccupancy.State(item.SubjectID()); !covered || state != aggregate.ContributionAmbiguous {
			t.Fatalf("duplicate occupancy for %q = %q covered=%t, want ambiguous", item.SubjectID(), state, covered)
		}
	}
}

func TestHookInventoryAttributesOnlyUnclaimedOccurrences(t *testing.T) {
	placement, codec, selection := hookCodecFixture(t)
	classifier := codec.(interface {
		ClassifyUnmanagedHooks(aggregate.ProjectionState, aggregate.ContributionSet, aggregate.ContributionSet) (aggregate.ContributionOccupancySet, error)
		ValidateManagedHandlers(aggregate.ProjectionState, aggregate.ContributionSet) error
	})
	a := hookContributionSpec{name: "alpha", event: "Stop", command: "a"}
	b := hookContributionSpec{name: "beta", event: "Stop", command: "b"}
	c := hookContributionSpec{name: "charlie", event: "Stop", command: "c"}
	renamed := hookContributionSpec{name: "another", event: "Stop", command: "a"}
	reused := hookContributionSpec{name: "alpha", event: "Stop", command: "b"}
	edited := hookContributionSpec{name: "before", event: "PreToolUse", matcher: "Write", command: "a"}
	timed := hookContributionSpec{name: "timed", event: "Stop", command: "a", timeout: 5}
	type handlers = []hookContributionSpec
	for _, tc := range []struct {
		name                    string
		records, live, requests handlers
		unmanaged               string
		refuseEdit              bool
	}{
		{"possible edit", handlers{a}, handlers{b}, handlers{b}, "", true},
		{"unattributable surplus", handlers{a}, handlers{b, c}, handlers{b, c}, "", true},
		{"repeated record", handlers{a}, handlers{a, a, b}, handlers{renamed, b}, "beta", true},
		{"repeated candidate", handlers{a}, handlers{a, b, b}, handlers{b}, "", false},
		{"changed order", handlers{a, c}, handlers{c, a, b}, handlers{b}, "beta", true},
		{"one legacy copy missing", handlers{a, renamed}, handlers{a, b}, handlers{b}, "", true},
		{"edit across events", handlers{a}, handlers{edited}, handlers{edited}, "", true},
		{"distinct options", handlers{a}, handlers{a, timed}, handlers{timed}, "timed", false},
		{"competing requests", handlers{a}, handlers{a, b}, handlers{b, reused}, "", false},
		{"rename", handlers{a}, handlers{a}, handlers{renamed}, "", false},
		{"reuse name", handlers{a}, handlers{a, b}, handlers{reused}, "alpha", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Rendering sorts by subject. Keep the specified physical order and duplicates.
			for i := range tc.live {
				tc.live[i].name = fmt.Sprintf("live%d", i)
			}
			document := renderHookSet(t, codec, selection, aggregate.AbsentDocument(), hookContributionSet(t, placement, tc.live...))
			snapshot, failure := codec.Read(document, selection)
			if failure != nil {
				t.Fatal(failure)
			}
			state := snapshot.States()[0]
			recorded := hookContributionSet(t, placement, tc.records...)
			requests := hookContributionSet(t, placement, tc.requests...)
			occupancy, err := classifier.ClassifyUnmanagedHooks(state, requests, recorded)
			if err != nil {
				t.Fatal(err)
			}
			for _, req := range tc.requests {
				subject := hookContributionSet(t, placement, req).Contributions()[0].SubjectID()
				result, ok := occupancy.State(subject)
				if !ok || (result == aggregate.ContributionPresent) != (req.name == tc.unmanaged) {
					t.Fatalf("%s: got %q covered=%t; want unmanaged %q", subject, result, ok, tc.unmanaged)
				}
			}
			if err := classifier.ValidateManagedHandlers(state, recorded); (err != nil) != tc.refuseEdit {
				t.Fatalf("edit check: %v, want refusal=%t", err, tc.refuseEdit)
			}
		})
	}
}

func TestHookCodecOccupancyDoesNotDuplicateSharedMatcherAllocation(t *testing.T) {
	testscale.Require(t)

	placement, codec, selection := hookCodecFixture(t)
	matcher := strings.Repeat("m", 64<<10)
	const handlerCount = 1024
	handlers := make([]string, handlerCount)
	for index := range handlers {
		handlers[index] = fmt.Sprintf(
			`{"type":"command","command":"command-%d"}`,
			index,
		)
	}
	document := aggregate.ExistingDocument([]byte(
		`{"hooks":{"Stop":[{"matcher":` + strconv.Quote(matcher) +
			`,"hooks":[` + strings.Join(handlers, ",") + `]}]}}`,
	))
	snapshot, failure := codec.Read(document, selection)
	if failure != nil {
		t.Fatalf("Read: %v", failure)
	}
	desired := hookContributionSet(t, placement, hookContributionSpec{
		name: "match", event: "Stop", matcher: matcher, command: "command-512",
	})

	assertPresent := func() {
		occupancy, err := codec.ClassifyContributionOccupancy(snapshot.States()[0], desired)
		if err != nil {
			t.Fatalf("ClassifyContributionOccupancy: %v", err)
		}
		subject := desired.Contributions()[0].SubjectID()
		if state, covered := occupancy.State(subject); !covered || state != aggregate.ContributionPresent {
			t.Fatalf("occupancy = %q covered=%t, want present", state, covered)
		}
	}
	assertPresent()

	benchmark := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			if _, err := codec.ClassifyContributionOccupancy(snapshot.States()[0], desired); err != nil {
				b.Fatal(err)
			}
		}
	})
	if allocated := benchmark.AllocedBytesPerOp(); allocated >= 16<<20 {
		t.Fatalf("occupancy allocated %d bytes/op, want less than 16 MiB", allocated)
	}
}

func TestHookCodecRejectsDuplicateAndMalformedSelectedShapes(t *testing.T) {
	_, codec, selection := hookCodecFixture(t)
	for _, test := range []struct {
		name   string
		input  string
		reason aggregate.CodecFailureReason
	}{
		{name: "duplicate top-level", input: `{"hooks":{},"hooks":{}}`, reason: aggregate.CodecFailureDuplicateKey},
		{name: "duplicate nested", input: `{"hooks":{"Stop":[]},"meta":{"x":1,"x":2}}`, reason: aggregate.CodecFailureDuplicateKey},
		{name: "excessive depth", input: strings.Repeat("[", 66) + "0" + strings.Repeat("]", 66), reason: aggregate.CodecFailureDocumentMalformed},
		{name: "empty", input: ``, reason: aggregate.CodecFailureDocumentMalformed},
		{name: "hooks array", input: `{"hooks":[]}`, reason: aggregate.CodecFailureSelectedShapeUnsupported},
		{name: "unknown handler field", input: `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"ok","secret":true}]}]}}`, reason: aggregate.CodecFailureSelectedShapeUnsupported},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, failure := codec.Read(aggregate.ExistingDocument([]byte(test.input)), selection)
			if failure == nil || failure.Reason() != test.reason {
				t.Fatalf("failure = %v, want %q", failure, test.reason)
			}
		})
	}
}

func TestHookCodecRejectsOversizedHostDocument(t *testing.T) {
	_, codec, selection := hookCodecFixture(t)
	_, failure := codec.Read(
		aggregate.ExistingDocument(make([]byte, hookdocument.MaximumBytes+1)),
		selection,
	)
	if failure == nil || failure.Reason() != aggregate.CodecFailureDocumentMalformed {
		t.Fatalf("oversized codec failure = %v, want document_malformed", failure)
	}
}

func TestHookCodecRejectsProjectionWhoseCanonicalFormExceedsLimit(t *testing.T) {
	_, codec, selection := hookCodecFixture(t)
	matcher := strings.Repeat("<", int(hookdocument.MaximumBytes)/6+1024)
	content := []byte(
		`{"hooks":{"Stop":[{"matcher":` + strconv.Quote(matcher) +
			`,"hooks":[{"type":"command","command":"true"}]}]}}`,
	)
	if int64(len(content)) >= hookdocument.MaximumBytes {
		t.Fatalf("probe input bytes = %d, want below %d", len(content), hookdocument.MaximumBytes)
	}

	_, failure := codec.Read(aggregate.ExistingDocument(content), selection)
	if failure == nil || failure.Reason() != aggregate.CodecFailureSelectedShapeUnsupported {
		t.Fatalf("canonical expansion failure = %v, want selected_shape_unsupported", failure)
	}
}

func TestHookCodecRejectsUnrenderableLockedContributionAndSet(t *testing.T) {
	if _, err := hookcodec.CanonicalHookContribution(commandhook.ContributionInput{
		Event: strings.Repeat("e", hookdocument.MaximumEventBytes+1),
		Type:  "command", Command: "true",
	}); !errors.Is(err, hookdocument.ErrStructuralBudgetExceeded) {
		t.Fatalf("oversized event error = %v, want structural budget error", err)
	}
	if _, err := hookcodec.CanonicalHookContribution(commandhook.ContributionInput{
		Event: "Stop", Matcher: strings.Repeat("<", int(hookdocument.MaximumBytes)/6+1024),
		Type: "command", Command: "true",
	}); !errors.Is(err, hookdocument.ErrTooLarge) {
		t.Fatalf("unrenderable contribution error = %v, want document size error", err)
	}

	placement, codec, selection := hookCodecFixture(t)
	items := make([]aggregate.SubjectContribution, 0, hookdocument.MaximumEvents+1)
	for index := range hookdocument.MaximumEvents + 1 {
		canonical, err := hookcodec.CanonicalHookContribution(commandhook.ContributionInput{
			Event: fmt.Sprintf("Event%03d", index), Type: "command", Command: "private-command",
		})
		if err != nil {
			t.Fatal(err)
		}
		contribution, err := placement.Contribution(canonical)
		if err != nil {
			t.Fatal(err)
		}
		subject, err := topology.NewSubjectID(
			topology.SubjectProjection,
			string(placement.ID()),
			fmt.Sprintf("hook:event-%03d", index),
		)
		if err != nil {
			t.Fatal(err)
		}
		item, err := aggregate.NewSubjectContribution(subject, contribution)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	desired, err := aggregate.NewContributionSet(items)
	if err != nil {
		t.Fatal(err)
	}
	if err := codec.ValidateContributions(desired); !errors.Is(err, hookdocument.ErrStructuralBudgetExceeded) {
		t.Fatalf("ValidateContributions error = %v, want structural budget error", err)
	}
	var refused *aggregate.CodecFailure
	if value, err := codec.CanonicalProjection(desired); value != "" || !errors.As(err, &refused) || refused.Reason() != aggregate.CodecFailureCanonicalInvalid || strings.Contains(err.Error(), "private-command") {
		t.Fatal("oversized hook set provided a baseline or exposed a command", err)
	}

	before, failure := codec.Read(aggregate.AbsentDocument(), selection)
	if failure != nil {
		t.Fatal(failure)
	}
	intent, err := aggregate.NewProjectionIntent(before.States()[0], &desired)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := aggregate.NewPlan(before, []aggregate.ProjectionIntent{intent})
	if err != nil {
		t.Fatal(err)
	}
	if _, failure := codec.Render(aggregate.AbsentDocument(), plan); failure == nil ||
		failure.Reason() != aggregate.CodecFailureCanonicalInvalid {
		t.Fatalf("Render failure = %v, want canonical_contribution_invalid", failure)
	}
}

func TestHookCodecRejectsRenderedAndRestoredDocumentsBeyondLimit(t *testing.T) {
	placement, codec, selection := hookCodecFixture(t)
	prefix := `{"padding":"`
	suffix := `"}`
	nearLimit := aggregate.ExistingDocument([]byte(
		prefix + strings.Repeat("a", int(hookdocument.MaximumBytes)-len(prefix)-len(suffix)) + suffix,
	))
	before, failure := codec.Read(nearLimit, selection)
	if failure != nil {
		t.Fatalf("Read(near-limit): %v", failure)
	}
	desired := hookContributionSet(t, placement, hookContributionSpec{name: "stop", event: "Stop", command: "true"})
	intent, err := aggregate.NewProjectionIntent(before.States()[0], &desired)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := aggregate.NewPlan(before, []aggregate.ProjectionIntent{intent})
	if err != nil {
		t.Fatal(err)
	}
	if _, failure := codec.Render(nearLimit, plan); failure == nil || failure.Reason() != aggregate.CodecFailureCanonicalInvalid {
		t.Fatalf("near-limit Render failure = %v, want canonical_contribution_invalid", failure)
	}

	baselineDocument := renderHookSet(t, codec, selection, aggregate.AbsentDocument(), desired)
	baseline, failure := codec.Read(baselineDocument, selection)
	if failure != nil {
		t.Fatalf("Read(baseline): %v", failure)
	}
	if _, failure := codec.Restore(nearLimit, baseline); failure == nil || failure.Reason() != aggregate.CodecFailureCanonicalInvalid {
		t.Fatalf("near-limit Restore failure = %v, want canonical_contribution_invalid", failure)
	}
}

func TestHookCodecRestorePreservesConcurrentUnmanagedSibling(t *testing.T) {
	_, codec, selection := hookCodecFixture(t)
	absent, failure := codec.Read(aggregate.AbsentDocument(), selection)
	if failure != nil {
		t.Fatalf("Read(absent): %v", failure)
	}
	restored, failure := codec.Restore(
		aggregate.ExistingDocument([]byte(`{"external":{"keep":true},"hooks":{"Stop":[]}}`)),
		absent,
	)
	if failure != nil {
		t.Fatalf("Restore: %v", failure)
	}
	content := string(restored.Document().Content())
	var host struct {
		External map[string]bool `json:"external"`
		Hooks    json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(restored.Document().Content(), &host); err != nil || !host.External["keep"] || host.Hooks != nil {
		t.Fatalf("restored content = %s", content)
	}
	if !restored.Expected().DocumentExisted() || restored.Expected().States()[0].Present() {
		t.Fatalf("restored expected = %#v", restored.Expected())
	}
}

type hookContributionSpec struct {
	name    string
	event   string
	matcher string
	command string
	timeout int
}

func hookCodecFixture(t *testing.T) (aggregate.HookPlacement, aggregate.Codec, aggregate.Selection) {
	t.Helper()
	placement, ok := aggregate.HookPlacementFor(target.TargetCodex, target.ScopeProject)
	if !ok {
		t.Fatal("HookPlacementFor returned false")
	}
	canonical, err := hookcodec.CanonicalHookContribution(commandhook.ContributionInput{
		Event: "Stop", Type: "command", Command: "true",
	})
	if err != nil {
		t.Fatalf("CanonicalHookContribution: %v", err)
	}
	contribution, err := placement.Contribution(canonical)
	if err != nil {
		t.Fatalf("Contribution: %v", err)
	}
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{contribution.Contract()})
	if err != nil {
		t.Fatalf("NewSelection: %v", err)
	}
	codec, ok := aggregatecodec.Catalog().Lookup(placement.CodecContractID())
	if !ok {
		t.Fatal("CodecFor returned false")
	}
	return placement, codec, selection
}

func hookContributionSet(t *testing.T, placement aggregate.HookPlacement, specs ...hookContributionSpec) aggregate.ContributionSet {
	t.Helper()
	items := make([]aggregate.SubjectContribution, 0, len(specs))
	for _, spec := range specs {
		canonical, err := hookcodec.CanonicalHookContribution(commandhook.ContributionInput{
			Event: spec.event, Matcher: spec.matcher, Type: "command", Command: spec.command, Timeout: spec.timeout,
		})
		if err != nil {
			t.Fatalf("CanonicalHookContribution(%s): %v", spec.name, err)
		}
		contribution, err := placement.Contribution(canonical)
		if err != nil {
			t.Fatalf("Contribution(%s): %v", spec.name, err)
		}
		subject, err := topology.NewSubjectID(topology.SubjectProjection, string(placement.ID()), "hook:"+spec.name)
		if err != nil {
			t.Fatalf("NewSubjectID(%s): %v", spec.name, err)
		}
		item, err := aggregate.NewSubjectContribution(subject, contribution)
		if err != nil {
			t.Fatalf("NewSubjectContribution(%s): %v", spec.name, err)
		}
		items = append(items, item)
	}
	set, err := aggregate.NewContributionSet(items)
	if err != nil {
		t.Fatalf("NewContributionSet: %v", err)
	}
	return set
}

func renderHookSet(
	t *testing.T,
	codec aggregate.Codec,
	selection aggregate.Selection,
	document aggregate.Document,
	desired aggregate.ContributionSet,
) aggregate.Document {
	t.Helper()
	before, failure := codec.Read(document, selection)
	if failure != nil {
		t.Fatalf("Read: %v", failure)
	}
	intent, err := aggregate.NewProjectionIntent(before.States()[0], &desired)
	if err != nil {
		t.Fatalf("NewProjectionIntent: %v", err)
	}
	plan, err := aggregate.NewPlan(before, []aggregate.ProjectionIntent{intent})
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	rendered, failure := codec.Render(document, plan)
	if failure != nil {
		t.Fatalf("Render: %v", failure)
	}
	return rendered.Document()
}

type substitutedRender struct {
	aggregate.Codec
	source aggregate.Document
	replay *aggregate.RenderedDocument
}

func (s substitutedRender) Render(_ aggregate.Document, plan aggregate.Plan) (aggregate.RenderedDocument, *aggregate.CodecFailure) {
	if s.replay != nil {
		return *s.replay, nil
	}
	return s.Codec.Render(s.source, plan)
}

func TestCompositionRequiresItsOwnRenderOnTheSuppliedImage(t *testing.T) {
	placement, codec, selection := hookCodecFixture(t)
	handlers := hookContributionSet(t, placement, hookContributionSpec{name: "alpha", event: "Stop", command: "alpha"})
	before := renderHookSet(t, codec, selection, aggregate.AbsentDocument(), handlers)
	snapshot, failure := codec.Read(before, selection)
	if failure != nil {
		t.Fatal(failure)
	}
	remove, err := aggregate.NewProjectionIntent(snapshot.States()[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := aggregate.NewPlan(snapshot, []aggregate.ProjectionIntent{remove})
	if err != nil {
		t.Fatal(err)
	}

	first := plan.Composition()
	reply, failure := first.Render(codec, before)
	if failure != nil {
		t.Fatal(failure)
	}
	if expected, ok := first.Expected(reply.Result()); !ok || expected.States()[0].Present() {
		t.Fatal("removal lost its own resulting state")
	}
	next := plan.Composition()
	if _, ok := next.Expected(reply.Result()); ok {
		t.Fatal("an earlier assessment authorized a new one")
	}
	if _, failure := next.Render(substitutedRender{Codec: codec, replay: &reply}, before); failure == nil {
		t.Fatal("accepted a replay instead of the new codec result")
	}
	other := aggregate.ExistingDocument(append(before.Content(), ' '))
	if _, failure := next.Render(substitutedRender{Codec: codec, source: other}, before); failure == nil {
		t.Fatal("accepted a different image with the same handlers")
	}
}
