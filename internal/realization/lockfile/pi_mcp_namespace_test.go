package lockfile

import (
	"bytes"
	"slices"
	"sort"
	"testing"

	desiredmcp "github.com/isty2e/daem/internal/desired/mcp"
	desiredtest "github.com/isty2e/daem/internal/desired/testfixture"
	"github.com/isty2e/daem/internal/encoding/toml"
	mcpcodec "github.com/isty2e/daem/internal/realization/aggregate/codec/mcp"
	"github.com/isty2e/daem/internal/realization/lock"
	lockrefine "github.com/isty2e/daem/internal/realization/lock/refine"
	"github.com/isty2e/daem/internal/target"
)

func TestPiMCPNamespaceAdmissionAcrossScopes(t *testing.T) {
	for _, test := range []struct {
		name        string
		firstName   string
		secondName  string
		firstScope  target.Scope
		secondScope target.Scope
		wantError   bool
	}{
		{"global-project collision", "foo-bar", "foo_bar", target.ScopeGlobal, target.ScopeProject, true},
		{"project collision", "foo-bar", "foo_bar", target.ScopeProject, target.ScopeProject, true},
		{"global collision", "foo-bar", "foo_bar", target.ScopeGlobal, target.ScopeGlobal, true},
		{"repeated hyphen collision", "foo--bar", "foo__bar", target.ScopeGlobal, target.ScopeProject, true},
		{"exact-name override", "foo-bar", "foo-bar", target.ScopeGlobal, target.ScopeProject, false},
		{"case sensitive", "Foo-bar", "foo_bar", target.ScopeGlobal, target.ScopeProject, false},
		{"distinct namespaces", "foo-bar", "foo_baz", target.ScopeGlobal, target.ScopeProject, false},
	} {
		for _, reversed := range []bool{false, true} {
			name := test.name + "/forward"
			if reversed {
				name = test.name + "/reversed"
			}
			t.Run(name, func(t *testing.T) {
				first := piServer(t, test.firstName, test.firstScope)
				second := piServer(t, test.secondName, test.secondScope)
				servers := []desiredmcp.Server{first, second}
				if reversed {
					slices.Reverse(servers)
				}
				if test.firstName == test.secondName {
					scopes := []target.Scope{test.firstScope, test.secondScope}
					if reversed {
						slices.Reverse(scopes)
					}
					servers = []desiredmcp.Server{piServer(t, test.firstName, scopes...)}
				}

				refined, err := lockrefine.MCPSubjects(servers, mcpcodec.CanonicalMCPBindingContribution)
				if (err != nil) != test.wantError {
					t.Fatalf("declared collection admission: subjects=%d, err=%v, want error=%t", len(refined), err, test.wantError)
				}
				if test.wantError && len(refined) != 0 {
					t.Fatal("rejected collection returned partial locked subjects")
				}

				contracts := make([]lock.LockedSubjectContract, 0, 2)
				for _, server := range servers {
					for _, binding := range server.Bindings() {
						contract, err := lockrefine.MCPBindingSubject(server, binding, mcpcodec.CanonicalMCPBindingContribution)
						if err != nil {
							t.Fatal(err)
						}
						contracts = append(contracts, contract)
					}
				}
				section, err := lock.NewLockedSection(contracts, nil)
				if (err != nil) != test.wantError {
					t.Fatalf("independent subject collection admission: len=%d, err=%v, want error=%t", section.Len(), err, test.wantError)
				}

				sort.Slice(contracts, func(left, right int) bool {
					return contracts[left].CompareIdentity(contracts[right]) < 0
				})
				dtos, err := subjectsToDTO(contracts)
				if err != nil {
					t.Fatal(err)
				}
				wire, err := encodePiLockDTO(fileDTO{Version: currentLockfileVersion, Locked: lockedSectionDTO{Discovery: discoveryFromSnapshot(lockfileWithSubjects(t).Locked), Subjects: dtos}})
				if err != nil {
					t.Fatal(err)
				}
				loaded, err := Load(t.Context(), writeLockfileText(t, string(wire)))
				if (err != nil) != test.wantError {
					t.Fatalf("serialized collection admission: len=%d, err=%v, want error=%t", loaded.Locked.Len(), err, test.wantError)
				}
				if !test.wantError {
					assertLockedSubjectsEqual(t, loaded.Locked.Subjects(), section.Subjects())
				}
			})
		}
	}
}

func piServer(t *testing.T, name string, scopes ...target.Scope) desiredmcp.Server {
	t.Helper()
	transport := desiredtest.MCPStdio(t, desiredtest.MCPCommand(t, "node"), []string{"server.js"}, nil)
	bindings := make([]desiredmcp.Binding, 0, len(scopes))
	for _, scope := range scopes {
		binding, err := desiredmcp.NewBinding(target.TargetPi, scope, transport, desiredmcp.OnAbsentRemoveBinding)
		if err != nil {
			t.Fatal(err)
		}
		bindings = append(bindings, binding)
	}
	return desiredtest.MCPServer(t, desiredmcp.Spec{Name: name, Bindings: bindings})
}

func encodePiLockDTO(dto fileDTO) ([]byte, error) {
	var output bytes.Buffer
	if err := tomlsyntax.Encode(&output, dto); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}
