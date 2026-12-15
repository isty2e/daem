package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	daempaths "github.com/isty2e/daem/internal/paths"
	lock "github.com/isty2e/daem/internal/realization/lock"
	"github.com/isty2e/daem/internal/workflow/attach"
	lockworkflow "github.com/isty2e/daem/internal/workflow/lock"
)

type attachmentPreview struct {
	OriginalHome string `json:"original_home"`
	ObservedHome string `json:"observed_home"`
	Eligible     bool   `json:"eligible"`
	Records      []struct {
		ID          string                           `json:"id"`
		Plugin      string                           `json:"plugin"`
		Observation relationobserve.CorrelationState `json:"observation"`
		Decision    attach.Decision                  `json:"decision"`
	} `json:"records"`
}

func TestAttachExtensionChangesOnlyConfirmedRecords(t *testing.T) {
	fixture := newAttachmentFixture(t)
	alias := filepath.Join(fixture.paths.ManifestRoot, "original-alias")
	if err := os.Symlink(fixture.home, alias); err != nil {
		t.Skipf("directory symlinks are unavailable: %v", err)
	}
	args := fixture.args("figures", "charts")
	args[len(args)-1] = "original-alias"
	exit, preview := previewAttachment(t, args)
	if exit != 0 || !preview.Eligible || preview.OriginalHome != alias || preview.ObservedHome != fixture.home || len(preview.Records) != 2 {
		t.Fatalf("preview exit=%d report=%+v", exit, preview)
	}
	ids := make([]string, 0, len(preview.Records))
	for _, row := range preview.Records {
		ids = append(ids, row.ID)
		if row.Plugin != row.ID+"@official" || row.Observation != relationobserve.StateExactCorrelation {
			t.Fatalf("unexpected observation: %+v", row)
		}
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"charts", "figures"}) {
		t.Fatalf("unexpected selected records: %v", ids)
	}
	fixture.assertUnchanged(t, true)

	var stdout, stderr bytes.Buffer
	if exit := RunWithOptions(args, interactiveRunOptions(strings.NewReader("no\n"), &stdout, &stderr)); exit != 1 {
		t.Fatalf("declined attach exit=%d stdout=%s stderr=%s", exit, &stdout, &stderr)
	}
	fixture.assertUnchanged(t, true)

	stdout.Reset()
	stderr.Reset()
	input := &beforeReadApplyConfirmation{
		reader: strings.NewReader("yes\n"),
		beforeRead: func() error {
			fixture.assertUnchanged(t, true)
			for _, value := range []string{fixture.home, "charts@official", "figures@official"} {
				if !strings.Contains(stdout.String(), value) {
					t.Errorf("confirmation lacked %q: %s", value, &stdout)
				}
			}
			fixture.recordPendingInstall(t, "notes")
			return nil
		},
	}
	if exit := RunWithOptions(args, interactiveRunOptions(input, &stdout, &stderr)); exit != 0 || !input.read {
		t.Fatalf("attach exit=%d prompted=%t stdout=%s stderr=%s", exit, input.read, &stdout, &stderr)
	}
	fixture.assertUnchanged(t, false)

	claims, err := fixture.store.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := fixture.claims.Claims()
	for i, claim := range want {
		if claim.Identity().RelationSubject().Key() != "notes" {
			want[i], err = claim.WithCodexHome(attachmentPathReference(t, fixture.home))
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if !slices.EqualFunc(claims.Claims(), want, durablecarrier.ManagedCarrierClaim.ExactEqual) {
		t.Fatalf("attachment changed more than the selected homes: %v", claims.Claims())
	}
}

func TestAttachExtensionLeavesBatchIntactWithoutEvidenceOrConsent(t *testing.T) {
	for _, scenario := range []struct {
		name        string
		config      string
		observation relationobserve.CorrelationState
		decision    attach.Decision
	}{
		{name: "cache_only", config: "[plugins.\"charts@official\"]\n", observation: relationobserve.StateMissing, decision: attach.NoExactEvidence},
		{name: "unsupported_entry", config: "[plugins.\"charts@official\"]\n[plugins.\"figures@official\"]\nenabled = 3\n", observation: relationobserve.StateUnavailableEvidence, decision: attach.NoExactEvidence},
		{name: "unfinished_install", observation: relationobserve.StateExactCorrelation, decision: attach.UnfinishedWork},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			fixture := newAttachmentFixture(t)
			if scenario.config != "" {
				fixture.write(t, fixture.config, []byte(scenario.config))
			} else {
				fixture.recordPendingInstall(t, "figures")
			}

			args := fixture.args("charts", "figures")
			exit, preview := previewAttachment(t, args)
			if exit != 1 || preview.Eligible || len(preview.Records) != 2 {
				t.Fatalf("blocked preview exit=%d report=%+v", exit, preview)
			}
			for _, row := range preview.Records {
				switch row.ID {
				case "charts":
					if row.Observation != relationobserve.StateExactCorrelation || row.Decision != attach.RecordHome {
						t.Errorf("unaffected selected record: %+v", row)
					}
				case "figures":
					if row.Observation != scenario.observation || row.Decision != scenario.decision {
						t.Errorf("ineligible record: %+v", row)
					}
				default:
					t.Errorf("unexpected record: %+v", row)
				}
			}
			var stdout, stderr bytes.Buffer
			input := &beforeReadApplyConfirmation{reader: strings.NewReader("yes\n"), beforeRead: func() error {
				t.Error("ineligible selection prompted for confirmation")
				return nil
			}}
			if exit := RunWithOptions(args, interactiveRunOptions(input, &stdout, &stderr)); exit != 1 {
				t.Fatalf("blocked attach exit=%d stdout=%s stderr=%s", exit, &stdout, &stderr)
			}
			fixture.assertUnchanged(t, true)
		})
	}
}

