//go:build darwin || linux

package selectedcapture_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/execute/selectedcapture"
	"github.com/isty2e/daem/internal/effect/execute/selectedfile"
	"github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
	"github.com/isty2e/daem/test/testkit"
)

func TestSelectedHookAssetCapturesModeOnlyReplacement(t *testing.T) {
	f := newCaptureFixture(t)
	const payload = "asset"
	testkit.WriteFile(t, f.root, "locked", payload)
	view, source := f.source(t, artifact.ArtifactKindFile)
	outputHash := artifact.HashFileContentWithExecutable([]byte(payload), true)
	consumers := []target.Target{target.TargetClaudeCode}
	projection, err := profile.HookAssetPlacementFor(target.ScopeProject, consumers)
	requireOK(t, err)
	id, err := entity.New(entity.KindHookAsset, "format")
	requireOK(t, err)
	dest, err := projection.Destination(id.Name(), outputHash)
	requireOK(t, err)
	subject, err := topologyprojection.Subject(id, projection.ID())
	requireOK(t, err)
	state, err := durable.NewManagedPathState(subject, consumers, target.ScopeProject, dest, artifact.InstalledFileHash([]byte(payload)), realization.PathProjectionFile, realization.PathPermissionsExact, 0o700)
	requireOK(t, err)

	testkit.WriteFile(t, f.root, dest.RelativePath(), payload)
	bound, err := f.space.Resolve(target.ScopeProject, dest)
	requireOK(t, err)
	p, err := selectedfile.Prepare(t.Context(), selectedfile.Options{Namespace: f.space, Destination: bound, Installed: state, Source: view, Desired: source, OutputHash: outputHash, Executable: true, Filesystem: commit.Adapter{}})
	requireOK(t, err)
	snap := snapshot(t, state)
	journal, err := record.NewSelectedFile(f.id, snap, snap, []record.SelectedFilePlacement{p.Placement()}, statefile.Codec{})
	requireOK(t, err)
	active, err := selectedcapture.File(t.Context(), journal, []selectedfile.Plan{p}, f.opts)
	requireOK(t, err)

	saved, ok := active.Record().SelectedFile()
	if !ok {
		t.Fatal("missing selected-file journal")
	}
	row := saved.Placements()[0]
	if row.Before.Mode != 0o600 || row.After.Mode != 0o700 {
		t.Fatalf("recorded modes %o -> %o", row.Before.Mode, row.After.Mode)
	}
	requireImages(t, active, journal, map[string]string{"0-before": payload, "0-after": payload})
	live, err := os.Stat(filepath.Join(f.root, dest.RelativePath()))
	requireOK(t, err)
	if live.Mode().Perm() != 0o600 {
		t.Fatalf("capture changed host mode to %o", live.Mode().Perm())
	}
}
