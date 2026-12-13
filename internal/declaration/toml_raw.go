package declaration

import (
	"fmt"
	"sort"
	"strings"
)

type Manifest struct {
	Version      int64                   `toml:"version"`
	Targets      []string                `toml:"targets"`
	CodexHome    *string                 `toml:"codex_home"`
	Defaults     Defaults                `toml:"defaults"`
	Skills       []Skill                 `toml:"skill"`
	SkillGroups  []SkillGroup            `toml:"skill_group"`
	Hooks        []Hook                  `toml:"hook"`
	HookAssets   map[string]HookAsset    `toml:"hook_asset"`
	Instructions map[string]Instructions `toml:"instructions"`
	MCPServers   []MCPServer             `toml:"mcp_server"`
	Extensions   []Extension             `toml:"extension"`
	AgentConfigs []AgentConfig           `toml:"agent_config"`

	// Keep the wire field unknown until reconciliation distinguishes release from removal.
	Unmanaged []Unmanaged `toml:"-"`
}

type Defaults struct {
	Scope       string `toml:"scope"`
	InstallMode string `toml:"install_mode"`
}

type Source struct {
	Git       string `toml:"git"`
	Path      string `toml:"path"`
	Ref       string `toml:"ref"`
	Mode      string `toml:"mode"`
	S3        string `toml:"s3"`
	VersionID string `toml:"version_id"`
	Region    string `toml:"region"`
	Format    string `toml:"format"`
}

// decodeTOMLValue interprets the strict inline-table shape of skill sources.
func (source *Source) decodeTOMLValue(value any) error {
	values, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("source must be an inline table")
	}
	decoded, err := sourceFromInlineTable(values)
	if err != nil {
		return err
	}
	*source = decoded
	return nil
}

type Skill struct {
	ID           string                 `toml:"id"`
	Name         string                 `toml:"name"`
	Source       Source                 `toml:"source"`
	Targets      []string               `toml:"targets"`
	Scope        string                 `toml:"scope"`
	InstallMode  string                 `toml:"install_mode"`
	Portable     *bool                  `toml:"portable"`
	CompatRepair bool                   `toml:"compat_repair"`
	Target       map[string]SkillTarget `toml:"target"`
}

type SkillGroup struct {
	Names        []string               `toml:"names"`
	Include      []string               `toml:"include"`
	Exclude      []string               `toml:"exclude"`
	Source       Source                 `toml:"source"`
	Targets      []string               `toml:"targets"`
	Scope        string                 `toml:"scope"`
	InstallMode  string                 `toml:"install_mode"`
	Portable     *bool                  `toml:"portable"`
	CompatRepair bool                   `toml:"compat_repair"`
	Target       map[string]SkillTarget `toml:"target"`
}

type SkillTarget struct {
	InstallTo string `toml:"install_to"`
}

type Hook struct {
	Name            string               `toml:"name"`
	Event           string               `toml:"event"`
	Matcher         string               `toml:"matcher"`
	Type            string               `toml:"type"`
	Command         string               `toml:"command"`
	TimeoutSeconds  int                  `toml:"timeout"`
	StatusMessage   string               `toml:"status_message"`
	Targets         []string             `toml:"targets"`
	Scope           string               `toml:"scope"`
	TargetOverrides []HookTargetOverride `toml:"target_override"`
}

type HookTargetOverride struct {
	Target    string `toml:"target"`
	Condition string `toml:"if"`
	Matcher   string `toml:"matcher"`
}

type HookAsset struct {
	Source     HookAssetSource `toml:"source"`
	Kind       string          `toml:"kind"`
	Scope      string          `toml:"scope"`
	Executable bool            `toml:"executable"`
}

type HookAssetSource struct {
	Source Source
	Set    bool
}

func (source *HookAssetSource) decodeTOMLValue(value any) error {
	source.Set = true

	raw, err := SourceFromTOMLValue(value)
	if err != nil {
		return err
	}
	source.Source = raw
	return nil
}

type MCPServer struct {
	Name      string                     `toml:"name"`
	Targets   []string                   `toml:"targets"`
	Scope     string                     `toml:"scope"`
	Transport string                     `toml:"transport"`
	Backend   string                     `toml:"backend"`
	Command   MCPCommand                 `toml:"command"`
	Args      []string                   `toml:"args"`
	Env       map[string]MCPEnvReference `toml:"env"`
}

type MCPEnvReference struct {
	FromEnv string
}

