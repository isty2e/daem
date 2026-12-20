package mcpcodec

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
)

// Command, Args and Env are the declared contribution. The other fields are
// observed for an exact restoration and carried forward on updates.
type piServerEntry struct {
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	Type      json.RawMessage   `json:"type,omitempty"`
	Enabled   json.RawMessage   `json:"enabled,omitempty"`
	Disabled  json.RawMessage   `json:"disabled,omitempty"`
	Exposure  json.RawMessage   `json:"exposure,omitempty"`
	Lifecycle json.RawMessage   `json:"lifecycle,omitempty"`
}

func piConfigSpec(id aggregate.MCPPlacementID) mcpConfigSpec {
	return mcpConfigSpecForPlacement(id, "Pi MCP", mcpManagedServersField).withDocumentAdmission(admitPiMCPDocument)
}

func CanonicalPiServerEntry(id aggregate.MCPPlacementID, name, command string, args []string, env map[string]string) ([]byte, error) {
	if err := validateMCPCommand(command); err != nil {
		return nil, err
	}
	env, err := canonicalMCPEnv(env)
	if err != nil {
		return nil, err
	}
	entry := piServerEntry{Command: command, Args: append([]string{}, args...), Env: env}
	return encodeMCPJSONServerEntry(entry, name, piConfigSpec(id))
}

func decodePiServerEntry(raw json.RawMessage, name string) (piServerEntry, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return piServerEntry{}, fmt.Errorf("Pi MCP server entry must be a JSON object")
	}
	for field := range fields {
		switch field {
		case "command", "args", "env", "type", "enabled", "disabled", "exposure", "lifecycle":
		default:
			return piServerEntry{}, newMCPProjectionError(
				MCPProjectionReasonUnsupportedManagedField, name, "Pi MCP server entry has an unsupported field",
			)
		}
	}
	entry := piServerEntry{
		Args: []string{}, Env: map[string]string{}, Type: fields["type"],
		Enabled: fields["enabled"], Disabled: fields["disabled"], Exposure: fields["exposure"],
		Lifecycle: fields["lifecycle"],
	}
	if err := decodeRequiredString(fields, "command", name, &entry.Command); err != nil {
		return piServerEntry{}, err
	}
	if err := validateMCPCommand(entry.Command); err != nil {
		return piServerEntry{}, err
	}
	if len(entry.Type) != 0 {
		var transport string
		if json.Unmarshal(entry.Type, &transport) != nil || transport != "stdio" {
			return piServerEntry{}, newMCPProjectionError(MCPProjectionReasonUnsupportedTransport, name, "Pi MCP requires stdio transport")
		}
	}
	for _, raw := range []json.RawMessage{entry.Enabled, entry.Disabled} {
		if len(raw) != 0 && string(raw) != "true" && string(raw) != "false" {
			return piServerEntry{}, fmt.Errorf("Pi MCP enablement options must be booleans")
		}
	}
	for _, raw := range []json.RawMessage{entry.Exposure, entry.Lifecycle} {
		if len(raw) != 0 && raw[0] != '"' {
			return piServerEntry{}, fmt.Errorf("Pi MCP exposure and lifecycle options must be strings")
		}
	}
	if raw, present := fields["args"]; present {
		var args []*string
		if json.Unmarshal(raw, &args) != nil || args == nil {
			return piServerEntry{}, fmt.Errorf("Pi MCP args must be a JSON string array")
		}
		for _, arg := range args {
			if arg == nil {
				return piServerEntry{}, fmt.Errorf("Pi MCP args cannot contain a non-string value")
			}
			entry.Args = append(entry.Args, *arg)
		}
	}
	if raw, present := fields["env"]; present && (json.Unmarshal(raw, &entry.Env) != nil || entry.Env == nil) {
		return piServerEntry{}, fmt.Errorf("Pi MCP env must be a JSON string map")
	}
	env, err := canonicalMCPEnv(entry.Env)
	if err != nil {
		return piServerEntry{}, err
	}
	entry.Env = env
	return entry, nil
}

func (entry piServerEntry) sameStdio(other piServerEntry) bool {
	return entry.Command == other.Command && slices.Equal(entry.Args, other.Args) && maps.Equal(entry.Env, other.Env)
}

func piDeclaredProjection(contract aggregate.ProjectionContract, name string, canonical []byte) ([]byte, error) {
	entry, err := decodePiServerEntry(canonical, name)
	if err != nil {
		return nil, err
	}
	return CanonicalPiServerEntry(aggregate.MCPPlacementID(contract.Address().PlacementID()), name, entry.Command, entry.Args, entry.Env)
}

