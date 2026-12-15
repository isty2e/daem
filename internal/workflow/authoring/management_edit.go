package authoring

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	"github.com/isty2e/daem/internal/declaration/transaction"
	"github.com/isty2e/daem/internal/declarationartifact"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/lock"
	lockbuild "github.com/isty2e/daem/internal/realization/lock/build"
	"github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/realization/lockfile"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/topology"
	lockgenerate "github.com/isty2e/daem/internal/workflow/lock/generate"
)

// PolicyOperation changes portable intent, never local management.
type PolicyOperation string

const (
	Manage   PolicyOperation = "manage"
	Unmanage PolicyOperation = "unmanage"
)

// PolicyChoice describes the input selected for a returning recipe.
type PolicyChoice struct {
	Resource entity.ID
	Revision artifact.ResolvedRef
	Retained bool
}

// PolicyResult reports the two declarations independently. A retained lock
// can still need synchronization after an independently qualified exclusion.
type PolicyResult struct {
	Operation       PolicyOperation
	Mode            AuthoringMode
	ManifestPath    string
	LockfilePath    string
	Selected        []desired.ManagementUnit
	Changed         []desired.ManagementUnit
	Placements      []PolicyPlacement
	SelectorMembers []entity.ID
	Choices         []PolicyChoice
	Lockfile        LockfileStatus
	NeedsLock       bool
}

type policyCandidate struct {
	manifest    ManifestDocument
	declaration policyDeclaration
	selection   policySelection
	prior       lock.File
	matched     *lockbuild.PolicyLock
	lockfile    LockfileChange
	localPaths  []string
}

// EditManagement plans or publishes only the selected manifest and its
// adjacent lockfile.
func EditManagement(ctx context.Context, options ExecutionOptions, operation PolicyOperation, request PolicyRequest) (result PolicyResult, returnErr error) {
	if ctx == nil || (operation != Manage && operation != Unmanage) || options.LockfilePath != "" {
		return PolicyResult{}, fmt.Errorf("policy edits require a context, manage or unmanage, and the default lockfile")
	}
	write, err := options.Mode.usePersistentCache()
	if err != nil {
		return PolicyResult{}, err
	}
	selection, err := request.Resolve()
	selector := policySelector(selection)
	if err != nil {
		return PolicyResult{}, err
	}
	paths, err := daempaths.Resolve(options.ManifestPath)
	if err != nil {
		return PolicyResult{}, err
	}
	var barrier recoverygate.EffectAuthority
	if write {
		barrier, err = recoverygate.NewEffectAuthority(ctx, paths)
		if err != nil {
			return PolicyResult{}, err
		}
		if err := recoverMetadataFileSetBeforeRead(ctx, paths, paths.LockfilePath, barrier); err != nil {
			return PolicyResult{}, err
		}
	} else if err := recoverygate.RequireFileSetClear(ctx, paths); err != nil {
		return PolicyResult{}, err
	}

	candidate, err := selector.load(ctx, paths, operation)
	if err != nil {
		return PolicyResult{}, err
	}
	var lease authoringLease
	if write {
		lease, err = beginAuthoringMutation(ctx, paths, paths.LockfilePath, candidate.localPaths, barrier)
		if err != nil {
			return PolicyResult{}, err
		}
		defer lease.release(&returnErr)
		current, err := selector.load(ctx, paths, operation)
		if err != nil {
			return PolicyResult{}, err
		}
		if !candidate.selection.units.Equal(current.selection.units) || !slices.Equal(candidate.localPaths, current.localPaths) {
			return PolicyResult{}, mutation.StaleSnapshotError{}
		}
		if err := barrier.Validate(ctx); err != nil {
			return PolicyResult{}, err
		}
		candidate = current
	}

	generation := authoringLockInput(paths)
	if write {
		generation.UsePersistentCache = true
		generation.PreparePersistentCache = lease.prepare
	}
	after, next, err := candidate.plan(ctx, operation, generation)
	if err != nil {
		return PolicyResult{}, err
	}
	if err := declarationmanifest.ValidatePlacement(paths, after.environment); err != nil {
		return PolicyResult{}, err
	}
	if err := candidate.manifest.target.Validate(ctx); err != nil {
		return PolicyResult{}, err
	}
	if err := candidate.lockfile.target.Validate(ctx); err != nil {
		return PolicyResult{}, err
	}

	result = candidate.report(operation, options.Mode, after, next)
	if !write || len(result.Changed) == 0 {
		return result, nil
	}
	written, err := lease.commit(ctx, candidate.manifest.target, after.content, candidate.lockfile)
	if err != nil {
		return PolicyResult{}, err
	}
	result.Lockfile = written.Status()
	return result, nil
}