func (reference *MCPEnvReference) decodeTOMLValue(value any) error {
	values, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("env reference must be an inline table with from_env")
	}

	for key, raw := range values {
		if key != "from_env" {
			return fmt.Errorf("unknown env reference key %q", key)
		}
		text, ok := raw.(string)
		if !ok {
			return fmt.Errorf("env reference from_env must be a string")
		}
		reference.FromEnv = text
	}

	return nil
}

type Extension struct {
	ID      string          `toml:"id"`
	Carrier string          `toml:"carrier"`
	Targets []string        `toml:"targets"`
	Scope   string          `toml:"scope"`
	Source  ExtensionSource `toml:"source"`
}

type ExtensionSource struct {
	Marketplace string `toml:"marketplace"`
	HostSource  string `toml:"host_source"`
}

// Ref returns the populated external reference without interpreting its
// host-specific source kind.
func (source ExtensionSource) Ref() string {
	if source.HostSource != "" {
		return source.HostSource
	}
	return source.Marketplace
}

type AgentConfig struct {
	ID        string            `toml:"id"`
	Targets   []string          `toml:"targets"`
	Scope     string            `toml:"scope"`
	Path      string            `toml:"path"`
	Source    AgentConfigSource `toml:"source"`
	Ownership string            `toml:"ownership"`
	Syntax    string            `toml:"syntax"`
}

type AgentConfigSource struct {
	Source Source
	Set    bool
}

func (source *AgentConfigSource) decodeTOMLValue(value any) error {
	source.Set = true

	raw, err := SourceFromTOMLValue(value)
	if err != nil {
		return err
	}
	source.Source = raw
	return nil
}

type Instructions struct {
	Source  InstructionSource            `toml:"source"`
	Targets []string                     `toml:"targets"`
	Scope   string                       `toml:"scope"`
	Target  map[string]InstructionTarget `toml:"target"`
}

type InstructionSource struct {
	Source Source
	Set    bool
}

func (source *InstructionSource) decodeTOMLValue(value any) error {
	source.Set = true

	raw, err := SourceFromTOMLValue(value)
	if err != nil {
		return err
	}
	source.Source = raw
	return nil
}

// SourceFromTOMLValue decodes the manifest source grammar shared by source
// fields that accept either a path string or an inline table.
func SourceFromTOMLValue(value any) (Source, error) {
	switch typed := value.(type) {
	case string:
		return Source{
			Path: typed,
			Mode: "vendor",
		}, nil
	case map[string]any:
		return sourceFromInlineTable(typed)
	default:
		return Source{}, fmt.Errorf("source must be a string path or inline table")
	}
}

func sourceFromInlineTable(values map[string]any) (Source, error) {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	seenCanonicalKeys := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		canonical := canonicalSourceInlineTableKey(key)
		if !isSourceInlineTableKey(canonical) {
			continue
		}
		if _, duplicate := seenCanonicalKeys[canonical]; duplicate {
			return Source{}, fmt.Errorf(
				"duplicate source key %q after normalization",
				canonical,
			)
		}
		seenCanonicalKeys[canonical] = struct{}{}
	}

	for _, key := range keys {
		canonical := canonicalSourceInlineTableKey(key)
		if !isSourceInlineTableKey(canonical) {
			return Source{}, fmt.Errorf("unknown source key %q", key)
		}
		if key != canonical {
			return Source{}, fmt.Errorf(
				"source key %q must use canonical spelling %q",
				key,
				canonical,
			)
		}
	}

	var source Source
	for _, key := range keys {
		value := values[key]
		text, ok := value.(string)
		if !ok {
			return Source{}, fmt.Errorf("source.%s: must be a string", key)
		}

		switch key {
		case "git":
			source.Git = text
		case "path":
			source.Path = text
		case "ref":
			source.Ref = text
		case "mode":
			source.Mode = text
		case "s3":
			source.S3 = text
		case "version_id":
			source.VersionID = text
		case "region":
			source.Region = text
		case "format":
			source.Format = text
		}
	}

	return source, nil
}

func canonicalSourceInlineTableKey(key string) string {
	return strings.ToLower(strings.TrimSpace(key))
}

func isSourceInlineTableKey(key string) bool {
	switch key {
	case "git", "path", "ref", "mode", "s3", "version_id", "region", "format":
		return true
	default:
		return false
	}
}

type InstructionTarget struct {
	RenderTo string `toml:"render_to"`
	Mode     string `toml:"mode"`
}
