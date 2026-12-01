package managed_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/output/hostpath/managed"

	observecodexplugin "github.com/isty2e/daem/internal/assurance/observe/codexplugin"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/hostpath"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
	nativehostpath "github.com/isty2e/daem/internal/output/hostpath/native"
	pihostpath "github.com/isty2e/daem/internal/output/hostpath/pi"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/target"
)

func TestResolverComposesHostRootsWithEveryGenericRoot(t *testing.T) {
	piRoot := filepath.Join(t.TempDir(), "missing Pi root")
	codexRoot := filepath.Join(t.TempDir(), "missing Codex root")
	home := t.TempDir()
	projectRoot := t.TempDir()
	dataRoot := filepath.Join(projectRoot, ".daem")
	t.Setenv(pihostpath.AgentRootEnvironmentVariable, piRoot)
	t.Setenv(codexhostpath.HomeEnvironmentVariable, codexRoot)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	paths := operationPaths(t, projectRoot)
	paths, err := paths.WithDataDir(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	resolver := managed.Resolver(paths, nil)

	cases := []struct {
		name     string
		portable string
		want     string
	}{
		{name: "legacy Pi MCP exception", portable: aggregate.PiGlobalMCPConfigPath, want: filepath.Join(piRoot, "mcp.json")},
		{name: "Pi host root", portable: "@pi-agent/agents/reviewer.md", want: filepath.Join(piRoot, "agents", "reviewer.md")},
		{name: "Codex host root", portable: "@codex-home/config.toml", want: filepath.Join(codexRoot, "config.toml")},
		{name: "project root", portable: ".pi/AGENTS.md", want: filepath.Join(projectRoot, ".pi", "AGENTS.md")},
		{name: "home root", portable: "~/.agents/AGENTS.md", want: filepath.Join(home, ".agents", "AGENTS.md")},
		{name: "old Pi home destination", portable: "~/.pi/agent/AGENTS.md", want: filepath.Join(home, ".pi", "agent", "AGENTS.md")},
		{name: "old Codex home destination", portable: "~/.codex/config.toml", want: filepath.Join(codexRoot, "config.toml")},
		{name: "data root", portable: "@data/hook-assets/example", want: filepath.Join(dataRoot, "hook-assets", "example")},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			destination, err := output.Parse(test.portable)
			if err != nil {
				t.Fatal(err)
			}
			got, err := resolver.Resolve(destination)
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("Resolve(%q) = %q, want %q", test.portable, got, test.want)
			}
		})
	}
}

func TestResolverKeepsHostRootErrorsTargetSpecific(t *testing.T) {
	piRoot := t.TempDir()
	codexRoot := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	projectRoot := t.TempDir()

	t.Setenv(pihostpath.AgentRootEnvironmentVariable, "file://%zz")
	t.Setenv(codexhostpath.HomeEnvironmentVariable, codexRoot)
	resolver := managed.Resolver(operationPaths(t, projectRoot), nil)
	if _, err := resolver.Resolve(mustDestination(t, "@codex-home/config.toml")); err != nil {
		t.Fatalf("invalid Pi root blocked Codex resolution: %v", err)
	}
	if _, err := resolver.Resolve(mustDestination(t, "~/.agents/AGENTS.md")); err != nil {
		t.Fatalf("invalid Pi root blocked generic home resolution: %v", err)
	}
	if _, err := resolver.Resolve(mustDestination(t, "@pi-agent/agents/reviewer.md")); err == nil {
		t.Fatal("Pi root resolution ignored its invalid configured root")
	}

	t.Setenv(pihostpath.AgentRootEnvironmentVariable, piRoot)
	t.Setenv(codexhostpath.HomeEnvironmentVariable, "relative-codex-root")
	invalid := operationPaths(t, projectRoot)
	invalid.ManifestRoot = "relative-workdir"
	resolver = managed.Resolver(invalid, nil)
	if _, err := resolver.Resolve(mustDestination(t, "@pi-agent/agents/reviewer.md")); err != nil {
		t.Fatalf("invalid Codex work directory blocked Pi resolution: %v", err)
	}
	if _, err := resolver.Resolve(mustDestination(t, "~/.agents/AGENTS.md")); err != nil {
		t.Fatalf("invalid Codex work directory blocked generic home resolution: %v", err)
	}
	if _, err := resolver.Resolve(mustDestination(t, "@codex-home/config.toml")); err == nil {
		t.Fatal("Codex root resolution ignored its invalid operation working directory")
	}
}

func TestCodexAdaptersUseTheCapturedRelativeHome(t *testing.T) {
	workDir := t.TempDir()
	t.Setenv(codexhostpath.HomeEnvironmentVariable, "relative Codex root")
	root := filepath.Join(workDir, "relative Codex root")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}

	paths := operationPaths(t, workDir)
	t.Setenv(codexhostpath.HomeEnvironmentVariable, filepath.Join(t.TempDir(), "different root"))
	destination := mustDestination(t, "@codex-home/config.toml")
	want := filepath.Join(root, "config.toml")
	if got, err := managed.Resolver(paths, nil).Resolve(destination); err != nil || got != want {
		t.Fatalf("managed config path = %q, %v; want %q", got, err, want)
	}

	binding, err := configuration.RootBindingForAlias(configuration.AliasInput{
		Target: target.TargetCodex, Scope: target.ScopeGlobal, Destination: destination,
	})
	if err != nil {
		t.Fatal(err)
	}
	locations, err := nativehostpath.CaptureLocationsForPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	if selection, err := locations.Resolve(binding.RootReference()); err != nil || selection.Path() != root {
		t.Fatalf("native home = %q, %v; want %q", selection.Path(), err, root)
	}

	host, err := observecodexplugin.ResolveSelectedHostPaths(paths)
	if err != nil {
		t.Fatal(err)
	}
	physical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if host.ConfigPath() != filepath.Join(physical, "config.toml") {
		t.Fatalf("plugin config path = %q; want within %q", host.ConfigPath(), physical)
	}
}

func TestGenericResolverDoesNotInventHostRootMappings(t *testing.T) {
	resolver := hostpath.NewResolver(t.TempDir())
	for _, portable := range []string{"@pi-agent/agents/reviewer.md", "@codex-home/config.toml"} {
		destination := mustDestination(t, portable)
		if _, err := resolver.Resolve(destination); err == nil {
			t.Fatalf("generic resolver invented a physical mapping for %q", portable)
		}
	}
}

func operationPaths(t *testing.T, workDir string) daempaths.Paths {
	t.Helper()
	paths, err := daempaths.Resolve(filepath.Join(workDir, "daem.toml"))
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func mustDestination(t *testing.T, value string) output.Destination {
	t.Helper()
	destination, err := output.Parse(value)
	if err != nil {
		t.Fatal(err)
	}
	return destination
}
