package mcpcodec

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/realization/aggregate"
)

// Command, Args and Env are the declared contribution. The other fields are
// observed for an exact restoration and carried forward on updates.
type piSharedServerEntry struct {
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	Type      json.RawMessage   `json:"type,omitempty"`
	Enabled   json.RawMessage   `json:"enabled,omitempty"`
	Disabled  json.RawMessage   `json:"disabled,omitempty"`
	Exposure  json.RawMessage   `json:"exposure,omitempty"`
	Lifecycle json.RawMessage   `json:"lifecycle,omitempty"`
}

func piSharedConfigSpec(id aggregate.MCPPlacementID) mcpConfigSpec {
	return mcpConfigSpecForPlacement(id, "shared Pi MCP", mcpManagedServersField).withDocumentAdmission(admitPiMCPDocument)
}

func canonicalPiSharedServerEntry(id aggregate.MCPPlacementID, name, command string, args []string, env map[string]string) ([]byte, error) {
	if err := validateMCPCommand(command); err != nil {
		return nil, err
	}
	env, err := canonicalMCPEnv(env)
	if err != nil {
		return nil, err
	}
	entry := piSharedServerEntry{Command: command, Args: append([]string{}, args...), Env: env}
	return encodeMCPJSONServerEntry(entry, name, piSharedConfigSpec(id))
}

func decodePiSharedServerEntry(raw json.RawMessage, name string) (piSharedServerEntry, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return piSharedServerEntry{}, fmt.Errorf("shared Pi MCP server entry must be a JSON object")
	}
	for field := range fields {
		switch field {
		case "command", "args", "env", "type", "enabled", "disabled", "exposure", "lifecycle":
		default:
			return piSharedServerEntry{}, newMCPProjectionError(
				MCPProjectionReasonUnsupportedManagedField, name, "shared Pi MCP server entry has an unsupported field",
			)
		}
	}
	entry := piSharedServerEntry{
		Args: []string{}, Env: map[string]string{}, Type: fields["type"],
		Enabled: fields["enabled"], Disabled: fields["disabled"], Exposure: fields["exposure"],
		Lifecycle: fields["lifecycle"],
	}
	if err := decodeRequiredString(fields, "command", name, &entry.Command); err != nil {
		return piSharedServerEntry{}, err
	}
	if err := validateMCPCommand(entry.Command); err != nil {
		return piSharedServerEntry{}, err
	}
	if len(entry.Type) != 0 {
		var transport string
		if json.Unmarshal(entry.Type, &transport) != nil || transport != "stdio" {
			return piSharedServerEntry{}, newMCPProjectionError(MCPProjectionReasonUnsupportedTransport, name, "shared Pi MCP requires stdio transport")
		}
	}
	for _, raw := range []json.RawMessage{entry.Enabled, entry.Disabled} {
		if len(raw) != 0 && string(raw) != "true" && string(raw) != "false" {
			return piSharedServerEntry{}, fmt.Errorf("Pi MCP enablement options must be booleans")
		}
	}
	for _, raw := range []json.RawMessage{entry.Exposure, entry.Lifecycle} {
		if len(raw) != 0 && raw[0] != '"' {
			return piSharedServerEntry{}, fmt.Errorf("Pi MCP exposure and lifecycle options must be strings")
		}
	}
	if raw, present := fields["args"]; present {
		var args []*string
		if json.Unmarshal(raw, &args) != nil || args == nil {
			return piSharedServerEntry{}, fmt.Errorf("shared Pi MCP args must be a JSON string array")
		}
		for _, arg := range args {
			if arg == nil {
				return piSharedServerEntry{}, fmt.Errorf("shared Pi MCP args cannot contain a non-string value")
			}
			entry.Args = append(entry.Args, *arg)
		}
	}
	if raw, present := fields["env"]; present && (json.Unmarshal(raw, &entry.Env) != nil || entry.Env == nil) {
		return piSharedServerEntry{}, fmt.Errorf("shared Pi MCP env must be a JSON string map")
	}
	env, err := canonicalMCPEnv(entry.Env)
	if err != nil {
		return piSharedServerEntry{}, err
	}
	entry.Env = env
	return entry, nil
}

func (entry piSharedServerEntry) sameStdio(other piSharedServerEntry) bool {
	return entry.Command == other.Command && slices.Equal(entry.Args, other.Args) && maps.Equal(entry.Env, other.Env)
}

func piSharedDeclaredProjection(contract aggregate.ProjectionContract, name string, canonical []byte) ([]byte, error) {
	entry, err := decodePiSharedServerEntry(canonical, name)
	if err != nil {
		return nil, err
	}
	return canonicalPiSharedServerEntry(aggregate.MCPPlacementID(contract.Address().PlacementID()), name, entry.Command, entry.Args, entry.Env)
}