func TestAttachExtensionKeepsRecordsAlreadyAtTheSameHome(t *testing.T) {
	fixture := newAttachmentFixture(t)
	var stdout, stderr bytes.Buffer
	confirm := func(args []string) {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		if exit := RunWithOptions(args, interactiveRunOptions(strings.NewReader("yes\n"), &stdout, &stderr)); exit != 0 {
			t.Fatalf("attachment exit=%d stdout=%s stderr=%s", exit, &stdout, &stderr)
		}
	}
	confirm(fixture.args("charts"))
	first, err := fixture.store.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	fixture.write(t, fixture.config, []byte("[plugins.\"figures@official\"]\n"))
	args := fixture.args("charts", "figures")
	exit, preview := previewAttachment(t, args)
	if exit != 0 || !preview.Eligible || len(preview.Records) != 2 {
		t.Fatalf("mixed selection exit=%d report=%+v", exit, preview)
	}
	for _, row := range preview.Records {
		switch row.ID {
		case "charts":
			if row.Decision != attach.AlreadyAtHome || row.Observation != relationobserve.StateMissing {
				t.Errorf("already attached but currently absent: %+v", row)
			}
		case "figures":
			if row.Decision != attach.RecordHome {
				t.Errorf("newly attached record: %+v", row)
			}
		}
	}
	confirm(args)

	want := first.Claims()
	for i, claim := range want {
		if claim.Identity().RelationSubject().Key() == "figures" {
			want[i], err = claim.WithCodexHome(attachmentPathReference(t, fixture.home))
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	second, err := fixture.store.Load(t.Context())
	if err != nil || !slices.EqualFunc(second.Claims(), want, durablecarrier.ManagedCarrierClaim.ExactEqual) {
		t.Fatalf("mixed attachment rewrote existing facts: %v, %v", second.Claims(), err)
	}

	fixture.original[fixture.paths.CarrierClaimRegistryPath] = mustReadAttachmentFile(t, fixture.paths.CarrierClaimRegistryPath)
	stdout.Reset()
	stderr.Reset()
	if exit := runWithoutTerminal(args, &stdout, &stderr); exit != 0 {
		t.Fatalf("repeat attachment exit=%d stdout=%s stderr=%s", exit, &stdout, &stderr)
	}

	other := filepath.Join(fixture.paths.ManifestRoot, "other-home")
	fixture.write(t, filepath.Join(other, "config.toml"), []byte("[plugins.\"figures@official\"]\n"))
	args = fixture.args("figures")
	args[len(args)-1] = other
	exit, preview = previewAttachment(t, args)
	if exit != 1 || preview.Eligible || len(preview.Records) != 1 || preview.Records[0].Decision != attach.DifferentHome {
		t.Fatalf("different home exit=%d report=%+v", exit, preview)
	}
	fixture.assertUnchanged(t, true)
}

func TestAttachExtensionReobservesAfterConfirmation(t *testing.T) {
	for _, scenario := range []string{"entry_removed", "home_retargeted", "install_became_pending"} {
		t.Run(scenario, func(t *testing.T) {
			fixture := newAttachmentFixture(t)
			home := fixture.home
			var change func() error
			switch scenario {
			case "entry_removed":
				change = func() error {
					fixture.write(t, fixture.config, []byte("[plugins.\"charts@official\"]\n"))
					return nil
				}
			case "home_retargeted":
				otherHome := filepath.Join(fixture.paths.ManifestRoot, "other-home")
				fixture.write(t, filepath.Join(otherHome, "config.toml"), fixture.original[fixture.config])
				home = filepath.Join(fixture.paths.ManifestRoot, "original-alias")
				if err := os.Symlink(fixture.home, home); err != nil {
					t.Skipf("directory symlinks are unavailable: %v", err)
				}
				change = func() error {
					if err := os.Remove(home); err != nil {
						return err
					}
					return os.Symlink(otherHome, home)
				}
			case "install_became_pending":
				change = func() error {
					fixture.recordPendingInstall(t, "figures")
					return nil
				}
			}

			var stdout, stderr bytes.Buffer
			input := &beforeReadApplyConfirmation{reader: strings.NewReader("yes\n"), beforeRead: change}
			args := fixture.args("charts", "figures")
			args[len(args)-1] = home
			if exit := RunWithOptions(args, interactiveRunOptions(input, &stdout, &stderr)); exit != 1 || !input.read {
				t.Fatalf("changed observation exit=%d prompted=%t stdout=%s stderr=%s", exit, input.read, &stdout, &stderr)
			}
			fixture.assertUnchanged(t, true)
		})
	}
}

func TestAttachExtensionRejectsUnattendedConsentAndRetainsExplicitRelease(t *testing.T) {
	fixture := newAttachmentFixture(t)
	for _, flags := range [][]string{nil, {"--yes"}} {
		var stdout, stderr bytes.Buffer
		args := append(fixture.args("figures"), flags...)
		if exit := runWithoutTerminal(args, &stdout, &stderr); exit != 2 {
			t.Fatalf("attach without location consent exit=%d stdout=%s stderr=%s", exit, &stdout, &stderr)
		}
	}
	fixture.assertUnchanged(t, true)

	var stdout, stderr bytes.Buffer
	args := []string{"extension", "figures", "--target", "codex", "--scope", "global", "--manifest", fixture.paths.ManifestPath}
	if exit := runWithoutTerminal(append([]string{"unmanage"}, args...), &stdout, &stderr); exit != 0 {
		t.Fatalf("exclude: %d %s", exit, stderr.String())
	}
	kept, err := fixture.store.Load(t.Context())
	if err != nil || !slices.EqualFunc(kept.Claims(), fixture.claims.Claims(), durablecarrier.ManagedCarrierClaim.ExactEqual) {
		t.Fatal("policy edit changed claims", err)
	}
	args = append(append([]string{"release"}, args...), "--yes")
	if exit := runWithoutTerminal(args, &stdout, &stderr); exit != 0 {
		t.Fatalf("release exit=%d stdout=%s stderr=%s", exit, &stdout, &stderr)
	}
	registry, err := fixture.store.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := slices.DeleteFunc(fixture.claims.Claims(), func(claim durablecarrier.ManagedCarrierClaim) bool {
		return claim.Identity().RelationSubject().Key() == "figures"
	})
	if !slices.EqualFunc(registry.Claims(), want, durablecarrier.ManagedCarrierClaim.ExactEqual) {
		t.Fatalf("release did not preserve unrelated claims: %v", registry.Claims())
	}
	if !bytes.Equal(mustReadAttachmentFile(t, fixture.config), fixture.original[fixture.config]) {
		t.Fatal("release changed the plugin configuration")
	}
}

func TestAttachExtensionJSONWithholdsUndisclosableOriginalHome(t *testing.T) {
	fixture := newAttachmentFixture(t)
	const canary = "synthetic-credential-canary"
	args := fixture.args("figures")
	args[len(args)-1] = "token=" + canary

	var stdout, stderr bytes.Buffer
	exit := runWithoutTerminal(append(args, "--dry-run", "--json"), &stdout, &stderr)
	if strings.Contains(stdout.String()+stderr.String(), canary) {
		t.Fatal("attachment disclosed a protected path")
	}
	var result struct {
		Type string `json:"result_type"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &result); exit != 1 || err != nil || result.Type != "cli_error" || stderr.Len() != 0 {
		t.Fatalf("undisclosable attachment exit=%d type=%q error=%v stderr=%s", exit, result.Type, err, &stderr)
	}
	fixture.assertUnchanged(t, true)
}

type attachmentFixture struct {
	paths    daempaths.Paths
	home     string
	config   string
	store    carrierclaim.Store
	claims   durablecarrier.GlobalCarrierClaims
	original map[string][]byte
}

func newAttachmentFixture(t *testing.T) *attachmentFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("CODEX_HOME", filepath.Join(root, "wrong-ambient-home"))
	paths, err := daempaths.Resolve(filepath.Join(root, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "original-home")
	fixture := &attachmentFixture{paths: paths, home: home, config: filepath.Join(home, "config.toml"), original: make(map[string][]byte)}

	manifest := "version = 1\ntargets = [\"codex\"]\n"
	for _, id := range []string{"charts", "figures", "notes"} {
		manifest += "\n[[extension]]\nid = \"" + id + "\"\ncarrier = \"codex-plugin\"\nscope = \"global\"\nsource = { marketplace = \"" + id + "@official\" }\n"
	}
	fixture.write(t, paths.ManifestPath, []byte(manifest))
	result, err := lockworkflow.RunLock(t.Context(), lockworkflow.LockInput{ManifestPath: paths.ManifestPath})
	if err != nil {
		t.Fatal(err)
	}
	fixture.write(t, paths.ManifestPath, []byte("version = 1\ntargets = [\"codex\"]\n"))
	if _, err := lockworkflow.RunLock(t.Context(), lockworkflow.LockInput{ManifestPath: paths.ManifestPath}); err != nil {
		t.Fatal(err)
	}
	fixture.original[paths.LockfilePath] = mustReadAttachmentFile(t, paths.LockfilePath)
	fixture.write(t, fixture.config, []byte("[plugins.\"charts@official\"]\n[plugins.\"figures@official\"]\n[plugins.\"notes@official\"]\n"))
	fixture.write(t, filepath.Join(home, "plugins", "cache", "official", "figures", "1", "content.txt"), []byte("plugin cache\n"))

	fixture.store, err = carrierclaim.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	_, owner, err := fixture.store.LoadForSelectedAuthority(t.Context(), paths.StatefilePath, paths.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	ownerReference := attachmentPathReference(t, paths.StatefilePath)
	for _, subject := range result.Lockfile.Locked.Subjects() {
		identity, admitted, err := durablecarrier.ManagedCarrierIdentityFromLockedRecord(subject)
		if err != nil || !admitted {
			t.Fatalf("claim identity: %t, %v", admitted, err)
		}
		request, err := lock.DelegatedOperationRequest(subject, lock.OperationInstall)
		if err != nil {
			t.Fatal(err)
		}
		claim, err := durablecarrier.NewManagedCarrierClaim(owner, identity, request, durablecarrier.ClaimProvenanceInstalledObserved)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fixture.store.Upsert(t.Context(), claim, ownerReference); err != nil {
			t.Fatal(err)
		}
	}
	fixture.claims, err = fixture.store.Load(t.Context())
	if err != nil || len(fixture.claims.Claims()) != 3 {
		t.Fatalf("seeded claims=%v err=%v", fixture.claims.Claims(), err)
	}
	fixture.original[paths.CarrierClaimRegistryPath] = mustReadAttachmentFile(t, paths.CarrierClaimRegistryPath)
	return fixture
}

func (fixture *attachmentFixture) recordPendingInstall(t *testing.T, id string) {
	t.Helper()
	for _, claim := range fixture.claims.Claims() {
		if claim.Identity().RelationSubject().Key() != id {
			continue
		}
		pending, err := durablecarrier.NewPendingCarrierInstall(claim.Owner(), claim.Identity(), claim.InstallRequest())
		if err != nil {
			t.Fatal(err)
		}
		state, err := durable.NewSnapshot(durable.SnapshotInput{PendingCarrierInstalls: []durablecarrier.PendingCarrierInstall{pending}})
		if err != nil {
			t.Fatal(err)
		}
		content, err := statefile.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		fixture.write(t, fixture.paths.StatefilePath, content)
		return
	}
	t.Fatalf("no fixture claim for %q", id)
}

func (fixture *attachmentFixture) args(ids ...string) []string {
	args := append([]string{"attach", "extension"}, ids...)
	return append(args, "--manifest", fixture.paths.ManifestPath, "--original-home", fixture.home)
}

func (fixture *attachmentFixture) write(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	fixture.original[path] = content
}

func (fixture *attachmentFixture) assertUnchanged(t *testing.T, includeRegistry bool) {
	t.Helper()
	for path, original := range fixture.original {
		if !includeRegistry && path == fixture.paths.CarrierClaimRegistryPath {
			continue
		}
		if !bytes.Equal(mustReadAttachmentFile(t, path), original) {
			t.Errorf("attachment unexpectedly changed %s", path)
		}
	}
	if _, checked := fixture.original[fixture.paths.StatefilePath]; !checked {
		if _, err := os.Stat(fixture.paths.StatefilePath); !os.IsNotExist(err) {
			t.Fatalf("attachment created a statefile or could not inspect it: %v", err)
		}
	}
}

func attachmentPathReference(t *testing.T, path string) pathauthority.Reference {
	t.Helper()
	observed, err := mutation.ObservePersistedDirectoryEntryAuthority(path)
	if err != nil {
		t.Fatal(err)
	}
	reference, err := pathauthority.NewReference(observed.Exact(), path)
	if err != nil {
		t.Fatal(err)
	}
	return reference
}

func mustReadAttachmentFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func previewAttachment(t *testing.T, args []string) (int, attachmentPreview) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	exit := runWithoutTerminal(append(slices.Clone(args), "--dry-run", "--json"), &stdout, &stderr)
	var preview attachmentPreview
	decoder := json.NewDecoder(&stdout)
	if err := decoder.Decode(&preview); err != nil {
		t.Fatalf("preview JSON exit=%d stdout=%s stderr=%s err=%v", exit, &stdout, &stderr, err)
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF || stderr.Len() != 0 {
		t.Fatalf("preview returned extra output: err=%v stderr=%s", err, &stderr)
	}
	return exit, preview
}
