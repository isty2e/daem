package listworkflow

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

// OutputInventory is one canonical, deterministic view of managed output
// authority and conflicting live occupancy.
type OutputInventory struct {
	managed   []OutputInventoryEntry
	unmanaged []OutputInventoryEntry
	blocked   []OutputInventoryEntry
}

// OutputInventoryEntry identifies one logical subject at one physical output.
// Aggregate entries intentionally carry no whole-document hash because daem
// owns only their selected contribution.
type OutputInventoryEntry struct {
	entityID     entity.ID
	subject      topology.SubjectID
	targets      []target.Target
	script       *reconcile.ScriptSnapshot
	scope        target.Scope
	path         string
	resolvedPath string
	contentPath  output.ContentPath
	declaration  entity.ID
	key          output.KeyPath
	hash         string
	reason       reconcile.ActionReason
	detail       string
}

func (inventory OutputInventory) Managed() []OutputInventoryEntry {
	return cloneOutputInventoryEntries(inventory.managed)
}

func (inventory OutputInventory) Unmanaged() []OutputInventoryEntry {
	return cloneOutputInventoryEntries(inventory.unmanaged)
}

func (inventory OutputInventory) Blocked() []OutputInventoryEntry {
	return cloneOutputInventoryEntries(inventory.blocked)
}

func (entry OutputInventoryEntry) EntityID() entity.ID         { return entry.entityID }
func (entry OutputInventoryEntry) Subject() topology.SubjectID { return entry.subject }
func (entry OutputInventoryEntry) Targets() []target.Target {
	return append([]target.Target(nil), entry.targets...)
}

func (entry OutputInventoryEntry) RecordedScript() (reconcile.ScriptSnapshot, bool) {
	if entry.script == nil {
		return reconcile.ScriptSnapshot{}, false
	}
	script := *entry.script
	script.PreparedTargets = slices.Clone(script.PreparedTargets)
	script.LegacyTargets = slices.Clone(script.LegacyTargets)
	script.SubstitutionTargets = slices.Clone(script.SubstitutionTargets)
	script.ReferencingTargets = slices.Clone(script.ReferencingTargets)
	script.CandidateTargets = slices.Clone(script.CandidateTargets)
	return script, true
}

func (entry OutputInventoryEntry) Scope() target.Scope             { return entry.scope }
func (entry OutputInventoryEntry) Path() string                    { return entry.path }
func (entry OutputInventoryEntry) ResolvedPath() string            { return entry.resolvedPath }
func (entry OutputInventoryEntry) ContentPath() output.ContentPath { return entry.contentPath }
func (entry OutputInventoryEntry) Hash() string                    { return entry.hash }
func (entry OutputInventoryEntry) Reason() reconcile.ActionReason  { return entry.reason }
func (entry OutputInventoryEntry) Detail() string                  { return entry.detail }

func (entry OutputInventoryEntry) AgentConfigKey() (entity.ID, output.KeyPath, bool) {
	return entry.declaration, entry.key, !entry.key.IsRoot()
}

func buildOutputInventory(
	assessment readiness.OutputInventoryAssessment,
	settings durable.ClaudeHookSettings,
) (OutputInventory, error) {
	selection := assessment.Selection
	managed := managedOutputInventoryEntries(assessment, settings)
	unmanagedAggregates, err := aggregateInventoryEntries(assessment.Aggregates, selection, settings, func(decision reconcile.AggregateSubjectDecision) bool {
		occupancy, observed := decision.ContributionOccupancy()
		return decision.IsBlocked() && decision.Reason() == reconcile.ReasonUnmanagedOutputExists &&
			observed && occupancy == aggregate.ContributionPresent
	})
	if err != nil {
		return OutputInventory{}, err
	}
	unmanaged := append(unmanagedPathInventoryEntries(assessment.ManagedPaths, selection), unmanagedAggregates...)
	blockedAggregates, err := aggregateInventoryEntries(assessment.Aggregates, selection, settings, func(decision reconcile.AggregateSubjectDecision) bool {
		return decision.IsBlocked() && decision.Reason().IsOwnershipBlock()
	})
	if err != nil {
		return OutputInventory{}, err
	}
	blocked := append(blockedPathInventoryEntries(assessment.ManagedPaths, selection), blockedAggregates...)

	if managed, err = canonicalOutputInventoryEntries("managed", managed); err != nil {
		return OutputInventory{}, err
	}
	if unmanaged, err = canonicalOutputInventoryEntries("unmanaged", unmanaged); err != nil {
		return OutputInventory{}, err
	}
	if blocked, err = canonicalOutputInventoryEntries("blocked", blocked); err != nil {
		return OutputInventory{}, err
	}
	return OutputInventory{managed: managed, unmanaged: unmanaged, blocked: blocked}, nil
}

