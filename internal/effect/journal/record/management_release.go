package record

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	"github.com/isty2e/daem/internal/output/ownership"
)

const (
	ManagementReleaseVersion = 29
	ReleasePhaseDirectory    = "local"
	ReleaseReadyName         = "ready"
	ReleaseCommittedName     = "committed"
)

type ReleaseOutputs struct {
	Registry pathauthority.Exact
	Selected ownership.OwnOutputRelease
}

type ReleaseCarriers struct {
	Registry pathauthority.Exact
	Selected carrier.OwnRelease
}

type ManagementReleaseInput struct {
	OperationID string
	Owner       stateauthority.Authority
	Storage     StateStorage
	Outputs     *ReleaseOutputs
	Carriers    *ReleaseCarriers
}

// ManagementRelease is a closed local transaction and its selected old
// registry facts. The immutable record never grants host-effect authority
// or establishes the local phase.
type ManagementRelease struct {
	input   ManagementReleaseInput
	content []byte
}

func NewManagementRelease(input ManagementReleaseInput) (ManagementRelease, error) {
	if err := retirement.ValidateOperationID(input.OperationID); err != nil {
		return ManagementRelease{}, err
	}
	if err := input.Owner.Validate(); err != nil {
		return ManagementRelease{}, err
	}
	if err := input.Storage.validate(); err != nil {
		return ManagementRelease{}, err
	}
	targets := []pathauthority.Exact{input.Owner.StatefileAuthority()}
	if input.Outputs != nil {
		outputs := *input.Outputs
		if outputs.Selected.Validate() != nil || !outputs.Selected.Owner().Equal(input.Owner) {
			return ManagementRelease{}, fmt.Errorf("management release requires a nonempty own output reduction")
		}
		targets = append(targets, outputs.Registry)
		input.Outputs = &outputs
	}
	if input.Carriers != nil {
		carriers := *input.Carriers
		if carriers.Selected.Validate() != nil || !carriers.Selected.Owner().Equal(input.Owner) {
			return ManagementRelease{}, fmt.Errorf("management release requires a nonempty own carrier reduction")
		}
		targets = append(targets, carriers.Registry)
		input.Carriers = &carriers
	}
	if input.Storage.AfterSHA256 == "" && input.Outputs == nil && input.Carriers == nil {
		return ManagementRelease{}, fmt.Errorf("management release does not reduce any recorded management")
	}
	for index, namespace := range targets {
		if err := namespace.Validate(); err != nil {
			return ManagementRelease{}, err
		}
		for _, prior := range targets[:index] {
			if namespace.MayOverlap(prior) {
				return ManagementRelease{}, fmt.Errorf("management release metadata targets overlap")
			}
		}
	}

	content, err := encodeManagementRelease(input)
	if err != nil {
		return ManagementRelease{}, err
	}
	return ManagementRelease{input: input, content: content}, nil
}

func (release ManagementRelease) Validate() error {
	if len(release.content) == 0 {
		return fmt.Errorf("management release is uninitialized")
	}
	return nil
}

func (release ManagementRelease) OperationID() string { return release.input.OperationID }

// WithOperationID assigns the journal name without rebuilding a subset of
// the control and registry selections approved during planning.
func (release ManagementRelease) WithOperationID(id string) (ManagementRelease, error) {
	input := release.input
	input.OperationID = id
	return NewManagementRelease(input)
}

func (release ManagementRelease) Owner() stateauthority.Authority { return release.input.Owner }

func (release ManagementRelease) Outputs() (ReleaseOutputs, bool) {
	if release.input.Outputs == nil {
		return ReleaseOutputs{}, false
	}
	return *release.input.Outputs, true
}

func (release ManagementRelease) Carriers() (ReleaseCarriers, bool) {
	if release.input.Carriers == nil {
		return ReleaseCarriers{}, false
	}
	return *release.input.Carriers, true
}

func (release ManagementRelease) Encode() []byte { return slices.Clone(release.content) }

func (release ManagementRelease) Witness() []byte { return []byte(Fingerprint(release.content) + "\n") }

func isReleaseSHA256(value string) bool {
	digest, prefixed := strings.CutPrefix(value, "sha256:")
	if !prefixed || len(digest) != sha256.Size*2 {
		return false
	}
	for _, digit := range digest {
		if !('0' <= digit && digit <= '9') && !('a' <= digit && digit <= 'f') {
			return false
		}
	}
	return true
}
