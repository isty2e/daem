package clipresent

import (
	"cmp"
	"slices"

	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/target"
)

type hookAssetUseJSON struct {
	Phase           string              `json:"phase"`
	ResourceID      string              `json:"resource_id"`
	Scope           string              `json:"scope"`
	Destination     string              `json:"destination"`
	FileWork        *scriptFileWorkJSON `json:"file_work"`
	WithdrawTargets []string            `json:"withdraw_targets"`
	Before          *scriptSnapshotJSON `json:"before"`
	After           *scriptSnapshotJSON `json:"after"`
	Hooks           []hookChangeJSON    `json:"hooks"`
}

type scriptFileWorkJSON struct {
	Kind           string   `json:"kind"`
	Dependency     string   `json:"dependency"`
	RequestTargets []string `json:"request_targets"`
	KeepIfDeferred bool     `json:"keep_if_deferred"`
}

type scriptSnapshotJSON struct {
	RetainInstallation bool `json:"retain_installation"`
	scriptRolesJSON
}

type scriptRolesJSON struct {
	PreparedTargets     []string `json:"prepared_targets"`
	LegacyTargets       []string `json:"legacy_targets"`
	SubstitutionTargets []string `json:"substitution_targets"`
	ReferencingTargets  []string `json:"referencing_targets"`
	CandidateTargets    []string `json:"candidate_targets"`
}

type hookChangeJSON struct {
	ResourceID     string                `json:"resource_id"`
	Target         string                `json:"target"`
	Before         *hookRelationshipJSON `json:"before"`
	After          *hookRelationshipJSON `json:"after"`
	AcceptsRequest bool                  `json:"accepts_request"`
}

type hookRelationshipJSON struct {
	Substitution *bool `json:"substitution"`
	Reference    *bool `json:"reference"`
}

func hookAssetUseRows(changes []reconcile.HookAssetChange) []hookAssetUseJSON {
	rows := make([]hookAssetUseJSON, 0, len(changes))
	for _, change := range changes {
		assetID, _ := planJSONEntityResource(change.Asset)
		row := hookAssetUseJSON{
			Phase: "reconcile", ResourceID: assetID,
			Scope: string(change.Scope), Destination: change.Destination.String(),
			Before: scriptSnapshotRow(change.Before), After: scriptSnapshotRow(change.After),
			WithdrawTargets: scriptTargets(change.WithdrawTargets),
			Hooks:           make([]hookChangeJSON, 0, len(change.Hooks)),
		}
		if change.Release {
			row.Phase = "release"
		}
		if work := change.FileWork; work != nil {
			dependency := "independent"
			if work.Coupled {
				dependency = "coupled"
			}
			row.FileWork = &scriptFileWorkJSON{
				Kind: string(work.Kind), Dependency: dependency,
				RequestTargets: scriptTargets(work.RequestTargets), KeepIfDeferred: work.KeepIfDeferred,
			}
		}
		for _, hook := range change.Hooks {
			hookID, _ := planJSONEntityResource(hook.Hook)
			row.Hooks = append(row.Hooks, hookChangeJSON{
				ResourceID: hookID, Target: string(hook.Target),
				Before: hookRelationshipRow(hook.Before), After: hookRelationshipRow(hook.After),
				AcceptsRequest: hook.AcceptsRequest,
			})
		}
		slices.SortFunc(row.Hooks, func(a, b hookChangeJSON) int {
			return cmp.Or(cmp.Compare(a.ResourceID, b.ResourceID), cmp.Compare(a.Target, b.Target))
		})
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b hookAssetUseJSON) int {
		if a.Phase != b.Phase {
			if a.Phase == "release" {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.ResourceID, b.ResourceID), cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Destination, b.Destination))
	})
	return rows
}

func scriptTargets(values []target.Target) []string {
	targets := targetStrings(values)
	slices.Sort(targets)
	return slices.Compact(targets)
}

func scriptRoles(snapshot reconcile.ScriptSnapshot) scriptRolesJSON {
	return scriptRolesJSON{
		PreparedTargets: scriptTargets(snapshot.PreparedTargets), LegacyTargets: scriptTargets(snapshot.LegacyTargets),
		SubstitutionTargets: scriptTargets(snapshot.SubstitutionTargets), ReferencingTargets: scriptTargets(snapshot.ReferencingTargets),
		CandidateTargets: scriptTargets(snapshot.CandidateTargets),
	}
}

func scriptSnapshotRow(snapshot *reconcile.ScriptSnapshot) *scriptSnapshotJSON {
	if snapshot == nil {
		return nil
	}
	return &scriptSnapshotJSON{RetainInstallation: snapshot.RetainInstallation, scriptRolesJSON: scriptRoles(*snapshot)}
}

func hookRelationshipRow(relationship *reconcile.HookRelationship) *hookRelationshipJSON {
	if relationship == nil {
		return nil
	}
	return &hookRelationshipJSON{Substitution: hookEvidence(relationship.Substitution), Reference: hookEvidence(relationship.Reference)}
}

func hookEvidence(value reconcile.HookEvidence) *bool {
	if value == reconcile.HookUnknown {
		return nil
	}
	confirmed := value == reconcile.HookYes
	return &confirmed
}
