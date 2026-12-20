package clijson

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	"github.com/isty2e/daem/internal/contractversion"
)

type PathUse struct {
	Target    string `json:"target"`
	Selected  bool   `json:"selected"`
	Requested bool   `json:"requested"`
	Recorded  bool   `json:"recorded"`
	Exclusion string `json:"exclusion,omitempty"`
}

type PathExclusion struct {
	ResourceID string `json:"resource_id"`
	Scope      string `json:"scope"`
	Target     string `json:"target"`
}

type PlanSubject struct{ Kind, Namespace, Name string }

type Plan struct {
	Guidance        []FailureGuidance `json:"guidance"`
	PathExclusions  []PathExclusion   `json:"path_exclusions"`
	SchemaVersion   int               `json:"schema_version"`
	Handoff         *Handoff          `json:"handoff"`
	HookAssetUses   []HookAssetUse    `json:"hook_asset_uses"`
	RecoveryCleanup []RecoveryCleanup `json:"recovery_cleanup"`
	Command         string
	Mode            string
	Selection       string           `json:"selection"`
	DeferredOutputs []DeferredOutput `json:"deferred_outputs"`
	Fingerprint     string           `json:"fingerprint"`
	Lockfile        struct {
		Path    string
		Missing bool
	}
	LockOnly struct {
		Skills []struct {
			Kind    string
			Name    string
			Targets []string
		}
		Hooks []struct {
			Kind    string
			Name    string
			Targets []string
		}
	} `json:"lock_only"`
	ActionCount int   `json:"action_count"`
	HasErrors   bool  `json:"has_errors"`
	CheckClean  *bool `json:"check_clean"`
	Actions     []struct {
		Uses                     []PathUse     `json:"uses"`
		PreviousUses             []PathUse     `json:"previous_uses"`
		MoveSources              []PlanSubject `json:"move_sources"`
		RequiresExplicitAdoption bool          `json:"requires_explicit_adoption"`
		Kind                     string        `json:"kind"`
		Reason                   string        `json:"reason"`
		Subject                  *struct {
			Kind      string `json:"kind"`
			Namespace string `json:"namespace"`
			Name      string `json:"name"`
		} `json:"subject"`
		ResourceID string `json:"resource_id"`
		Resource   struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"resource"`
		Projection *struct {
			Target      string   `json:"target"`
			Scope       string   `json:"scope"`
			ConfigPath  string   `json:"config_path"`
			ContentPath string   `json:"content_path"`
			KeyPath     []string `json:"key_path"`
		} `json:"projection"`
		Target                   string   `json:"target"`
		Targets                  []string `json:"targets"`
		Scope                    string   `json:"scope"`
		Destination              string   `json:"destination"`
		ResolvedPath             string   `json:"resolved_path"`
		ContentPath              string   `json:"content_path"`
		KeyPath                  []string `json:"key_path"`
		PlacementMode            string   `json:"placement_mode"`
		ContentKind              string   `json:"content_kind"`
		PermissionPolicy         string   `json:"permission_policy"`
		RemovesAdditionalEntries bool     `json:"removes_additional_entries"`
		DesiredFileMode          uint32   `json:"desired_file_mode"`
		LiveFileMode             uint32   `json:"live_file_mode"`
		DesiredHash              string   `json:"desired_hash"`
		LiveHash                 string   `json:"live_hash"`
		StateHash                string   `json:"state_hash"`
		Detail                   string   `json:"detail"`
		Safety                   string   `json:"safety"`
		PreviousState            *struct {
			Subject *struct {
				Kind      string `json:"kind"`
				Namespace string `json:"namespace"`
				Name      string `json:"name"`
			} `json:"subject"`
			ResourceID string `json:"resource_id"`
			Resource   struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
			} `json:"resource"`
			Target           string   `json:"target"`
			Targets          []string `json:"targets"`
			Scope            string   `json:"scope"`
			Destination      string   `json:"destination"`
			ContentPath      string   `json:"content_path"`
			KeyPath          []string `json:"key_path"`
			ContentHash      string   `json:"content_hash"`
			ContentKind      string   `json:"content_kind"`
			PermissionPolicy string   `json:"permission_policy"`
			FileMode         uint32   `json:"file_mode"`
		} `json:"previous_state"`
	} `json:"actions"`
	DelegateActions   []DelegateAction        `json:"delegate_actions"`
	RelationActions   []RelationAction        `json:"relation_actions"`
	RelationOrders    []RelationOrderAction   `json:"relation_order_actions"`
	CarrierAdoptions  []CarrierAdoptionAction `json:"carrier_adoption_actions"`
	CarrierAbsences   []CarrierAbsenceAction  `json:"carrier_absence_actions"`
	NativeNarrowings  []NativeNarrowingAction `json:"native_narrowing_actions"`
	HostRouteAttempts []HostRouteAttempt      `json:"host_route_attempts"`
	MCPStatuses       []MCPStatus             `json:"mcp_statuses"`
	Diagnostics       []struct {
		Severity   string `json:"severity"`
		Code       string `json:"code"`
		ResourceID string `json:"resource_id"`
		Resource   struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"resource"`
		Target        string   `json:"target"`
		Scope         string   `json:"scope"`
		Event         string   `json:"event"`
		Command       string   `json:"command"`
		Detail        string   `json:"detail"`
		Repairability string   `json:"repairability"`
		RepairActions []string `json:"repair_actions"`
		ManualReasons []string `json:"manual_reasons"`
		NextStep      string   `json:"next_step"`
	} `json:"diagnostics"`
}

