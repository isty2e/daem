package gitcli

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/test/testkit/gittransport"
)

const pinnedTestLocator = "ssh://git.example.invalid/repository.git"

func TestRemotePinReusesVerifiedExportAndRepositoryWithoutTransport(t *testing.T) {
	for _, format := range []gitObjectFormat{gitObjectFormatSHA1, gitObjectFormatSHA256} {
		t.Run(string(format), func(t *testing.T) {
			root, origin, transport, resolver := setupPinnedRemote(t, format)
			writeGitTestFile(t, origin, "skills/one/SKILL.md", "one\n")
			writeGitTestFile(t, origin, "skills/two/SKILL.md", "two\n")
			commit := commitAll(t, origin, "seed remote pin")

			firstSource := mustGitSource(t, pinnedTestLocator, "skills/one", commit)
			first, err := resolver.Resolve(t.Context(), firstSource, noOperationOptions)
			if err != nil {
				t.Fatal(err)
			}
			if transport.Contacts(t) == 0 {
				t.Fatal("cold resolution did not contact origin")
			}

			transport.GoOffline(t)
			before := transport.Contacts(t)
			resolver, err = NewResolver(filepath.Join(root, "cache"))
			if err != nil {
				t.Fatal(err)
			}
			cached, err := resolver.Resolve(t.Context(), firstSource, noOperationOptions)
			if err != nil || cached.Identity() != first.Identity() {
				t.Fatalf("verified export identity changed: %v, err=%v", cached.Identity(), err)
			}
			secondSource := mustGitSource(t, pinnedTestLocator, "skills/two", commit)
			second, err := resolver.Resolve(t.Context(), secondSource, noOperationOptions)
			if err != nil {
				t.Fatalf("export a new path from cached objects: %v", err)
			}
			if got := string(mustReadGitResolutionFile(t, second, "SKILL.md")); got != "two\n" {
				t.Fatalf("new export = %q, want cached commit content", got)
			}
			listing, err := resolver.ListSourceRoot(t.Context(), mustGitSource(t, pinnedTestLocator, "skills", commit), noOperationOptions)
			if err != nil || listing.ResolvedRef() != artifact.ResolvedRef(commit) || !slices.Equal(listing.ChildNames(), []string{"one", "two"}) {
				t.Fatalf("pinned listing = %v, err = %v", listing, err)
			}
			if got := transport.Contacts(t); got != before {
				t.Fatalf("cached pin contacted the remote: %d new calls", got-before)
			}

			other := mustGitSource(t, "ssh://git.example.invalid/other.git", "skills/one", commit)
			if _, err := resolver.Resolve(t.Context(), other, noOperationOptions); err == nil {
				t.Fatal("the same commit was incorrectly reused for a different locator")
			}
			if got := transport.Contacts(t); got == before {
				t.Fatal("a different, uncached locator did not attempt normal acquisition")
			}
		})
	}
}

func TestRemotePinMissingObjectsAreNotAnAbsentPath(t *testing.T) {
	requireGitRefetch(t)
	_, origin, transport, resolver := setupPinnedRemote(t, gitObjectFormatSHA1)
	writeGitTestFile(t, origin, ".gitattributes", "group/selected/ignored export-ignore\n")
	writeGitTestFile(t, origin, "group/selected/content", "keep\n")
	writeGitTestFile(t, origin, "group/selected/ignored", "ignore\n")
	writeGitTestFile(t, origin, "warm/file", "warm\n")
	commit := commitAll(t, origin, "seed archive inputs")
	warmSource := mustGitSource(t, pinnedTestLocator, "warm", commit)
	warm, err := resolver.Resolve(t.Context(), warmSource, noOperationOptions)
	if err != nil {
		t.Fatal(err)
	}

	// The pinned commit no longer matches any advertised ref. A normal
	// server can supply its objects through the new tip, not a direct want.
	writeGitTestFile(t, origin, "group/selected/content", "later content\n")
	commitAll(t, origin, "advance remote past the pin")

	cache := resolver.repositoryPath(pinnedTestLocator)
	removePinnedTestObject(t, cache, commit+":.gitattributes")

	before := transport.Contacts(t)
	got, err := resolver.Resolve(t.Context(), warmSource, noOperationOptions)
	if err != nil || got.Identity() != warm.Identity() {
		t.Fatalf("recover verified export from incomplete repo: %v, err=%v", got.Identity(), err)
	}
	absent := mustGitSource(t, pinnedTestLocator, "warm/absent", commit)
	for _, attempt := range []func() error{
		func() error { _, err := resolver.Resolve(t.Context(), absent, noOperationOptions); return err },
		func() error { _, err := resolver.ListSourceRoot(t.Context(), absent, noOperationOptions); return err },
	} {
		if err := attempt(); err == nil || !strings.Contains(err.Error(), "git source path \"warm/absent\" does not exist at "+commit) {
			t.Fatalf("absent path not distinguished from missing objects: %v", err)
		}
	}
	if got := transport.Contacts(t); got != before {
		t.Fatalf("verified export or absent path retried transport: %d new calls", got-before)
	}

	coldExport := mustGitSource(t, pinnedTestLocator, "group/selected", commit)
	exported, err := resolver.Resolve(t.Context(), coldExport, noOperationOptions)
	if err != nil {
		t.Fatalf("missing archive attributes were not fetched: %v", err)
	}
	if got := string(mustReadGitResolutionFile(t, exported, "content")); got != "keep\n" {
		t.Fatalf("export kept unexpected content %q", got)
	}
	if _, err := exported.View().ReadFile(t.Context(), "ignored", 1024); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing attributes changed the exported selection: %v", err)
	}
	if got := transport.Contacts(t); got != before+1 {
		t.Fatalf("replenishing the pinned archive used %d upstream calls, want 1", got-before)
	}
}

