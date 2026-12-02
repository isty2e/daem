package live

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/topology"
	"github.com/isty2e/daem/test/outputtest"
)

func TestManagedPathEvidenceObservesCanonicalFileAndDirectory(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "AGENTS.md", "instructions\n")
	writeTestFile(t, root, "skills/oracle/SKILL.md", "skill\n")

	requests := []ManagedPathRequest{
		managedPathTestRequest(t, "file", outputtest.Parse(t, "AGENTS.md"), realization.PathProjectionFile),
		managedPathTestRequest(t, "directory", outputtest.Parse(t, "skills/oracle"), realization.PathProjectionDirectory),
	}
	evidence, err := ManagedPathEvidence(context.Background(), managedPathTestResolver(root), requests)
	if err != nil {
		t.Fatalf("ManagedPathEvidence returned error: %v", err)
	}
	if len(evidence) != 2 {
		t.Fatalf("evidence = %#v, want two observations", evidence)
	}
	for _, observed := range evidence {
		if !observed.Exists() || observed.ContentHash() == "" {
			t.Fatalf("evidence = %#v, want present exact content", observed)
		}
	}
}

func TestManagedPathEvidenceSeparatesEntryKindFromInvalidRequest(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "AGENTS.md", "instructions\n")
	if err := os.Mkdir(filepath.Join(root, "directory"), 0o700); err != nil {
		t.Fatal(err)
	}
	resolver := managedPathTestResolver(root)
	file := managedPathTestRequest(t, "file", outputtest.Parse(t, "directory"), realization.PathProjectionFile)
	dir := managedPathTestRequest(t, "tree", outputtest.Parse(t, "AGENTS.md"), realization.PathProjectionDirectory)
	found, err := ManagedPathEvidence(context.Background(), resolver, []ManagedPathRequest{file, dir})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"directory": "directory", "AGENTS.md": "regular file"}
	for _, entry := range found {
		path := entry.Destination().String()
		if !entry.Exists() || entry.WrongKind() != want[path] || entry.ContentHash() != "" {
			t.Fatalf("unexpected evidence for %s: %+v", path, entry)
		}
		delete(want, path)
	}
	if len(want) != 0 {
		t.Fatalf("missing observations: %v", want)
	}

	conflict := file
	conflict.ContentKind = realization.PathProjectionDirectory
	if _, err := ManagedPathEvidence(context.Background(), resolver, []ManagedPathRequest{file, conflict}); err == nil {
		t.Fatal("accepted conflicting observation requests")
	}
}

func managedPathTestRequest(
	t *testing.T,
	name string,
	destination output.Destination,
	contentKind realization.PathProjectionContentKind,
) ManagedPathRequest {
	t.Helper()
	subject, err := topology.NewSubjectID(topology.SubjectProjection, "test.managed-path", name)
	if err != nil {
		t.Fatal(err)
	}
	return ManagedPathRequest{Subject: subject, Destination: destination, ContentKind: contentKind}
}

func managedPathTestResolver(root string) DestinationResolver {
	return func(destination output.Destination) (string, error) {
		return filepath.Join(root, filepath.FromSlash(destination.RelativePath())), nil
	}
}