func managedOutputInventoryEntries(
	assessment readiness.OutputInventoryAssessment,
	settings durable.ClaudeHookSettings,
) []OutputInventoryEntry {
	selection := assessment.Selection
	paths := assessment.CurrentState.ManagedPaths()
	aggregates := assessment.CurrentState.ManagedAggregates()
	entries := make([]OutputInventoryEntry, 0, len(paths)+len(aggregates))
	for _, state := range paths {
		entry := OutputInventoryEntry{
			entityID: outputInventoryEntityForSubject(state.Subject()),
			subject:  state.Subject(),
			scope:    state.Scope(),
			path:     state.Destination().String(),
			hash:     string(state.ContentHash()),
		}
		if script, ok := assessment.RecordedScript(state); ok {
			entry.script = &script
			entry.targets = script.Targets()
		} else {
			entry.targets = assessment.RecordedPathConsumers(state)
		}
		if entry.selected(selection) {
			entries = append(entries, entry)
		}
	}
	for _, state := range aggregates {
		contribution := state.Contribution()
		if !selection.Includes(contribution.Target()) {
			continue
		}
		entries = append(entries, aggregateInventoryEntry(state.Subject(), contribution.Contract(), settings))
	}
	return entries
}

func unmanagedPathInventoryEntries(
	decisions []reconcile.ManagedPathDecision,
	selection targetselection.Selection,
) []OutputInventoryEntry {
	entries := make([]OutputInventoryEntry, 0)
	for _, decision := range decisions {
		if !decision.IsBlocked() || decision.Reason() != reconcile.ReasonUnmanagedOutputExists ||
			!selection.IncludesAny(decision.ConsumerTargets()) {
			continue
		}
		entries = append(entries, pathInventoryEntry(decision))
	}
	return entries
}

func blockedPathInventoryEntries(
	decisions []reconcile.ManagedPathDecision,
	selection targetselection.Selection,
) []OutputInventoryEntry {
	entries := make([]OutputInventoryEntry, 0)
	for _, decision := range decisions {
		if !decision.IsBlocked() || !decision.Reason().IsOwnershipBlock() {
			continue
		}
		if entry := pathInventoryEntry(decision); entry.selected(selection) {
			entries = append(entries, entry)
		}
	}
	return entries
}

func pathInventoryEntry(decision reconcile.ManagedPathDecision) OutputInventoryEntry {
	return OutputInventoryEntry{
		entityID: outputInventoryEntityForSubject(decision.Subject()),
		subject:  decision.Subject(),
		targets:  decision.ConsumerTargets(),
		scope:    decision.Scope(),
		path:     decision.Destination().String(),
		hash:     string(decision.LiveHash()),
		reason:   decision.Reason(),
		detail:   decision.Detail(),
	}
}

func aggregateInventoryEntries(
	decisions []reconcile.AggregateDecision,
	selection targetselection.Selection,
	settings durable.ClaudeHookSettings,
	include func(reconcile.AggregateSubjectDecision) bool,
) ([]OutputInventoryEntry, error) {
	entries := make([]OutputInventoryEntry, 0)
	for _, decision := range decisions {
		for _, projection := range decision.Projections() {
			for _, subject := range projection.SubjectDecisions() {
				if !selection.Includes(subject.Target()) || !include(subject) {
					continue
				}
				entry := aggregateInventoryEntry(subject.Subject(), subject.Contract(), settings)
				if entry.key.IsRoot() {
					contentPath, err := subject.Contract().Address().LegacyContentPath()
					if err != nil {
						return nil, err
					}
					entry.contentPath = output.ContentPath(contentPath)
				}
				entry.reason, entry.detail = subject.Reason(), subject.Detail()
				entries = append(entries, entry)
			}
		}
	}
	return entries, nil
}

func aggregateInventoryEntry(subject topology.SubjectID, contract aggregate.ProjectionContract, settings durable.ClaudeHookSettings) OutputInventoryEntry {
	document := contract.Address().Document()
	entry := OutputInventoryEntry{subject: subject, targets: []target.Target{document.Target()}, scope: document.Scope(), path: document.AggregateRoot().String(), resolvedPath: settings.PathFor(contract.CodecContractID())}
	if id, key, native := topologyprojection.AgentConfigKeyIdentity(subject); native {
		entry.declaration, entry.key = id, key
	} else {
		entry.entityID = outputInventoryEntityForSubject(subject)
	}
	return entry
}