func TestRemotePinListingReplenishesMissingAncestorTree(t *testing.T) {
	requireGitRefetch(t)
	_, origin, transport, resolver := setupPinnedRemote(t, gitObjectFormatSHA1)
	writeGitTestFile(t, origin, "group/selected/content", "keep\n")
	commit := commitAll(t, origin, "seed listing")
	selected := mustGitSource(t, pinnedTestLocator, "group/selected", commit)
	if _, err := resolver.Resolve(t.Context(), selected, noOperationOptions); err != nil {
		t.Fatal(err)
	}

	writeGitTestFile(t, origin, "group/selected/content", "later content\n")
	commitAll(t, origin, "advance remote past the pin")
	removePinnedTestObject(t, resolver.repositoryPath(pinnedTestLocator), commit+":group")

	before := transport.Contacts(t)
	listed, err := resolver.ListSourceRoot(t.Context(), selected, noOperationOptions)
	if err != nil || !listed.IsDirectory() || listed.ResolvedRef() != artifact.ResolvedRef(commit) {
		t.Fatalf("listing after replenishing missing ancestor tree: %v, err=%v", listed, err)
	}
	if got := transport.Contacts(t); got != before+1 {
		t.Fatalf("listing incomplete pin used %d upstream calls, want 1", got-before)
	}
}

func TestRemotePinReplenishesAnUnadvertisedCommitByID(t *testing.T) {
	requireGitRefetch(t)
	_, origin, transport, resolver := setupPinnedRemote(t, gitObjectFormatSHA1)
	writeGitTestFile(t, origin, "base", "base\n")
	commitAll(t, origin, "base")
	runGitTestCommand(t, origin, "checkout", "-b", "selectable")
	writeGitTestFile(t, origin, "selected", "pinned bytes\n")
	pin := commitAll(t, origin, "selected revision")

	sourceSpec := mustGitSource(t, pinnedTestLocator, "selected", pin)
	resolver = resolver.WithRepositorySnapshotSession()
	if _, err := resolver.ListSourceRoot(t.Context(), sourceSpec, noOperationOptions); err != nil {
		t.Fatal(err)
	}

	runGitTestCommand(t, origin, "checkout", "main")
	runGitTestCommand(t, origin, "branch", "-D", "selectable")
	runGitTestCommand(t, origin, "config", "uploadpack.allowAnySHA1InWant", "true")
	removePinnedTestObject(t, resolver.repositoryPath(pinnedTestLocator), pin+":selected")

	before := transport.Contacts(t)
	resolution, err := resolver.Resolve(t.Context(), sourceSpec, noOperationOptions)
	if err != nil {
		t.Fatalf("replenish the unadvertised pin: %v", err)
	}
	if got := string(mustReadGitResolutionFile(t, resolution, ".")); got != "pinned bytes\n" {
		t.Fatalf("resolved unadvertised pin = %q", got)
	}
	if got := transport.Contacts(t); got != before+2 {
		t.Fatalf("unadvertised pin made %d calls, want one refresh of refs and one by ID", got-before)
	}
}

