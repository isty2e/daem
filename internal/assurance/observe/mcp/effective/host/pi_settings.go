package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/encoding/jsonstrict"
	"github.com/isty2e/daem/internal/filesnapshot"
	"github.com/isty2e/daem/internal/realization/profile"
)

const (
	maximumConfigBytes int64 = 4 << 20
	maximumConfigDepth       = 32
)

type piSettings struct {
	extensionEntries []string
	adapterDeclared  bool
}

// ObservePiMCPSelection reads settings evidence without consulting the Pi executable.
func ObservePiMCPSelection(ctx context.Context, workDir, agentRoot string, includeProject bool) (profile.PiMCPBuiltinSelection, bool, error) {
	global, globalErr := observePiSettings(ctx, filepath.Join(agentRoot, "settings.json"))
	var project piSettings
	var projectErr error
	if includeProject {
		project, projectErr = observePiSettings(ctx, filepath.Join(workDir, ".pi", "settings.json"))
	}
	return profile.ResolvePiMCPBuiltinSelection(global.extensionEntries, project.extensionEntries), global.adapterDeclared || project.adapterDeclared, errors.Join(globalErr, projectErr)
}

func observePiSettings(ctx context.Context, path string) (piSettings, error) {
	content, exists, err := filesnapshot.ReadRegularFileContext(ctx, path, maximumConfigBytes)
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return piSettings{}, ctx.Err()
		}
		return piSettings{}, fmt.Errorf("Pi MCP settings cannot be read as a bounded regular file")
	}
	if !exists {
		return piSettings{}, nil
	}
	if err := jsonstrict.Validate(content, "Pi settings", maximumConfigDepth); err != nil {
		return piSettings{}, fmt.Errorf("Pi MCP settings require strict unambiguous JSON")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(content, &fields); err != nil || fields == nil {
		return piSettings{}, fmt.Errorf("Pi MCP settings must be an object")
	}
	settings := piSettings{}
	if raw, exists := fields["extensions"]; exists {
		settings.extensionEntries, err = settingsStringArray(raw)
		if err != nil {
			return settings, fmt.Errorf("Pi MCP extension selection must be a string array")
		}
		for _, entry := range settings.extensionEntries {
			// Patterns filter discovered resources; they do not discover paths.
			if strings.HasPrefix(entry, "!") || strings.HasPrefix(entry, "+") || strings.HasPrefix(entry, "-") || strings.ContainsAny(entry, "*?") {
				continue
			}

			names, err := observeLocalPathPackageNames(ctx, entry, filepath.Dir(path))
			if err != nil {
				return settings, err
			}
			if slices.Contains(names, "pi-mcp-adapter") {
				settings.adapterDeclared = true
			}
		}
	}
	if raw, exists := fields["packages"]; exists {
		var packages []json.RawMessage
		if string(raw) == "null" || json.Unmarshal(raw, &packages) != nil {
			return settings, fmt.Errorf("Pi MCP package selection must be an array")
		}
		for _, item := range packages {
			var source string
			var entry map[string]json.RawMessage
			if json.Unmarshal(item, &source) != nil {
				if json.Unmarshal(item, &entry) != nil || entry == nil || json.Unmarshal(entry["source"], &source) != nil || source == "" {
					return settings, fmt.Errorf("Pi MCP package source cannot be observed")
				}
			}
			if source == "" {
				return settings, fmt.Errorf("Pi MCP package source cannot be observed")
			}
			knownAdapter, err := profile.PiMCPAdapterPackageSource(source)
			if err != nil {
				return settings, err
			}
			if knownAdapter {
				settings.adapterDeclared = true
			} else {
				names, err := observeLocalPackageNames(ctx, source, filepath.Dir(path))
				if err != nil {
					return settings, err
				}
				if slices.Contains(names, "pi-mcp-adapter") {
					settings.adapterDeclared = true
				}
			}
		}
	}
	return settings, nil
}

func settingsStringArray(raw json.RawMessage) ([]string, error) {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return nil, fmt.Errorf("expected a string array")
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		var value string
		if string(item) == "null" || json.Unmarshal(item, &value) != nil {
			return nil, fmt.Errorf("expected a string array")
		}
		result = append(result, value)
	}
	return result, nil
}
