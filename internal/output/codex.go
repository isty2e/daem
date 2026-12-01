package output

// IsOrdinaryCodexOutput reports the built-in global Codex output coordinates
// retained in ordinary lock and State records. Native placements are separate.
func (destination Destination) IsOrdinaryCodexOutput() bool {
	switch destination.String() {
	case "~/.codex/AGENTS.md", "~/.codex/config.toml", "~/.codex/hooks.json":
		return true
	default:
		return false
	}
}
