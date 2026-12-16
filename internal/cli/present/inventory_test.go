package clipresent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

func TestInventoryJSONScriptRolesAreFlatAndOnlyOnManagedScripts(t *testing.T) {
	roles := scriptRoles(reconcile.ScriptSnapshot{CandidateTargets: []target.Target{target.TargetCodex}})
	data, err := json.Marshal([]inventoryJSONEntry{
		{Targets: []string{}, scriptRolesJSON: &roles},
		{Targets: []string{"codex"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"targets": "[]", "candidate_targets": `["codex"]`, "legacy_targets": "[]", "prepared_targets": "[]", "referencing_targets": "[]", "substitution_targets": "[]"} {
		if string(rows[0][key]) != value || key != "targets" && rows[1][key] != nil {
			t.Errorf("unexpected %s: %s", key, data)
		}
	}
	if rows[0]["retain_installation"] != nil || !strings.Contains(roles.text(), "not proof of use") {
		t.Fatalf("inventory roles = %s, %s", data, roles.text())
	}
}
