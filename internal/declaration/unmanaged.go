package declaration

// Unmanaged represents resources at one authored scope and target set.
type Unmanaged struct {
	Resources []string `toml:"resources"`
	Scope     string   `toml:"scope"`
	Targets   []string `toml:"targets"`
	Keys      []string `toml:"keys"`
}
