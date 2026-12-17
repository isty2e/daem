package clijson

type Handoff struct {
	Resources      []string `json:"resources"`
	Targets        []string `json:"targets"`
	Scope          string   `json:"scope"`
	Key            string   `json:"key"`
	ChangeRequired bool     `json:"change_required"`
}

type HookAssetUse struct {
	Phase           string          `json:"phase"`
	ResourceID      string          `json:"resource_id"`
	Scope           string          `json:"scope"`
	Destination     string          `json:"destination"`
	FileWork        *ScriptFileWork `json:"file_work"`
	WithdrawTargets []string        `json:"withdraw_targets"`
	Before          *ScriptSnapshot `json:"before"`
	After           *ScriptSnapshot `json:"after"`
	Hooks           []HookChange    `json:"hooks"`
}

type ScriptFileWork struct {
	Kind           string   `json:"kind"`
	Dependency     string   `json:"dependency"`
	RequestTargets []string `json:"request_targets"`
	KeepIfDeferred bool     `json:"keep_if_deferred"`
}

type ScriptSnapshot struct {
	RetainInstallation  bool     `json:"retain_installation"`
	PreparedTargets     []string `json:"prepared_targets"`
	LegacyTargets       []string `json:"legacy_targets"`
	SubstitutionTargets []string `json:"substitution_targets"`
	ReferencingTargets  []string `json:"referencing_targets"`
	CandidateTargets    []string `json:"candidate_targets"`
}

type HookChange struct {
	ResourceID     string            `json:"resource_id"`
	Target         string            `json:"target"`
	Before         *HookRelationship `json:"before"`
	After          *HookRelationship `json:"after"`
	AcceptsRequest bool              `json:"accepts_request"`
}

type HookRelationship struct {
	Substitution *bool `json:"substitution"`
	Reference    *bool `json:"reference"`
}
