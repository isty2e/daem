package profile

import (
	"fmt"
	"strings"

	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
	"golang.org/x/mod/semver"
)

const (
	piMCPProviderPackageName      = "pi-mcp-adapter"
	piMCPProviderContributionKind = "mcp-client"
	piMCPProviderContributionKey  = "default"
	piMCPProviderVersionFloor     = "v2.13.0"
	piMCPProviderVersionCeiling   = "v3.0.0"
)

// StoredPiMCPProviderContribution reconstructs the foreign key of an earlier
// Adapter lock. Current bindings do not depend on a package.
func StoredPiMCPProviderContribution(
	carrier extensiontopology.Carrier,
) (extensiontopology.Contribution, bool, error) {
	if err := carrier.Validate(); err != nil {
		return extensiontopology.Contribution{}, false, fmt.Errorf("Pi MCP provider carrier: %w", err)
	}
	if carrier.Family() != desiredextension.CarrierPiPackage {
		return extensiontopology.Contribution{}, false, nil
	}
	if !carrier.Source().CredentialFree() || !carrier.Source().ControlFree() {
		return extensiontopology.Contribution{}, false, fmt.Errorf("invalid stored Pi MCP provider source")
	}
	source, err := extensiontopology.InterpretCarrierSource(carrier.Key())
	if err != nil {
		return extensiontopology.Contribution{}, false, err
	}
	if source.Class() != extensiontopology.CarrierSourceNPM {
		if strings.Contains(strings.ToLower(carrier.Source().Ref()), piMCPProviderPackageName) {
			return extensiontopology.Contribution{}, false, fmt.Errorf(
				"Pi MCP provider %q requires npm source identity %q",
				carrier.Source().Ref(),
				piMCPProviderPackageName,
			)
		}
		return extensiontopology.Contribution{}, false, nil
	}
	if source.Identity() != piMCPProviderPackageName {
		return extensiontopology.Contribution{}, false, nil
	}
	if err := validatePiMCPProviderSelector(carrier.Source().Ref()); err != nil {
		return extensiontopology.Contribution{}, false, err
	}
	contribution, err := extensiontopology.NewContribution(
		carrier,
		extensiontopology.ContributionSpec{
			Kind: piMCPProviderContributionKind,
			Key:  piMCPProviderContributionKey,
		},
	)
	if err != nil {
		return extensiontopology.Contribution{}, false, err
	}
	return contribution, true, nil
}

func validatePiMCPProviderSelector(sourceRef string) error {
	const prefix = "npm:" + piMCPProviderPackageName + "@"
	if !strings.HasPrefix(sourceRef, prefix) {
		return fmt.Errorf(
			"Pi MCP provider source %q requires an exact or caret-bounded version selector",
			sourceRef,
		)
	}
	selector := strings.TrimPrefix(sourceRef, prefix)
	version := selector
	if after, ok := strings.CutPrefix(selector, "^"); ok {
		version = after
	}
	canonical, err := canonicalStableNPMVersion(version)
	if err != nil {
		return fmt.Errorf("Pi MCP provider selector %q: %w", selector, err)
	}
	if semver.Compare(canonical, piMCPProviderVersionFloor) < 0 ||
		semver.Compare(canonical, piMCPProviderVersionCeiling) >= 0 {
		return fmt.Errorf(
			"Pi MCP provider selector %q falls outside stable >=2.13.0 and <3.0.0",
			selector,
		)
	}
	if strings.HasPrefix(selector, "^") && semver.Major(canonical) != "v2" {
		return fmt.Errorf(
			"Pi MCP provider selector %q may cross an unsupported profile boundary",
			selector,
		)
	}
	return nil
}

func canonicalStableNPMVersion(version string) (string, error) {
	if version == "" || strings.TrimSpace(version) != version || strings.HasPrefix(version, "v") {
		return "", fmt.Errorf("version %q must be a canonical unprefixed semantic version", version)
	}
	canonical := "v" + version
	if !semver.IsValid(canonical) ||
		semver.Canonical(canonical) != canonical ||
		semver.Prerelease(canonical) != "" ||
		semver.Build(canonical) != "" {
		return "", fmt.Errorf("version %q must be a canonical stable semantic version", version)
	}
	return canonical, nil
}
