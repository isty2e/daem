package record

import (
	"fmt"
	"io/fs"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/effect/journal/retirement"
	"github.com/isty2e/daem/internal/output/ownership"
)

const (
	ManagementReleaseVersion = 28
	ReleasePhaseDirectory    = "local"
	ReleaseReadyName         = "ready"
	ReleaseCommittedName     = "committed"
)

type ReleaseControlRole string

const (
	ReleaseManifest    ReleaseControlRole = "manifest"
	ReleaseDefaultLock ReleaseControlRole = "default-lock"
	ReleaseState       ReleaseControlRole = "state"
)

// ReleaseControl has comparison identity and image facts, not an I/O locator.
// An empty before digest denotes absence; an empty after digest denotes retain.
type ReleaseControl struct {
	Role         ReleaseControlRole
	Namespace    pathauthority.Exact
	BeforeSHA256 string
	BeforeMode   fs.FileMode
	AfterSHA256  string
}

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
	Controls    []ReleaseControl
	Storage     *StateStorage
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
	input.Controls = slices.Clone(input.Controls)
	slices.SortFunc(input.Controls, func(left, right ReleaseControl) int {
		return controlOrder(left.Role) - controlOrder(right.Role)
	})
	targets := []pathauthority.Exact{input.Owner.StatefileAuthority()}
	var stateWrite bool
	for index, control := range input.Controls {
		if err := control.validate(); err != nil {
			return ManagementRelease{}, err
		}
		if index > 0 && control.Role == input.Controls[index-1].Role {
			return ManagementRelease{}, fmt.Errorf("management release repeats a control file role")
		}
		if control.Role == ReleaseState {
			if !control.Namespace.Equal(input.Owner.StatefileAuthority()) {
				return ManagementRelease{}, fmt.Errorf("management release state differs from its owner namespace")
			}
			stateWrite = control.AfterSHA256 != ""
			continue
		}
		targets = append(targets, control.Namespace)
	}

	if input.Storage != nil {
		storage := *input.Storage
		if err := storage.validate(input.Controls); err != nil {
			return ManagementRelease{}, err
		}
		input.Storage = &storage
	}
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
	if !stateWrite && input.Outputs == nil && input.Carriers == nil {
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

func controlOrder(role ReleaseControlRole) int {
	switch role {
	case ReleaseManifest:
		return 1
	case ReleaseDefaultLock:
		return 2
	case ReleaseState:
		return 3
	default:
		return 0
	}
}

func (control ReleaseControl) validate() error {
	if controlOrder(control.Role) == 0 {
		return fmt.Errorf("unknown management release control file role")
	}
	if control.BeforeSHA256 != "" {
		if !isReleaseSHA256(control.BeforeSHA256) || control.BeforeMode == 0 || control.BeforeMode&^fs.ModePerm != 0 {
			return fmt.Errorf("management release has invalid before-image facts")
		}
	} else if control.BeforeMode != 0 {
		return fmt.Errorf("management release absent before-image carries mode")
	}
	if control.AfterSHA256 != "" {
		if control.BeforeSHA256 == "" || !isReleaseSHA256(control.AfterSHA256) || control.BeforeSHA256 == control.AfterSHA256 {
			return fmt.Errorf("management release writes require distinct existing file images")
		}
	} else if control.Role != ReleaseState {
		return fmt.Errorf("only State may be retained as a management release control")
	}
	return nil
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

func (release ManagementRelease) Controls() []ReleaseControl {
	return slices.Clone(release.input.Controls)
}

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
