package profile

import (
	"fmt"
	"strings"

	desiredextension "github.com/isty2e/daem/internal/desired/extension"
)

// PiMCPPackageSourceIsLocal distinguishes local settings entries from package locators.
func PiMCPPackageSourceIsLocal(source string) bool {
	if strings.HasPrefix(source, "npm:") {
		return false
	}
	value := strings.TrimSpace(source)
	return !strings.HasPrefix(value, "git:") && !strings.HasPrefix(value, "https://") &&
		!strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "ssh://")
}

// PiMCPAdapterPackageSource recognizes configured npm names, aliases and official Git sources.
func PiMCPAdapterPackageSource(source string) (bool, error) {
	if after, ok := strings.CutPrefix(source, "npm:"); ok {
		value := strings.TrimSpace(after)
		spec, ok := desiredextension.ParseNPMPackageSpec(value)
		if !ok {
			return false, fmt.Errorf("Pi MCP npm package source is outside the canonical operand envelope")
		}
		registryName, knownRegistry := spec.RegistryTargetName()
		return spec.Name() == piMCPProviderPackageName || (knownRegistry && registryName == piMCPProviderPackageName), nil
	}
	if PiMCPPackageSourceIsLocal(source) {
		return false, nil
	}
	value := strings.TrimSpace(source)
	if strings.HasPrefix(value, "git://") {
		value = "git:" + value
	} else if strings.HasPrefix(value, "git:github:") {
		value = strings.TrimPrefix(value, "git:")
	}
	git, ok := desiredextension.ParseGitSource(value)
	if !ok {
		return false, fmt.Errorf("Pi MCP Git package source is outside the canonical locator envelope")
	}
	locator := strings.SplitN(git.Identity(), "/", 2)
	if len(strings.Split(locator[1], "/")) < 2 {
		return false, fmt.Errorf("Pi MCP Git package source requires a host, owner and repository")
	}
	host := locator[0]
	if !strings.ContainsAny(host, ".:") && host != "localhost" {
		return false, fmt.Errorf("Pi MCP Git hosted aliases are outside the canonical locator envelope")
	}
	return strings.EqualFold(host, "github.com") && locator[1] == "nicobailon/pi-mcp-adapter", nil
}