func decodeDesiredPiEntry(canonical []byte, name string, spec mcpConfigSpec) (piServerEntry, error) {
	entry, err := decodeCanonicalMCPJSONServerEntry(canonical, name, spec, decodePiServerEntry)
	if err != nil {
		return piServerEntry{}, err
	}
	if len(entry.Type)+len(entry.Enabled)+len(entry.Disabled)+len(entry.Exposure)+len(entry.Lifecycle) != 0 {
		return piServerEntry{}, fmt.Errorf("Pi MCP contributions can only declare command, args and env")
	}
	return entry, nil
}

func foldPiMutations(content []byte, mutations []MCPProjectionMutation, spec mcpConfigSpec, domain aggregate.MCPNameDomain) ([]byte, error) {
	config, err := decodeMCPConfig(content, spec)
	if err != nil {
		return nil, err
	}
	var added []string
	var replacementBytes int64
	for _, mutation := range mutations {
		before, present := config.servers[mutation.serverID]
		if present && mutation.kind == mcpProjectionMutationInsert {
			return nil, mcpProjectionReplacementAuthorityError(spec.label, mutation.serverID)
		}
		var existing piServerEntry
		if present {
			existing, err = decodePiServerEntry(before, mutation.serverID)
			if err != nil {
				return nil, err
			}
		}

		switch mutation.kind {
		case mcpProjectionMutationRemove:
			delete(config.servers, mutation.serverID)
		case mcpProjectionMutationInsert, mcpProjectionMutationUpsert:
			desired, err := decodeDesiredPiEntry(mutation.canonical, mutation.serverID, spec)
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
				return nil, fmt.Errorf("Pi MCP entries exceed the document size limit")
			}
			canonical, err := encodeMCPJSONServerEntry(existing, mutation.serverID, spec)
			if err != nil {
				return nil, err
			}
			if !present {
				added = append(added, mutation.serverID)
			}
			config.servers[mutation.serverID] = canonical
		default:
			return nil, fmt.Errorf("unsupported Pi MCP mutation")
		}
	}
	if len(added) > 0 {
		final := make([]aggregate.MCPName, 0, len(config.servers))
		for name := range config.servers {
			final = append(final, domain.Name(name))
		}
		inserted := make([]aggregate.MCPName, 0, len(added))
		for _, name := range added {
			inserted = append(inserted, domain.Name(name))
		}
		conflicts, err := aggregate.MCPInsertionConflicts(final, inserted)
		if err != nil {
			return nil, err
		}
		var collisions []output.KeyPath
		for _, name := range conflicts {
			path, err := output.NewKeyPath(mcpManagedServersField, name)
			if err != nil {
				return nil, err
			}
			collisions = append(collisions, path)
		}
		if failure := aggregate.NewNameCollision(collisions); failure != nil {
			return nil, failure
		}
	}
	return config.encode()
}

func newPiPlacementOperations(placement aggregate.MCPPlacement) (MCPPlacementOperations, error) {
	spec := piConfigSpec(placement.ID())
	decode := decodePiServerEntry
	return newMCPPlacementOperations(mcpPlacementOperationsInput{
		placement: placement,
		syntax:    spec.syntax,
		foldMutations: func(content []byte, mutations []MCPProjectionMutation) ([]byte, error) {
			return foldPiMutations(content, mutations, spec, placement.CodecContractID().MCPNameDomain())
		},
		restoreMutations: func(content []byte, mutations []MCPProjectionMutation, parent bool) ([]byte, bool, error) {
			return restoreMCPJSONServerMutations(content, mutations, parent, spec, decode)
		},
		verifyMutations: func(content []byte, mutations []MCPProjectionMutation) error {
			return verifyMCPJSONServerMutations(content, mutations, spec, decode, piServerEntry.sameStdio)
		},
		observeCanonical: func(content []byte, names []string) (MCPProjectionObservation, error) {
			return observeMCPJSONServerProjections(content, names, spec, decode)
		},
		mergeCanonicalEntry: func(content []byte, name string, canonical []byte) ([]byte, error) {
			mutation, err := NewMCPProjectionUpsert(name, canonical)
			if err != nil {
				return nil, err
			}
			return foldPiMutations(content, []MCPProjectionMutation{mutation}, spec, placement.CodecContractID().MCPNameDomain())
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
			desired, err := decodeDesiredPiEntry(canonical, name, spec)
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
