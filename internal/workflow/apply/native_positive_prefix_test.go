package apply

import (
	"testing"

	"github.com/isty2e/daem/test/testkit/aggregatefixture"

	"github.com/isty2e/daem/test/ownershiptest"

	effectpreparation "github.com/isty2e/daem/internal/effect/execute/preparation"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/realization/aggregate"
	aggregatecodec "github.com/isty2e/daem/internal/realization/aggregate/codec"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/reconcile"
	projectionbuild "github.com/isty2e/daem/internal/reconcile/build/projection"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

func TestNativeInvocationProtectionFollowsSettledPrefix(t *testing.T) {
	address := func(file durable.ManagedPathState) aggregate.DocumentAddress {
		t.Helper()
		doc, err := aggregate.NewDocumentAddress(file.ConsumerTargets()[0], file.Scope(), file.Destination())
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	for _, fragment := range []string{`{}`, `{"a":2}`} {
		t.Run(fragment, func(t *testing.T) {
			input := nativeActionPreparationInput(t, configdocument.JSON, `{"a":1}`, `{"a":1}`, fragment, agentconfig.OwnershipKeys)
			action, err := readiness.BuildNativeNarrowingAction(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			file, other := input.Baseline, nativePreparationOtherWholeState(t)
			doc := address(file)
			members := setting.InvocationMembers{
				RecordedFiles: map[topology.SubjectID]durable.ManagedPathState{file.Subject(): file, other.Subject(): other},
				Keys:          []setting.KeyRequest{{File: file.Subject(), Document: doc, Grammar: configuration.JSON, Values: action.DesiredContributions()}},
			}
			matching := map[topology.SubjectID]bool{file.Subject(): true, other.Subject(): true}
			if members.RequireManagedState(matching) == nil {
				t.Fatal("refresh treated a pending ownership change as settled")
			}
			alone := []aggregate.DocumentAddress{doc}
			before, err := members.AfterPrefix(nil)
			if err != nil || !before.Whole(alone) {
				t.Fatal("the source alone displaced recorded whole-file protection", err)
			}
			after, err := members.AfterPrefix([]reconcile.NativeNarrowingAction{action})
			if err != nil || after.Whole(alone) != (fragment == `{}`) || len(after.Keys()) != len(action.DesiredContributions()) {
				t.Fatal("wrong protection for the invocation window", err)
			}
			if !after.Whole([]aggregate.DocumentAddress{doc, address(other)}) {
				t.Fatal("narrowing displaced another whole-file member through an alias")
			}
		})
	}
}

func TestNativeInvocationGrammarCoversEveryReader(t *testing.T) {
	file := nativePreparationOtherWholeState(t)
	doc, err := aggregate.NewDocumentAddress(file.ConsumerTargets()[0], file.Scope(), file.Destination())
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]configuration.Grammar{{configuration.JSONC, configuration.JSON}, {configuration.JSON, configuration.JSONC}, {configuration.JSON, configuration.TOML}} {
		members := setting.InvocationMembers{Keys: []setting.KeyRequest{
			{Document: doc, Grammar: pair[0]}, {Document: doc, Grammar: pair[1]},
		}}
		plan, err := members.AfterPrefix(nil)
		if err != nil {
			t.Fatal(err)
		}
		grammar, err := plan.Grammar([]aggregate.DocumentAddress{doc})
		if pair[1] == configuration.TOML {
			if err == nil {
				t.Fatal("incompatible readers shared one parser")
			}
		} else if err != nil || grammar != configuration.JSON {
			t.Fatalf("readers %v selected %s: %v", pair, grammar, err)
		}
	}
}

func TestNativeNarrowingPhaseSplitRequiresTheExactPositiveTransition(t *testing.T) {
	for _, fragment := range []string{`{}`, `{"a":2}`} {
		t.Run(fragment, func(t *testing.T) {
			input := nativeActionPreparationInput(t, configdocument.JSON, `{"a":1,"released":9}`, `{"a":1,"released":9}`, fragment, agentconfig.OwnershipKeys)
			action, err := readiness.BuildNativeNarrowingAction(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			before, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: []durable.ManagedPathState{action.Baseline(), nativePreparationOtherWholeState(t)}})
			if err != nil {
				t.Fatal(err)
			}
			codec := nativePreparationStateCodec(t)
			full, err := effectpreparation.PrepareNativeApplyState(t.Context(), effectpreparation.NativeApplyStateInput{Before: before, Narrowings: []reconcile.NativeNarrowingAction{action}, StateCodec: codec})
			if err != nil {
				t.Fatal(err)
			}
			prefixInput := effectpreparation.NativeApplyStateInput{Before: before, Narrowings: full.PositiveNarrowings(), StateCodec: codec}
			prefix, err := effectpreparation.PrepareNativeApplyState(t.Context(), prefixInput)
			if err != nil || full.ValidateAggregatePhaseSplit(prefix, nil) != nil {
				t.Fatal("native transition phases lost their complete successor", err)
			}
			if fragment == `{}` {
				if !prefix.AfterState().Equal(before) {
					t.Fatal("empty narrowing released ownership before the command")
				}
				prefixInput.Narrowings = []reconcile.NativeNarrowingAction{action}
			} else {
				if len(prefix.AfterState().ManagedPaths()) != 1 || len(prefix.AfterState().ManagedAggregates()) != 1 {
					t.Fatal("positive narrowing did not preserve unrelated state and settle its keys")
				}
				prefixInput.Narrowings = nil
			}
			wrong, err := effectpreparation.PrepareNativeApplyState(t.Context(), prefixInput)
			if err != nil || full.ValidateAggregatePhaseSplit(wrong, nil) == nil {
				t.Fatal("missing positive or prematurely retiring narrowing passed phase coverage", err)
			}
			if fragment != `{}` {
				changed := nativeActionPreparationInput(t, configdocument.JSON, `{"a":1,"released":9}`, `{"a":1,"released":9}`, `{"a":3}`, agentconfig.OwnershipKeys)
				other, err := readiness.BuildNativeNarrowingAction(t.Context(), changed)
				if err != nil {
					t.Fatal(err)
				}
				prefixInput.Narrowings = []reconcile.NativeNarrowingAction{other}
				wrong, err = effectpreparation.PrepareNativeApplyState(t.Context(), prefixInput)
				if err != nil || action.Equal(other) || full.ValidateAggregatePhaseSplit(wrong, nil) == nil {
					t.Fatal("changed source/selected plan was mistaken for the reserved narrowing", err)
				}
			}
		})
	}
}

func TestNativeWholeAdoptionPhaseCoverageRetiresKeysOnlyInSuffix(t *testing.T) {
	_, input, _ := nativeStateAdoptionFixture(t, `{"a":1,"b":2}`)
	full, err := effectpreparation.PrepareNativeApplyState(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	prefix, err := effectpreparation.PrepareNativeApplyState(t.Context(), effectpreparation.NativeApplyStateInput{Before: input.Before, StateCodec: input.StateCodec})
	if err != nil || full.ValidateAggregatePhaseSplit(prefix, nil) != nil || !prefix.AfterState().Equal(input.Before) {
		t.Fatal("phase projection failed to preserve keys before exact whole adoption", err)
	}
	if err := full.ValidateAggregatePhaseSplit(full, nil); err == nil {
		t.Fatal("whole adoption was admitted as positive key preconfiguration")
	}
}

func TestPositiveNativePrefixPreparesOnlyItsActualStateProgress(t *testing.T) {
	for _, kind := range []reconcile.AggregateDecisionKind{
		reconcile.AggregateCreate, reconcile.AggregateReplace, reconcile.AggregateRecord,
		reconcile.AggregateNoOp, reconcile.AggregateRemove,
	} {
		t.Run(string(kind), func(t *testing.T) {
			input, before := nativeAggregatePlanningInput(t, kind)
			other := nativePreparationOtherWholeState(t)
			before, err := before.WithManagedPaths([]durable.ManagedPathState{other})
			if err != nil {
				t.Fatal(err)
			}
			decisions, err := input.Assess()
			if err != nil {
				t.Fatal(err)
			}
			prefix, err := projectionbuild.BuildPositiveNativePrefix(t.Context(), decisions)
			if err != nil {
				t.Fatal(err)
			}
			codec := nativePreparationStateCodec(t)
			prepared, err := effectpreparation.PrepareNativeApplyState(t.Context(), effectpreparation.NativeApplyStateInput{
				Before: before, Aggregates: prefix, StateCodec: codec,
			})
			if err != nil {
				t.Fatal(err)
			}
			after := prepared.AfterState()
			if len(after.ManagedPaths()) != 1 || !after.ManagedPaths()[0].Equal(other) {
				t.Fatal("prefix discarded unrelated complete-snapshot state")
			}
			if kind == reconcile.AggregateNoOp || kind == reconcile.AggregateRemove {
				if !after.Equal(before) || len(prepared.AggregateEffects()) != 0 {
					t.Fatal("unchanged or retiring-only keys manufactured prefix progress")
				}
			} else {
				if len(after.ManagedAggregates()) != 1 || !after.ManagedAggregates()[0].Contribution().Equal(input.Desired[0].Contribution()) {
					t.Fatal("prefix state does not contain the selected desired contribution")
				}
			}
			encoded, err := codec.Encode(after)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := codec.Decode(encoded)
			if err != nil || !decoded.Equal(after) {
				t.Fatal("prefix state did not retain the native complete-snapshot codec", err)
			}
		})
	}
}

func TestPositiveNativePrefixAndFreshSuffixPreserveDistinctRetirements(t *testing.T) {
	root := t.TempDir()
	previous := nativeProjectStateSource(t, root, "old", `{"a":1,"z":1}`, agentconfig.OwnershipKeys)
	desired := nativeProjectStateSource(t, root, "new", `{"a":2}`, agentconfig.OwnershipKeys)
	states := nativeStateFromObservedKeys(t, previous.observed)
	before, err := durable.NewSnapshot(durable.SnapshotInput{
		ManagedPaths: []durable.ManagedPathState{nativePreparationOtherWholeState(t)}, ManagedAggregates: states,
	})
	if err != nil {
		t.Fatal(err)
	}
	codecID, _ := aggregate.AgentConfigCodecForSyntax("json")
	catalog, err := aggregatecodec.ForOperation(t.Context(), []aggregate.CodecContractID{codecID}, narrowingLimits, narrowingLimits)
	if err != nil {
		t.Fatal(err)
	}
	codec, _ := catalog.Lookup(codecID)
	contracts := make([]aggregate.ProjectionContract, 0, len(states))
	for _, state := range states {
		contracts = append(contracts, state.Contribution().Contract())
	}
	selection, err := aggregate.NewSelection(contracts)
	if err != nil {
		t.Fatal(err)
	}
	document := aggregate.ExistingDocument([]byte(`{"a":1,"z":1,"foreign":true}`))
	snapshot, failure := codec.Read(document, selection)
	if failure != nil {
		t.Fatal(failure)
	}
	evidence, err := observe.NewAggregateEvidence(document, snapshot, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := reconcile.NewSelectedTargets([]target.Target{target.TargetPi})
	if err != nil {
		t.Fatal(err)
	}
	var items []aggregate.SubjectContribution
	for _, contract := range desired.observed.Projections() {
		item, present, err := contract.ManagedAggregateContribution()
		if err != nil || !present {
			t.Fatal("source did not produce a selected key", err)
		}
		items = append(items, item)
	}
	input := aggregatefixture.Plan{
		DocumentBinding: projectionbuild.DocumentBinding{
			Locked: desired.file.Locked, Expected: desired.observed.Projections(), Desired: items,
			States: states, SelectedTargets: selected, Codecs: catalog,
			Settings: ownershiptest.Unclaimed(evidence),
		},
		Evidence: []observe.AggregateEvidence{evidence},
	}
	complete, err := input.Assess()
	if err != nil {
		t.Fatal(err)
	}
	prefix, err := projectionbuild.BuildPositiveNativePrefix(t.Context(), complete)
	if err != nil || len(prefix) != 1 {
		t.Fatal("prefix was not prepared from the complete reconciliation", err)
	}
	stateCodec := nativePreparationStateCodec(t)
	prepared, err := effectpreparation.PrepareNativeApplyState(t.Context(), effectpreparation.NativeApplyStateInput{
		Before: before, Aggregates: prefix, StateCodec: stateCodec,
	})
	if err != nil {
		t.Fatal(err)
	}
	afterPrefix := prepared.AfterState()
	if len(afterPrefix.ManagedAggregates()) != 2 {
		t.Fatal("prefix retired a different physical key or retained a replaced subject")
	}
	for _, state := range afterPrefix.ManagedAggregates() {
		if state.Contribution().Address().KeyPath().String() == "/a" {
			if state.Subject() != items[0].SubjectID() || !state.Contribution().Equal(items[0].Contribution()) {
				t.Fatal("prefix did not transfer the selected footprint to its new subject")
			}
			continue
		}
		if state.Contribution().Address().KeyPath().String() != "/z" {
			t.Fatal("prefix introduced unrelated aggregate state")
		}
		found := false
		for _, old := range states {
			found = found || state.Equal(old)
		}
		if !found {
			t.Fatal("prefix changed the retiring key's recorded baseline")
		}
	}

	current := prefix[0].Rendered().Document()
	fresh, failure := codec.Read(current, selection)
	if failure != nil {
		t.Fatal(failure)
	}
	for _, state := range fresh.States() {
		if state.Contract().Address().KeyPath().String() == "/a" && state.CanonicalProjection() != items[0].Contribution().CanonicalContribution() {
			t.Fatal("prefix content does not contain the selected desired value")
		}
		if state.Contract().Address().KeyPath().String() == "/z" && !state.Present() {
			t.Fatal("prefix removed retiring content before the invocation")
		}
	}
	evidence, err = observe.NewAggregateEvidence(current, fresh, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	input.States, input.Evidence = afterPrefix.ManagedAggregates(), []observe.AggregateEvidence{evidence}
	suffix, err := input.Assess()
	if err != nil {
		t.Fatal(err)
	}
	settled, err := effectpreparation.PrepareNativeApplyState(t.Context(), effectpreparation.NativeApplyStateInput{
		Before: afterPrefix, Aggregates: suffix, StateCodec: stateCodec,
	})
	if err != nil {
		t.Fatal(err)
	}
	whole, err := effectpreparation.PrepareNativeApplyState(t.Context(), effectpreparation.NativeApplyStateInput{
		Before: before, Aggregates: complete, StateCodec: stateCodec,
	})
	if err != nil || !settled.AfterState().Equal(whole.AfterState()) || !suffix[0].Rendered().Expected().Equal(complete[0].Rendered().Expected()) {
		t.Fatal("fresh suffix diverged from the complete selected result", err)
	}

	remaining, err := projectionbuild.BuildNativeApplySuffix(t.Context(), complete)
	if err != nil {
		t.Fatal(err)
	}
	residual, err := effectpreparation.AggregateEffectsForNativeOperation(remaining)
	if err != nil || whole.ValidateAggregatePhaseSplit(prepared, residual) != nil {
		t.Fatal("prefix and residual did not preserve the complete aggregate successor", err)
	}
	if whole.ValidateAggregatePhaseSplit(prepared, nil) == nil {
		t.Fatal("phase validation omitted a native retirement")
	}
}