type DeferredOutput struct {
	Uses                     []PathUse     `json:"uses"`
	PreviousUses             []PathUse     `json:"previous_uses"`
	MoveSources              []PlanSubject `json:"move_sources"`
	RequiresExplicitAdoption bool          `json:"requires_explicit_adoption"`
	Subject                  struct {
		Kind         string
		Namespace    string
		Name         string
		NameRedacted bool `json:"name_redacted"`
	}
	Resource                           struct{ Kind, Name string }
	ResourceID                         string `json:"resource_id"`
	Target, Scope, Destination, Reason string
	Targets                            []string
	KeyPath                            []string `json:"key_path"`
	Late                               bool
}

type RecoveryCleanup struct {
	Kind    string `json:"kind"`
	Outcome string `json:"outcome,omitempty"`
}

func DecodePlan(t *testing.T, content []byte) Plan {
	t.Helper()

	var payload Plan
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		t.Fatalf("Decode returned error: %v\ncontent=%s", err, content)
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		t.Fatalf("unexpected trailing JSON content: %s", content)
	}
	requireSchemaVersion(t, "reconciliation plan", payload.SchemaVersion, contractversion.ReconciliationPlanJSON)
	if payload.Command == "status" && payload.CheckClean == nil {
		t.Fatal("status plan is missing its check assessment")
	}
	if payload.Command != "status" && payload.CheckClean != nil {
		t.Fatal("non-status plan contains a status check assessment")
	}

	return payload
}

func FindPlanDiagnostic(t *testing.T, payload Plan, code string, severity string, resourceID string, target string) struct {
	Severity   string `json:"severity"`
	Code       string `json:"code"`
	ResourceID string `json:"resource_id"`
	Resource   struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"resource"`
	Target        string   `json:"target"`
	Scope         string   `json:"scope"`
	Event         string   `json:"event"`
	Command       string   `json:"command"`
	Detail        string   `json:"detail"`
	Repairability string   `json:"repairability"`
	RepairActions []string `json:"repair_actions"`
	ManualReasons []string `json:"manual_reasons"`
	NextStep      string   `json:"next_step"`
} {
	t.Helper()

	for _, diagnostic := range payload.Diagnostics {
		if diagnostic.Code == code &&
			diagnostic.Severity == severity &&
			diagnostic.ResourceID == resourceID &&
			diagnostic.Target == target {
			return diagnostic
		}
	}
	t.Fatalf("diagnostics = %#v, want %s %s %s %s", payload.Diagnostics, severity, code, resourceID, target)
	return struct {
		Severity   string `json:"severity"`
		Code       string `json:"code"`
		ResourceID string `json:"resource_id"`
		Resource   struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"resource"`
		Target        string   `json:"target"`
		Scope         string   `json:"scope"`
		Event         string   `json:"event"`
		Command       string   `json:"command"`
		Detail        string   `json:"detail"`
		Repairability string   `json:"repairability"`
		RepairActions []string `json:"repair_actions"`
		ManualReasons []string `json:"manual_reasons"`
		NextStep      string   `json:"next_step"`
	}{}
}