func (selector policySelector) load(ctx context.Context, paths daempaths.Paths, operation PolicyOperation) (policyCandidate, error) {
	document, err := loadManifestDocument(ctx, paths)
	if err != nil {
		return policyCandidate{}, err
	}
	before, err := readPolicyDeclaration(document.Content)
	if err != nil {
		return policyCandidate{}, err
	}
	if err := declarationmanifest.ValidatePlacement(paths, before.environment); err != nil {
		return policyCandidate{}, err
	}
	env, err := declarationmanifest.ResolveSelectedCarrierSources(paths, before.environment)
	if err != nil {
		return policyCandidate{}, err
	}
	if err := refine.ValidateManagedPathIntent(env); err != nil {
		return policyCandidate{}, err
	}

	target, err := declarationartifact.CaptureMutationTarget(ctx, paths.LockfilePath)
	if err != nil {
		return policyCandidate{}, err
	}
	marker, err := transaction.AuthorityPath(paths.StateDir)
	if err != nil {
		return policyCandidate{}, err
	}
	if err := transaction.RequireDisjointControls(document.target, target, transaction.DeclarationPairControls(paths, marker), physicalwork.NewPathBudget()); err != nil {
		return policyCandidate{}, err
	}
	if err := declarationartifact.RequireDisjointManifest(ctx, document.target.Path(), paths, env); err != nil {
		return policyCandidate{}, err
	}
	if err := rejectAgentConfigControlSourceOverlap(ctx, env.AgentConfigs(), paths.ManifestRoot, document.target, target); err != nil {
		return policyCandidate{}, err
	}
	candidate := policyCandidate{
		manifest: document, declaration: before,
		lockfile: LockfileChange{path: paths.LockfilePath, target: target, stateDir: paths.StateDir, status: LockfileStatusUnchanged},
	}
	content, err := declarationartifact.Read(ctx, paths.LockfilePath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return policyCandidate{}, err
	}
	var prior lock.File
	if err == nil {
		prior, err = lockfile.DecodePlan(ctx, content)
	}
	if err == nil {
		var base lockbuild.PolicyLock
		base, err = lockbuild.MatchPolicyLock(ctx, env, prior, authoringLockInput(paths).BuildOptions())
		if err == nil {
			candidate.prior, candidate.matched = prior, &base
			env = base.Recipes()
		} else if operation == Unmanage && selector.Resources[0].Kind() == entity.KindSkill && len(env.SkillSets()) != 0 {
			// An unrelated stale recipe prevents contraction but need not
			// invalidate the selector's own evidence.
			if expanded, expandErr := prior.Locked.ExpandSkills(env); expandErr == nil {
				candidate.prior = prior
				env = expanded
			}
		}
	}
	if ctx.Err() != nil {
		return policyCandidate{}, ctx.Err()
	}
	if err != nil && operation == Manage {
		return policyCandidate{}, fmt.Errorf("cannot restore policy without a matching lock; run daem lock: %w", err)
	}

	candidate.selection, err = selector.resolve(env)
	if err != nil {
		return policyCandidate{}, err
	}
	if operation == Manage {
		inputs := env.ReturningArtifactSources(candidate.selection.units)
		candidate.localPaths, err = lockgenerate.LocalInputPaths(paths.ManifestRoot, inputs)
		if err != nil {
			return policyCandidate{}, err
		}
	}
	return candidate, nil
}

