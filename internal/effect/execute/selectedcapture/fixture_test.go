//go:build darwin || linux

package selectedcapture_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/execute/selectedcapture"
	"github.com/isty2e/daem/internal/effect/execute/selectedfile"
	"github.com/isty2e/daem/internal/effect/execute/selectedskill"
	"github.com/isty2e/daem/internal/effect/journal/publication"
	"github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/testkit"
)

type captureFixture struct {
	root  string
	id    string
	space mutationnamespace.Namespace
	opts  selectedcapture.Options
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newCaptureFixture(t *testing.T) captureFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	requireOK(t, err)
	budget := physicalwork.NewCaptureBudget(nil)
	phase, err := physicalwork.NewTraversalPhase(budget)
	requireOK(t, err)
	space, err := mutationnamespace.New(func(d output.Destination, _ rootedpath.PhysicalTraversalBudget) (string, error) {
		return filepath.Join(root, d.RelativePath()), nil
	}, phase)
	requireOK(t, err)
	project, err := rootedpath.CaptureRootBounded(root, physicalwork.MaximumPhysicalPathDepth, budget)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, project.Close()) })
	requireOK(t, space.BindProject(project, nil))
	t.Cleanup(func() { requireOK(t, space.Close()) })

	id := publication.OperationID(time.Unix(0, 0))
	recoveryDir := filepath.Join(root, ".daem", "recovery")
	requireOK(t, os.MkdirAll(recoveryDir, 0o700))
	entry, err := rootedpath.BindSelectedEntryAuthorityBounded(project, root, filepath.Join(recoveryDir, id), physicalwork.MaximumPhysicalPathDepth, budget)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, entry.Close()) })
	return captureFixture{root, id, space, selectedcapture.Options{RecoveryDir: recoveryDir, OperationAuthority: entry, Filesystem: commit.Adapter{}, Budget: budget}}
}

func (f captureFixture) source(t *testing.T, kind artifact.ArtifactKind) (access.View, artifact.ExactIdentity) {
	t.Helper()
	view, err := access.OpenNoFollowView(filepath.Join(f.root, "locked"))
	requireOK(t, err)
	hash, err := view.Hash(t.Context())
	requireOK(t, err)
	locked, err := artifact.NewExactIdentity("fixture:locked", "", kind, hash)
	requireOK(t, err)
	return view, locked
}

func snapshot(t *testing.T, paths ...durable.ManagedPathState) durable.Snapshot {
	t.Helper()
	snap, err := durable.NewSnapshot(durable.SnapshotInput{ManagedPaths: paths})
	requireOK(t, err)
	return snap
}

// Each requested target is a distinct managed placement of the same declaration.
func (f captureFixture) files(t *testing.T, targets ...target.Target) (record.SelectedFile, []selectedfile.Plan) {
	t.Helper()
	testkit.WriteFile(t, f.root, "locked", "desired")
	view, locked := f.source(t, artifact.ArtifactKindFile)
	id, err := entity.New(entity.KindInstructions, "format")
	requireOK(t, err)
	var before, after []durable.ManagedPathState
	var placements []record.SelectedFilePlacement
	var plans []selectedfile.Plan
	for _, consumer := range targets {
		name := "AGENTS.md"
		if consumer == target.TargetClaudeCode {
			name = "CLAUDE.md"
		}
		dest, err := output.Parse(name)
		requireOK(t, err)
		projection, err := profile.ManagedFilePlacementFor(id.Kind(), consumer, target.ScopeProject, dest)
		requireOK(t, err)
		subject, err := topologyprojection.Subject(id, projection.ID())
		requireOK(t, err)
		state := func(hash artifact.ContentHash) durable.ManagedPathState {
			row, err := durable.NewManagedPathState(subject, []target.Target{consumer}, target.ScopeProject, dest, hash, realization.PathProjectionFile, realization.PathPermissionsExecutableClass, 0)
			requireOK(t, err)
			return row
		}
		old := state(artifact.InstalledFileHash([]byte("baseline")))
		bound, err := f.space.Resolve(target.ScopeProject, dest)
		requireOK(t, err)
		plan, err := selectedfile.Prepare(t.Context(), selectedfile.Options{Namespace: f.space, Destination: bound, Installed: old, Source: view, Desired: locked, OutputHash: locked.ContentHash(), Filesystem: commit.Adapter{}})
		requireOK(t, err)
		before = append(before, old)
		after = append(after, state(plan.Placement().DesiredInstalled))
		placements = append(placements, plan.Placement())
		plans = append(plans, plan)
	}
	journal, err := record.NewSelectedFile(f.id, snapshot(t, before...), snapshot(t, after...), placements, statefile.Codec{})
	requireOK(t, err)
	return journal, plans
}

const skillDir = ".agents/skills/format"

func (f captureFixture) skill(t *testing.T, installed ...string) (record.Skill, selectedskill.Plan) {
	t.Helper()
	view, locked := f.source(t, artifact.ArtifactKindDirectory)
	members, err := artifact.NewTreeMembers(installed)
	requireOK(t, err)
	dest, err := output.NewDestination(output.RootProject, skillDir)
	requireOK(t, err)
	bound, err := f.space.Resolve(target.ScopeProject, dest)
	requireOK(t, err)
	plan, err := selectedskill.Prepare(t.Context(), selectedskill.Options{Namespace: f.space, Destination: bound, Installed: members, Source: view, Desired: locked, Filesystem: commit.Adapter{}})
	requireOK(t, err)

	id, err := entity.New(entity.KindSkill, "format")
	requireOK(t, err)
	subject, err := topologyprojection.Subject(id, "skill.project.agents")
	requireOK(t, err)
	state := func(source string, m artifact.TreeMembers) durable.Snapshot {
		hash := artifact.ContentHash(testkit.InstalledHash(t, source))
		row, err := durable.NewManagedPathState(subject, []target.Target{target.TargetCodex}, target.ScopeProject, dest, hash, realization.PathProjectionDirectory, realization.PathPermissionsNone, 0)
		requireOK(t, err)
		row, err = row.WithTreeMembers(m)
		requireOK(t, err)
		return snapshot(t, row)
	}
	journal, err := record.NewSkill(f.id, state(bound.HostPath(), members), state(filepath.Join(f.root, "locked"), plan.Membership()), []record.SkillPlacement{plan.Placement()}, statefile.Codec{})
	requireOK(t, err)
	return journal, plan
}