func decodeDesiredPiSharedEntry(canonical []byte, name string, spec mcpConfigSpec) (piSharedServerEntry, error) {
	entry, err := decodeCanonicalMCPJSONServerEntry(canonical, name, spec, decodePiSharedServerEntry)
	if err != nil {
		return piSharedServerEntry{}, err
	}
	if len(entry.Type)+len(entry.Enabled)+len(entry.Disabled)+len(entry.Exposure)+len(entry.Lifecycle) != 0 {
		return piSharedServerEntry{}, fmt.Errorf("shared Pi MCP contributions can only declare command, args and env")
	}
	return entry, nil
}

func foldPiSharedMutations(content []byte, mutations []MCPProjectionMutation, spec mcpConfigSpec) ([]byte, error) {
	config, err := decodeMCPConfig(content, spec)
	if err != nil {
		return nil, err
	}
	var replacementBytes int64
	for _, mutation := range mutations {
		before, present := config.servers[mutation.serverID]
		if present && mutation.kind == mcpProjectionMutationInsert {
			return nil, mcpProjectionReplacementAuthorityError(spec.label, mutation.serverID)
		}
		var existing piSharedServerEntry
		if present {
			existing, err = decodePiSharedServerEntry(before, mutation.serverID)
			if err != nil {
				return nil, err
			}
		}

		switch mutation.kind {
		case mcpProjectionMutationRemove:
			delete(config.servers, mutation.serverID)
		case mcpProjectionMutationInsert, mcpProjectionMutationUpsert:
			desired, err := decodeDesiredPiSharedEntry(mutation.canonical, mutation.serverID, spec)
			if err != nil {
				return nil, err
			}
			if present && existing.sameStdio(desired) {
				continue
			}
			existing.Command, existing.Args, existing.Env = desired.Command, desired.Args, desired.Env
			entryBytes, err := canonicalJSONEncodedSize(existing)
			if err != nil {
				return nil, err
			}
			replacementBytes += entryBytes
			if replacementBytes > maximumDocumentBytes {
				return nil, fmt.Errorf("shared Pi MCP entries exceed the document size limit")
			}
			canonical, err := encodeMCPJSONServerEntry(existing, mutation.serverID, spec)
			if err != nil {
				return nil, err
			}
			config.servers[mutation.serverID] = canonical
		default:
			return nil, fmt.Errorf("unsupported shared Pi MCP mutation")
		}
	}
	return config.encode()
}

func newPiSharedPlacementOperations(placement aggregate.MCPPlacement) (MCPPlacementOperations, error) {
	spec := piSharedConfigSpec(placement.ID())
	decode := decodePiSharedServerEntry
	return newMCPPlacementOperations(mcpPlacementOperationsInput{
		placement: placement,
		syntax:    spec.syntax,
		foldMutations: func(content []byte, mutations []MCPProjectionMutation) ([]byte, error) {
			return foldPiSharedMutations(content, mutations, spec)
		},
		restoreMutations: func(content []byte, mutations []MCPProjectionMutation, parent bool) ([]byte, bool, error) {
			return restoreMCPJSONServerMutations(content, mutations, parent, spec, decode)
		},
		verifyMutations: func(content []byte, mutations []MCPProjectionMutation) error {
			return verifyMCPJSONServerMutations(content, mutations, spec, decode, piSharedServerEntry.sameStdio)
		},
		observeCanonical: func(content []byte, names []string) (MCPProjectionObservation, error) {
			return observeMCPJSONServerProjections(content, names, spec, decode)
		},
		mergeCanonicalEntry: func(content []byte, name string, canonical []byte) ([]byte, error) {
			mutation, err := NewMCPProjectionUpsert(name, canonical)
			if err != nil {
				return nil, err
			}
			return foldPiSharedMutations(content, []MCPProjectionMutation{mutation}, spec)
		},
		removeProjection: func(content []byte, name string) ([]byte, error) {
			return removeMCPJSONServerProjection(content, name, spec, decode)
		},
		restoreRemove: func(content []byte, name string, parent bool) ([]byte, bool, error) {
			return restoreRemoveMCPJSONServerProjection(content, name, parent, spec, decode)
		},
		extractCanonicalEntry: func(content []byte, name string) ([]byte, bool, error) {
			return extractMCPJSONServerProjectionBytes(content, name, spec, decode)
		},
		compareCanonicalEntry: func(content []byte, name string, canonical []byte) (MCPProjectionCanonicalComparison, error) {
			desired, err := decodeDesiredPiSharedEntry(canonical, name, spec)
			if err != nil {
				return MCPProjectionCanonicalComparison{}, err
			}
			actual, present, err := extractMCPJSONServerProjection(content, name, spec, decode)
			if err != nil {
				return MCPProjectionCanonicalComparison{}, err
			}
			return MCPProjectionCanonicalComparison{
				ContentPath: piMCPContentPath(placement.ID(), name), Present: present,
				Equivalent: present && actual.sameStdio(desired),
			}, nil
		},
		entryPresent: func(content []byte, name string) (bool, error) {
			return mcpJSONServerEntryPresent(content, name, spec)
		},
		parentPresent: func(content []byte) (bool, error) {
			return mcpJSONServersParentPresent(content, spec)
		},
	})
}
