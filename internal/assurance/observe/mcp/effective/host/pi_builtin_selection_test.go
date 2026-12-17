package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/target"
)

func TestPiBuiltinSettingsMatchUpstreamSelections(t *testing.T) {
	// The selection outcomes come from Pi v1.0.2's package-manager resolver,
	// not from the local selector implementation.
	content, err := os.ReadFile("testdata/pi_builtin_selection_1_0_2.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name           string   `json:"name"`
		Global         []string `json:"global"`
		Project        []string `json:"project"`
		GlobalEnabled  bool     `json:"globalEnabled"`
		ProjectEnabled bool     `json:"projectEnabled"`
	}
	if err := json.Unmarshal(content, &cases); err != nil {
		t.Fatal(err)
	}
	for _, test := range cases {
		for _, scope := range []target.Scope{target.ScopeProject, target.ScopeGlobal} {
			t.Run(test.Name+"/"+string(scope), func(t *testing.T) {
				root := t.TempDir()
				workDir, agentRoot := filepath.Join(root, "project"), filepath.Join(root, "agent")
				for path, directives := range map[string][]string{
					filepath.Join(agentRoot, "settings.json"):      test.Global,
					filepath.Join(workDir, ".pi", "settings.json"): test.Project,
				} {
					settings, err := json.Marshal(map[string][]string{"extensions": directives})
					if err != nil {
						t.Fatal(err)
					}
					writePiConfig(t, path, string(settings))
				}

				accepted := test.ProjectEnabled && (scope == target.ScopeProject || test.GlobalEnabled)
				selection, _, err := ObservePiMCPSelection(t.Context(), workDir, agentRoot, true)
				enabled, known := selection.BuiltinEnabled(scope)
				unknown := test.Name == "global relative exact" || test.Name == "project relative exact" || test.Name == "global complex glob" || (test.Name == "global complex glob project force include" && scope == target.ScopeGlobal)
				if err != nil || known == unknown || known && enabled != accepted {
					t.Fatalf("enabled=%t known=%t, want %t known=%t: %v", enabled, known, accepted, !unknown, err)
				}
			})
		}
	}
}
