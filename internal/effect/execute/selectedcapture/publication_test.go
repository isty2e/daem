//go:build darwin || linux

package selectedcapture_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/isty2e/daem/internal/effect/execute/selectedcapture"
	"github.com/isty2e/daem/internal/effect/execute/selectedfile"
	"github.com/isty2e/daem/internal/effect/execute/selectedskill"
	"github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/publication"
	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/test/testkit"
)

func requireImages(t *testing.T, active inventory.ActiveJournal, journal record.SelectedPayloadRecord, want map[string]string) {
	t.Helper()
	wire, err := journal.Encode()
	requireOK(t, err)
	if active.Identity().JournalAuthorityFingerprint() != record.Fingerprint(wire) {
		t.Fatal("capture did not return the selected journal revision")
	}
	images, err := inventory.OpenSelectedPayloads(t.Context(), active, commit.Adapter{}, physicalwork.NewCaptureBudget(nil))
	requireOK(t, err)
	defer func() { requireOK(t, images.Close()) }()
	payloads := journal.Payloads()
	if len(payloads) != len(want) {
		t.Fatalf("published %d images, want %d", len(payloads), len(want))
	}
	for _, p := range payloads {
		var buf bytes.Buffer
		requireOK(t, images.Copy(t.Context(), p, &buf))
		if expected, ok := want[p.Name]; !ok || buf.String() != expected {
			t.Errorf("image %s = %q, want %q", p.Name, buf.String(), expected)
		}
	}
}

func TestSelectedFilesPublishExactlyTheirImages(t *testing.T) {
	f := newCaptureFixture(t)
	testkit.WriteFile(t, f.root, "AGENTS.md", "manual edit")
	journal, plans := f.files(t, target.TargetClaudeCode, target.TargetCodex)
	// A duplicate live plan cannot stand in for the other destination.
	_, err := selectedcapture.File(t.Context(), journal, []selectedfile.Plan{plans[0], plans[0]}, f.opts)
	if err == nil {
		t.Fatal("duplicate accepted")
	}
	testkit.AssertNoRecoveryArtifacts(t, f.root)

	active, err := selectedcapture.File(t.Context(), journal, plans, f.opts)
	requireOK(t, err)
	requireImages(t, active, journal, map[string]string{"0-before": "manual edit", "0-after": "desired", "1-after": "desired"})
	testkit.AssertFileContent(t, filepath.Join(f.root, "AGENTS.md"), "manual edit")
	testkit.AssertPathMissing(t, filepath.Join(f.root, "CLAUDE.md"))

	_, err = selectedcapture.File(t.Context(), journal, plans, f.opts)
	if !errors.Is(err, inventory.ErrInterruptedApply) {
		t.Fatalf("second publication = %v", err)
	}
}

func TestSelectedFileRecordOnlyHasNoImageDirectory(t *testing.T) {
	f := newCaptureFixture(t)
	testkit.WriteFile(t, f.root, "AGENTS.md", "desired")
	journal, plans := f.files(t, target.TargetCodex)
	active, err := selectedcapture.File(t.Context(), journal, plans, f.opts)
	requireOK(t, err)
	requireImages(t, active, journal, nil)
	testkit.AssertPathMissing(t, filepath.Join(active.OperationDir(), record.SkillBlobDirectory))
}

func TestSelectedFileRejectsLateOccupantBeforeCommit(t *testing.T) {
	f := newCaptureFixture(t)
	journal, plans := f.files(t, target.TargetCodex)
	testkit.WriteFile(t, f.root, "AGENTS.md", "late local file")
	active, err := selectedcapture.File(t.Context(), journal, plans, f.opts)
	requireBeforeCommitRefusal(t, f, active, err)
	testkit.AssertFileContent(t, filepath.Join(f.root, "AGENTS.md"), "late local file")
}

func requireBeforeCommitRefusal(t *testing.T, f captureFixture, active inventory.ActiveJournal, err error) {
	t.Helper()
	var attempted *publication.PublicationError
	if err == nil || errors.As(err, &attempted) || active.OperationDir() != "" {
		t.Fatalf("wanted refusal before commit, got directory %q, error %v", active.OperationDir(), err)
	}
	testkit.AssertNoRecoveryArtifacts(t, f.root)
}

func TestSkillCaptureQualifiesOnlyShippedEffects(t *testing.T) {
	f := newCaptureFixture(t)
	host := filepath.Join(f.root, skillDir)
	locked := filepath.Join(f.root, "locked")
	testkit.WriteFile(t, host, "SKILL.md", "edited")
	testkit.WriteFile(t, locked, "SKILL.md", "locked")
	testkit.WriteFile(t, host, "tools/keep", "unchanged")
	testkit.WriteFile(t, locked, "tools/keep", "unchanged")
	journal, plan := f.skill(t, "SKILL.md", "tools/", "tools/keep")
	before, err := plan.QualifyRecoveryListingWork(t.Context())
	requireOK(t, err)
	testkit.WriteFile(t, host, "local-cache", "mine")
	fresh, err := plan.QualifyRecoveryListingWork(t.Context())
	requireOK(t, err)
	if fresh <= before {
		t.Fatalf("new directory entry not charged: %d -> %d", before, fresh)
	}

	active, err := selectedcapture.Skill(t.Context(), journal, []selectedskill.Plan{plan}, f.opts)
	requireOK(t, err)
	requireImages(t, active, journal, map[string]string{"0-0-before": "edited", "0-0-after": "locked"})
	testkit.AssertFileContent(t, filepath.Join(host, "SKILL.md"), "edited")
	testkit.AssertFileContent(t, filepath.Join(host, "local-cache"), "mine")
}