func TestRemotePinKeepsColdAndSymbolicAcquisitionFresh(t *testing.T) {
	_, origin, transport, resolver := setupPinnedRemote(t, gitObjectFormatSHA1)
	writeGitTestFile(t, origin, "skill/SKILL.md", "one\n")
	first := commitAll(t, origin, "first")
	runGitTestCommand(t, origin, "tag", "release")
	for _, ref := range []string{"refs/heads/main", "refs/tags/release"} {
		firstArtifact, err := resolver.Resolve(t.Context(), mustGitSource(t, pinnedTestLocator, "skill", ref), noOperationOptions)
		if err != nil || firstArtifact.Identity().ResolvedRef() != artifact.ResolvedRef(first) {
			t.Fatalf("initial %s resolution: %v, err=%v", ref, firstArtifact.Identity(), err)
		}
	}

	writeGitTestFile(t, origin, "skill/SKILL.md", "two\n")
	second := commitAll(t, origin, "second")
	runGitTestCommand(t, origin, "tag", "-f", "release")
	for _, ref := range []string{second, "refs/heads/main", "refs/tags/release"} {
		before := transport.Contacts(t)
		resolution, err := resolver.Resolve(t.Context(), mustGitSource(t, pinnedTestLocator, "skill", ref), noOperationOptions)
		if err != nil || resolution.Identity().ResolvedRef() != artifact.ResolvedRef(second) {
			t.Fatalf("later %s resolution: %v, err=%v", ref, resolution.Identity(), err)
		}
		if transport.Contacts(t) == before {
			t.Fatalf("%s did not attempt fresh acquisition", ref)
		}
	}
}

func TestRemotePinRejectsRepositoryAuthorityWithoutTransport(t *testing.T) {
	_, origin, transport, resolver := setupPinnedRemote(t, gitObjectFormatSHA1)
	writeGitTestFile(t, origin, "skill/SKILL.md", "one\n")
	commit := commitAll(t, origin, "seed exact source")
	sourceSpec := mustGitSource(t, pinnedTestLocator, "skill", commit)
	if _, err := resolver.Resolve(t.Context(), sourceSpec, noOperationOptions); err != nil {
		t.Fatal(err)
	}

	cache := resolver.repositoryPath(pinnedTestLocator)
	if err := os.Remove(filepath.Join(cache, repositoryCacheRecordName)); err != nil {
		t.Fatal(err)
	}
	before := transport.Contacts(t)
	if _, err := resolver.Resolve(t.Context(), sourceSpec, noOperationOptions); err == nil || !strings.Contains(err.Error(), "cache authority record") {
		t.Fatalf("unowned repository was treated as a miss or hit: %v", err)
	}
	if transport.Contacts(t) != before {
		t.Fatal("an unowned cache authorized upstream work")
	}
}

func TestRemotePinRejectsDamagedCommitWithoutTransport(t *testing.T) {
	_, origin, transport, resolver := setupPinnedRemote(t, gitObjectFormatSHA1)
	writeGitTestFile(t, origin, "file", "exact source\n")
	commit := commitAll(t, origin, "seed exact source")
	sourceSpec := mustGitSource(t, pinnedTestLocator, "file", commit)
	if _, err := resolver.Resolve(t.Context(), sourceSpec, noOperationOptions); err != nil {
		t.Fatal(err)
	}

	cache := resolver.repositoryPath(pinnedTestLocator)
	object := filepath.Join(cache, "objects", commit[:2], commit[2:])
	if err := os.Remove(object); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(object, []byte("damaged loose object\n"), 0o400); err != nil {
		t.Fatal(err)
	}

	before := transport.Contacts(t)
	if _, err := resolver.Resolve(t.Context(), sourceSpec, noOperationOptions); err == nil {
		t.Fatal("resolved from a repository with a damaged commit object")
	}
	if transport.Contacts(t) != before {
		t.Fatal("a damaged commit was treated as a missing object and attempted transport")
	}
}

func setupPinnedRemote(t *testing.T, format gitObjectFormat) (root, origin string, transport gittransport.SSH, resolver Resolver) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("descriptor-relative Git execution and POSIX test transport are unavailable")
	}
	requireGit(t)
	root = t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_COUNT", "2")
	t.Setenv("GIT_CONFIG_KEY_0", "fetch.unpackLimit")
	t.Setenv("GIT_CONFIG_VALUE_0", "1000")
	t.Setenv("GIT_CONFIG_KEY_1", "gc.auto")
	t.Setenv("GIT_CONFIG_VALUE_1", "0")
	if format == gitObjectFormatSHA256 {
		requireSHA256Git(t)
		origin = initSHA256GitRepository(t, root)
	} else {
		origin = initGitRepository(t, root)
	}

	transport = gittransport.ServeSSH(t, origin)
	resolver, err := NewResolver(filepath.Join(root, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	return root, origin, transport, resolver
}

func requireGitRefetch(t *testing.T) {
	t.Helper()
	help, _ := exec.Command(gitExecutable, "fetch", "-h").CombinedOutput()
	if !strings.Contains(string(help), "--refetch") {
		t.Skip("git fetch --refetch is unavailable")
	}
}

func removePinnedTestObject(t *testing.T, cache string, expression string) {
	t.Helper()
	object := strings.TrimSpace(runGitTestCommand(t, cache, "rev-parse", "--verify", expression))
	if !isGitObjectID(object) {
		t.Fatalf("cannot remove unexpected object id %q", object)
	}
	if err := os.Remove(filepath.Join(cache, "objects", object[:2], object[2:])); err != nil {
		t.Fatal(err)
	}
}