func canonicalOutputInventoryEntries(
	category string,
	entries []OutputInventoryEntry,
) ([]OutputInventoryEntry, error) {
	result := cloneOutputInventoryEntries(entries)
	for index := range result {
		if err := result[index].validate(); err != nil {
			return nil, fmt.Errorf("%s output inventory entry[%d]: %w", category, index, err)
		}
	}
	sort.Slice(result, func(left int, right int) bool {
		return compareOutputInventoryEntries(result[left], result[right]) < 0
	})
	canonical := result[:0]
	for _, entry := range result {
		if len(canonical) == 0 || outputInventoryIdentityKey(canonical[len(canonical)-1]) != outputInventoryIdentityKey(entry) {
			canonical = append(canonical, entry)
			continue
		}
		if !outputInventoryEntriesEqual(canonical[len(canonical)-1], entry) {
			return nil, fmt.Errorf(
				"%s output inventory has conflicting duplicate subject %q at %q",
				category,
				entry.subject,
				entry.path,
			)
		}
	}
	return canonical, nil
}

func (entry OutputInventoryEntry) validate() error {
	if err := entry.subject.Validate(); err != nil {
		return fmt.Errorf("subject: %w", err)
	}
	if _, err := target.ParseScope(string(entry.scope)); err != nil {
		return fmt.Errorf("scope: %w", err)
	}
	if entry.path == "" {
		return fmt.Errorf("path is required")
	}
	if err := entry.contentPath.Validate(); err != nil {
		return fmt.Errorf("content path: %w", err)
	}
	if len(entry.targets) == 0 && !entry.allowsEmptyTargets() {
		return fmt.Errorf("at least one target is required")
	}
	seen := make(map[target.Target]struct{}, len(entry.targets))
	for index, value := range entry.targets {
		parsed, err := target.ParseTarget(string(value))
		if err != nil {
			return fmt.Errorf("target[%d]: %w", index, err)
		}
		if _, duplicate := seen[parsed]; duplicate {
			return fmt.Errorf("duplicate target %q", parsed)
		}
		seen[parsed] = struct{}{}
	}
	return nil
}

func compareOutputInventoryEntries(left OutputInventoryEntry, right OutputInventoryEntry) int {
	leftKey := outputInventoryIdentityKey(left)
	rightKey := outputInventoryIdentityKey(right)
	switch {
	case leftKey < rightKey:
		return -1
	case leftKey > rightKey:
		return 1
	default:
		return 0
	}
}

func outputInventoryIdentityKey(entry OutputInventoryEntry) string {
	return outputInventoryTargetKey(entry.targets) + "\x00" + string(entry.scope) + "\x00" +
		entry.path + "\x00" + string(entry.contentPath) + "\x00" + entry.subject.String() + "\x00" +
		string(entry.entityID.Kind()) + "\x00" + entry.entityID.Name()
}

func outputInventoryEntriesEqual(left OutputInventoryEntry, right OutputInventoryEntry) bool {
	return left.entityID == right.entityID && left.subject == right.subject &&
		slices.Equal(left.targets, right.targets) && left.scope == right.scope &&
		left.path == right.path && left.contentPath == right.contentPath && left.key == right.key && left.declaration == right.declaration &&
		left.resolvedPath == right.resolvedPath && left.hash == right.hash && left.reason == right.reason &&
		left.detail == right.detail && equalRecordedScripts(left.script, right.script)
}

func equalRecordedScripts(a, b *reconcile.ScriptSnapshot) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.RetainInstallation == b.RetainInstallation && slices.Equal(a.PreparedTargets, b.PreparedTargets) &&
		slices.Equal(a.LegacyTargets, b.LegacyTargets) && slices.Equal(a.SubstitutionTargets, b.SubstitutionTargets) &&
		slices.Equal(a.ReferencingTargets, b.ReferencingTargets) && slices.Equal(a.CandidateTargets, b.CandidateTargets)
}

func outputInventoryEntityForSubject(subject topology.SubjectID) entity.ID {
	entityID, ok := topologyprojection.EntityID(subject)
	if !ok {
		return entity.ID{}
	}
	return entityID
}

func (entry OutputInventoryEntry) allowsEmptyTargets() bool {
	return entry.entityID.Kind() == entity.KindHookAsset && (entry.script != nil || entry.reason.IsOwnershipBlock())
}

func (entry OutputInventoryEntry) selected(selection targetselection.Selection) bool {
	if selection.Unfiltered() && entry.allowsEmptyTargets() {
		return true
	}
	return selection.IncludesAny(entry.targets) || entry.script != nil && selection.IncludesAny(entry.script.CandidateTargets)
}

func outputInventoryTargetKey(values []target.Target) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, string(value))
	}
	return strings.Join(parts, "\x00")
}

func cloneOutputInventoryEntries(values []OutputInventoryEntry) []OutputInventoryEntry {
	result := make([]OutputInventoryEntry, len(values))
	for index, value := range values {
		result[index] = value
		result[index].targets = append([]target.Target(nil), value.targets...)
	}
	return result
}
