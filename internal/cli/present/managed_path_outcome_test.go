package clipresent

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	applyworkflow "github.com/isty2e/daem/internal/workflow/apply"
)

type managedPathOutcomeCase struct {
	decision reconcile.ManagedPathDecision
	header   string
	effects  []string
}

func TestApplyManagedPathResultsPreserveEachPlacementAndEffect(t *testing.T) {
	ordinary := newManagedPathPlanFixture(t, "added", "added", target.ScopeProject, []target.Target{target.TargetCodex}, "desired")
	added := ordinary.buildPlan(t, managedPathPlanInput{
		includeDesired: true, selectedTargets: []target.Target{target.TargetCodex},
		evidence: []observe.ManagedPathEvidence{ordinary.evidence(t, false, "")},
	}).ManagedPaths()[0]

	render := func(decisions ...reconcile.ManagedPathDecision) string {
		t.Helper()
		plan, err := reconcile.NewResult(reconcile.ResultInput{Context: reconcile.ContextApply, ManagedPaths: decisions})
		if err != nil {
			t.Fatal(err)
		}
		var stdout bytes.Buffer
		result := applyworkflow.CommandResult{Reconciliation: plan, ActionCount: len(decisions)}
		if err := PrintApplyChangeResults(&stdout, result, plan); err != nil {
			t.Fatal(err)
		}
		return stdout.String()
	}
	codex := managedPathOutcomeCases(t, target.TargetCodex)
	claude := managedPathOutcomeCases(t, target.TargetClaudeCode)
	for _, left := range codex {
		for _, right := range claude {
			text := render(left.decision, right.decision, added)
			if text != render(added, right.decision, left.decision) {
				t.Fatalf("input order changed the result:\n%s", text)
			}
			if strings.Count(text, "  agent-config/prefs  ") != 2 ||
				strings.Count(text, "skill/added  codex (project)") != 1 ||
				!strings.Contains(text, "+ Added managed") ||
				strings.Contains(text, "output-path-") || strings.Contains(text, "resource=") {
				t.Fatalf("lost, repeated, or disclosed a managed result:\n%s", text)
			}

			for _, row := range []managedPathOutcomeCase{left, right} {
				_, body, found := strings.Cut(text, row.header)
				var effects []string
				for line := range strings.Lines(body) {
					if !strings.HasPrefix(line, "    ") {
						break
					}
					effects = append(effects, strings.TrimSpace(line))
				}
				if !found || !slices.Equal(effects, row.effects) {
					t.Fatalf("wrong effects for %s: got %q, want %q\n%s", strings.TrimSpace(row.header), effects, row.effects, text)
				}
			}
		}
	}
}

func managedPathOutcomeCases(t *testing.T, consumer target.Target) []managedPathOutcomeCase {
	t.Helper()
	id, err := entity.New(entity.KindAgentConfig, "prefs")
	if err != nil {
		t.Fatal(err)
	}
	hash := artifact.HashFileContent([]byte("fixture config"))
	consumers := []target.Target{consumer}

	stateAt := func(scope target.Scope, pathSuffix string) durable.ManagedPathState {
		t.Helper()
		root, directory, extension := output.RootProject, ".codex/", ".toml"
		if consumer == target.TargetClaudeCode {
			directory, extension = ".claude/", ".json"
			if scope == target.ScopeGlobal {
				root = output.RootHome
			}
		} else if scope == target.ScopeGlobal {
			root, directory = output.RootCodexHome, ""
		}
		dest, err := output.NewDestination(root, directory+"output-path-"+pathSuffix+extension)
		if err != nil {
			t.Fatal(err)
		}
		subject, err := aggregate.AgentConfigDocumentSubject(id, consumer, scope)
		if err != nil {
			t.Fatal(err)
		}
		state, err := durable.NewManagedPathState(subject, consumers, scope, dest, hash, realization.PathProjectionFile, realization.PathPermissionsExact, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	scopes := []target.Scope{target.ScopeProject, target.ScopeGlobal}
	var cases []managedPathOutcomeCase
	for _, scope := range scopes {
		state := stateAt(scope, "current")
		header := fmt.Sprintf("  agent-config/prefs  %s (%s)\n", consumer, scope)
		input := reconcile.ManagedPathDecisionInput{
			Subject: state.Subject(), Scope: scope, Destination: state.Destination(),
			ContentKind: realization.PathProjectionFile, PermissionPolicy: realization.PathPermissionsExact,
		}
		add := func(input reconcile.ManagedPathDecisionInput, effects ...string) {
			t.Helper()
			decision, err := reconcile.NewManagedPathDecision(input)
			if err != nil {
				t.Fatal(err)
			}
			cases = append(cases, managedPathOutcomeCase{decision, header, effects})
		}

		retire := input
		retire.Kind, retire.Reason, retire.Previous = reconcile.ManagedPathRetireAbsent, reconcile.ReasonRemovedFromManifest, &state
		add(retire, "record: retired (output already absent)")

		input.ConsumerTargets, input.PlacementMode = consumers, realization.PathProjectionCopy
		input.DesiredHash, input.DesiredFileMode = hash, 0o600
		adopt := input
		adopt.Kind, adopt.Reason, adopt.LiveHash, adopt.LiveFileMode = reconcile.ManagedPathRecord, reconcile.ReasonManagedExisting, hash, 0o600
		add(adopt, "record: adopted existing output (files unchanged)")

		for _, previousScope := range scopes {
			move := input
			previous := stateAt(previousScope, "previous")
			move.Kind, move.Reason, move.Previous = reconcile.ManagedPathReplace, reconcile.ReasonMissingOutput, &previous
			move.RetiresAbsentPrevious = true
			effects := []string{"output: created at new location", "previous record: retired (output already absent)"}
			if previousScope != scope {
				effects = append(effects, fmt.Sprintf("previous location: %s (%s)", consumer, previousScope))
			}
			add(move, effects...)
		}
	}
	return cases
}