func (candidate *policyCandidate) plan(ctx context.Context, operation PolicyOperation, generation lockgenerate.Input) (policyDeclaration, *lock.File, error) {
	before := candidate.declaration
	selected := candidate.selection.units
	var after policyDeclaration
	var next *lock.File
	var err error
	if operation == Unmanage {
		after, err = before.exclude(selected)
		if err != nil {
			return policyDeclaration{}, nil, err
		}
		if candidate.matched == nil {
			if selected.Units()[0].Resource().Kind() == entity.KindExtension {
				env, err := declarationmanifest.ResolveSelectedCarrierSources(generation.Paths, after.environment)
				if err != nil {
					return policyDeclaration{}, nil, err
				}
				if _, err := refine.ManagedMCPSubjects(env, generation.MCPEncoder); err != nil {
					return policyDeclaration{}, nil, err
				}
			}
			return after, nil, nil
		}
		next, err = candidate.matched.Contract(ctx, selected)
		if err != nil {
			return policyDeclaration{}, nil, err
		}
	} else {
		restored, err := lockgenerate.Restore(ctx, generation, *candidate.matched, selected)
		if err != nil {
			return policyDeclaration{}, nil, err
		}
		snapshot := restored.Snapshot()
		next = &snapshot
		evidence := policyEvidence{membership: &candidate.prior.Locked}
		if !selected.Units()[0].Key().IsRoot() {
			evidence.sourceKeys = make(map[topology.SubjectID]bool)
			for _, row := range next.Locked.Subjects() {
				evidence.sourceKeys[row.SubjectID()] = true
			}
		}
		after, err = before.manage(selected, evidence)
		if err != nil {
			return policyDeclaration{}, nil, err
		}
		candidate.lockfile.content = restored.Content()
	}
	if next == nil || !lock.BuildDelta(candidate.prior, *next).HasChanges() {
		return after, next, nil
	}
	if bytes.Equal(before.content, after.content) {
		return policyDeclaration{}, nil, fmt.Errorf("unchanged policy would change the lock; run daem lock")
	}
	if err := declarationartifact.RequireDisjointLockfile(ctx, candidate.lockfile.target.Path(), candidate.manifest.Paths, before.environment, after.environment); err != nil {
		return policyDeclaration{}, nil, err
	}
	if operation == Unmanage {
		candidate.lockfile.content, err = lockfile.MarshalContext(ctx, *next)
		if err != nil {
			return policyDeclaration{}, nil, err
		}
	}
	candidate.lockfile.status = LockfileStatusWouldWrite
	return after, next, nil
}

func (candidate policyCandidate) report(operation PolicyOperation, mode AuthoringMode, after policyDeclaration, next *lock.File) PolicyResult {
	before := candidate.declaration.environment.Unmanaged()
	policy := after.environment.Unmanaged()
	result := PolicyResult{
		Operation: operation, Mode: mode, ManifestPath: candidate.manifest.Path, LockfilePath: candidate.lockfile.Path(),
		Selected: candidate.selection.units.Units(), Placements: candidate.selection.placements,
		Lockfile: candidate.lockfile.Status(), NeedsLock: next == nil,
	}
	if operation == Manage {
		result.Changed = before.Without(policy).Units()
	} else {
		result.Changed = policy.Without(before).Units()
	}
	for i, placement := range result.Placements {
		for _, consumer := range placement.Consumers {
			if !policy.ExcludesResource(placement.Resource, placement.Scope, consumer) {
				result.Placements[i].Managed = append(result.Placements[i].Managed, consumer)
			}
		}
	}
	if candidate.prior.Version == 0 {
		return result
	}
	inactive := make(map[entity.ID]bool)
	for _, member := range candidate.prior.Locked.InactiveSkills() {
		inactive[member.ID] = true
	}
	returning := make(map[entity.ID]bool)
	if operation == Manage {
		for _, unit := range result.Changed {
			returning[unit.Resource()] = true
		}
	}

	var previous entity.ID
	for _, unit := range result.Selected {
		id := unit.Resource()
		if id == previous {
			continue
		}
		previous = id
		old, _ := candidate.prior.Locked.ExactSupplySubject(id)
		_, group := old.SkillSetMemberCorrelation()
		if group || inactive[id] {
			result.SelectorMembers = append(result.SelectorMembers, id)
		}
		if !returning[id] {
			continue
		}
		row, _ := next.Locked.ExactSupplySubject(id)
		identity, ok := row.ExactSupply()
		if !ok {
			continue
		}
		prior, active := old.ExactSupply()
		retained := active && prior.Equal(identity) || inactive[id] && identity.ResolvedRef() != ""
		choice := PolicyChoice{Resource: id, Revision: identity.ResolvedRef(), Retained: retained}
		result.Choices = append(result.Choices, choice)
	}
	return result
}
