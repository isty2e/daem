package output

// Portable coordinates used by ordinary profiles and historical records.
// Native aliases already carry their own root and are not ordinary members.
const (
	CodexInstructionsPath  = "~/.codex/AGENTS.md"
	CodexConfigurationPath = "~/.codex/config.toml"
	CodexHooksPath         = "~/.codex/hooks.json"
)

// Decode the historical home-relative coordinates once. Other children
// of ~/.codex and shared installations do not acquire a home obligation.
func ordinaryHome(root RootRole, relative string) RootRole {
	if root == RootHome {
		switch homeDestinationPrefix + relative {
		case CodexInstructionsPath, CodexConfigurationPath, CodexHooksPath:
			return RootCodexHome
		}
	}
	return ""
}

// OrdinaryHome identifies the selected home required by this ordinary
// output, independently of the portable root retained for lock and State.
func (destination Destination) OrdinaryHome() RootRole { return destination.ordinaryHome }