func TestSkillCaptureRejectsStaleSelection(t *testing.T) {
	for _, scenario := range []string{"new child of retired directory", "replaced ancestor", "edited member"} {
		t.Run(scenario, func(t *testing.T) {
			f := newCaptureFixture(t)
			host := filepath.Join(f.root, skillDir)
			testkit.WriteFile(t, host, "old/tool", "old")
			testkit.WriteFile(t, f.root, "locked/SKILL.md", "desired")
			journal, plan := f.skill(t, "old/", "old/tool")
			want := "old"
			switch scenario {
			case "new child of retired directory":
				testkit.WriteFile(t, host, "old/notes", "mine")
			case "replaced ancestor":
				requireOK(t, os.Rename(host, host+".original"))
				testkit.WriteFile(t, host, "old/tool", "old")
			case "edited member":
				want = "new"
				testkit.WriteFile(t, host, "old/tool", want)
			}
			active, err := selectedcapture.Skill(t.Context(), journal, []selectedskill.Plan{plan}, f.opts)
			requireBeforeCommitRefusal(t, f, active, err)
			testkit.AssertFileContent(t, filepath.Join(host, "old/tool"), want)
			testkit.AssertPathMissing(t, filepath.Join(host, "SKILL.md"))
		})
	}
}

// Inject a fault or change during the first post-commit inventory.
type afterPublication struct {
	mutationfs.Reader
	root, directory string
	once            func() error
	atRecord        bool
}

func (r *afterPublication) SnapshotDirectory(ctx context.Context, dir string, limit int) (mutationfs.DirectorySnapshot, error) {
	if r.once != nil && !r.atRecord && dir == r.root {
		_, err := os.Stat(filepath.Join(r.directory, record.FileName))
		if err == nil {
			fault := r.once
			r.once = nil
			if err := fault(); err != nil {
				return mutationfs.DirectorySnapshot{}, err
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return mutationfs.DirectorySnapshot{}, err
		}
	}
	return r.Reader.SnapshotDirectory(ctx, dir, limit)
}

func (r *afterPublication) ReadRegularFileSnapshotUpTo(ctx context.Context, path string, maximum int64) (mutationfs.RegularFileSnapshot, error) {
	if r.once != nil && r.atRecord && path == filepath.Join(r.directory, record.FileName) {
		fault := r.once
		r.once = nil
		if err := fault(); err != nil {
			return mutationfs.RegularFileSnapshot{}, err
		}
	}
	return r.Reader.ReadRegularFileSnapshotUpTo(ctx, path, maximum)
}

func TestSelectedPublicationFailurePreservesCommittedJournal(t *testing.T) {
	for _, scenario := range []string{"reread error", "same-size image corruption", "reopened copy"} {
		t.Run(scenario, func(t *testing.T) {
			f := newCaptureFixture(t)
			testkit.WriteFile(t, f.root, "AGENTS.md", "before")
			journal, plans := f.files(t, target.TargetCodex)
			directory := filepath.Join(f.opts.RecoveryDir, f.id)
			readErr := errors.New("recovery root temporarily unavailable")
			reader := &afterPublication{Reader: f.opts.Filesystem, root: f.opts.RecoveryDir, directory: directory, atRecord: scenario == "reread error"}
			reader.once = func() error {
				switch scenario {
				case "reread error":
					return readErr
				case "reopened copy":
					original := filepath.Join(f.root, "published")
					if err := os.Rename(directory, original); err != nil {
						return err
					}
					return testkit.CopyDirectory(original, directory)
				default:
					return os.WriteFile(filepath.Join(directory, record.SkillBlobDirectory, journal.Blobs()[0].Name), []byte("broken"), record.Mode)
				}
			}
			f.opts.Filesystem = reader
			active, err := selectedcapture.File(t.Context(), journal, plans, f.opts)
			var failure *publication.PublicationError
			if !errors.As(err, &failure) || active.OperationDir() != "" || reader.once != nil {
				t.Fatalf("wanted committed but unusable journal, got %q, %v", active.OperationDir(), err)
			}
			if failure.Directory() != directory || failure.Outcome().State() != mutationfs.CommitOutcomeComplete {
				t.Fatalf("publication reported %q, %s", failure.Directory(), failure.Outcome().State())
			}
			if scenario == "reread error" && !errors.Is(err, readErr) {
				t.Fatalf("lost reread cause: %v", err)
			}
			content, err := journal.Encode()
			requireOK(t, err)
			if !slices.Equal(testkit.ReadFile(t, filepath.Join(directory, record.FileName)), content) {
				t.Fatal("committed record was not retained")
			}
			testkit.AssertFileContent(t, filepath.Join(f.root, "AGENTS.md"), "before")
		})
	}
}
