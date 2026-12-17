package cache

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCacheAncestorAliasDoesNotDependOnExistingSuffix(t *testing.T) {
	root := t.TempDir()
	physical := filepath.Join(root, "project")
	alias := filepath.Join(root, "alias")
	if err := os.Mkdir(physical, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("project", alias); err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(alias, ".daem", "cache", "sources")
	before, err := CanonicalRootPath(selected)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(physical, ".daem", "cache", "sources"), 0o700); err != nil {
		t.Fatal(err)
	}
	after, err := CanonicalRootPath(selected)
	if err != nil || before != after {
		t.Fatalf("cache root changed with directory existence: %q -> %q, %v", before, after, err)
	}
	if err := os.RemoveAll(filepath.Join(physical, ".daem", "cache", "sources")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(physical, filepath.Join(physical, ".daem", "cache", "sources")); err != nil {
		t.Fatal(err)
	}
	if _, err := CanonicalRootPath(selected); err == nil {
		t.Fatal("selected cache-root link was accepted")
	}
}

func TestCacheCreationRespectsPhysicalAncestors(t *testing.T) {
	root := t.TempDir()
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "daem")
	nested := filepath.Join(alias, "daem", "sources")

	if creates, err := CreatesDirectory(nested, state); err != nil || !creates {
		t.Fatalf("cache via alias would create the missing directory: %v, %v", creates, err)
	}
	if creates, err := CreatesDirectory(filepath.Join(root, "daem-cache", "sources"), state); err != nil || creates {
		t.Fatalf("independent cache must stay usable: %v, %v", creates, err)
	}
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if creates, err := CreatesDirectory(nested, state); err != nil || creates {
		t.Fatalf("existing directory allows reuse: %v, %v", creates, err)
	}
}
