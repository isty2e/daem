package record

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	"github.com/isty2e/daem/internal/encoding/jsonstrict"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/ownership"
)

const managementReleasePurpose = "management-release"

type managementReleaseWire struct {
	Version     int                    `json:"version"`
	Purpose     string                 `json:"purpose"`
	OperationID string                 `json:"operation_id"`
	Owner       recoveryStateAuthority `json:"owner"`
	Controls    []releaseControlWire   `json:"local_controls"`
	Storage     *stateStorageWire      `json:"state_storage,omitempty"`
	Outputs     *releaseOutputsWire    `json:"outputs,omitempty"`
	Carriers    *releaseCarriersWire   `json:"carriers,omitempty"`
}

type stateStorageWire struct {
	Parent      recoveryRootProvenance `json:"parent"`
	BeforeBytes int64                  `json:"before_bytes"`
	AfterBytes  int64                  `json:"after_bytes"`
}

type releaseControlWire struct {
	Role         ReleaseControlRole `json:"role"`
	Namespace    pathAuthorityDTO   `json:"namespace"`
	BeforeSHA256 string             `json:"before_sha256"`
	BeforeMode   uint32             `json:"before_mode"`
	AfterSHA256  string             `json:"after_sha256"`
}

type releaseOutputsWire struct {
	Registry  pathAuthorityDTO      `json:"registry"`
	Unbound   []recoveryClaimValue  `json:"unbound"`
	Documents []releaseDocumentWire `json:"documents"`
}

type releaseDocumentWire struct {
	Destination string                      `json:"destination"`
	Namespace   recoveryDocumentObservation `json:"namespace"`
	Before      []recoveryClaimValue        `json:"claims_before"`
	Removed     []recoveryClaimValue        `json:"claims_removed"`
	Binding     *releaseBindingWire         `json:"binding_before,omitempty"`
}

type releaseBindingWire struct {
	Owner     recoveryStateAuthority `json:"owner"`
	Authority pathAuthorityDTO       `json:"authority"`
	Retain    bool                   `json:"retain"`
}

type releaseCarriersWire struct {
	Registry pathAuthorityDTO `json:"registry"`
	Selected json.RawMessage  `json:"selected"`
}

func encodeManagementRelease(input ManagementReleaseInput) ([]byte, error) {
	wire := managementReleaseWire{
		Version: ManagementReleaseVersion, Purpose: managementReleasePurpose,
		OperationID: input.OperationID, Owner: persistedReleaseOwner(input.Owner),
		Controls: make([]releaseControlWire, 0, len(input.Controls)),
	}
	if storage := input.Storage; storage != nil {
		wire.Version = StateReleaseVersion
		wire.Storage = &stateStorageWire{
			Parent:      persistedRecoveryRootProvenance(storage.Parent),
			BeforeBytes: storage.BeforeBytes, AfterBytes: storage.AfterBytes,
		}
	}
	for _, control := range input.Controls {
		wire.Controls = append(wire.Controls, releaseControlWire{
			Role: control.Role, Namespace: *persistedPathAuthority(control.Namespace),
			BeforeSHA256: control.BeforeSHA256, BeforeMode: uint32(control.BeforeMode), AfterSHA256: control.AfterSHA256,
		})
	}
	var err error
	if input.Outputs != nil {
		wire.Outputs, err = encodeReleaseOutputs(*input.Outputs)
		if err != nil {
			return nil, err
		}
	}
	if input.Carriers != nil {
		content, err := carrierclaim.EncodeReleaseClaimsV28(input.Carriers.Selected)
		if err != nil {
			return nil, err
		}
		wire.Carriers = &releaseCarriersWire{Registry: *persistedPathAuthority(input.Carriers.Registry), Selected: content}
	}
	content, err := json.MarshalIndent(wire, "", "  ")
	if err != nil {
		return nil, err
	}
	if int64(len(content))+1 > MaximumBytes {
		return nil, fmt.Errorf("management release exceeds the journal byte envelope")
	}
	return append(content, '\n'), nil
}

func encodeReleaseOutputs(outputs ReleaseOutputs) (*releaseOutputsWire, error) {
	unbound, err := persistedDocumentClaims(outputs.Selected.UnboundClaims())
	if err != nil {
		return nil, err
	}
	wire := &releaseOutputsWire{Registry: *persistedPathAuthority(outputs.Registry), Unbound: unbound, Documents: []releaseDocumentWire{}}
	for _, document := range outputs.Selected.Documents() {
		exact, missing := document.Namespace()
		var namespace NativeReleaseNamespace
		if !exact.IsZero() {
			namespace, err = NewNativeReleaseExactNamespace(exact)
		} else {
			namespace, err = NewNativeReleaseProvisionalNamespace(missing)
		}
		if err != nil {
			return nil, err
		}
		before, err := persistedDocumentClaims(document.BeforeClaims())
		if err != nil {
			return nil, err
		}
		removed, err := persistedDocumentClaims(document.RemovedClaims())
		if err != nil {
			return nil, err
		}
		row := releaseDocumentWire{
			Destination: document.BindingDestination().String(), Namespace: namespace.value, Before: before, Removed: removed,
		}
		if binding, present := document.BindingBefore().Get(); present {
			_, retain := document.BindingAfter().Get()
			row.Binding = &releaseBindingWire{Owner: persistedReleaseOwner(binding.Owner()), Authority: *persistedPathAuthority(binding.PathAuthority()), Retain: retain}
		}
		wire.Documents = append(wire.Documents, row)
	}
	return wire, nil
}

// ValidateEncoding uses the journal reader on the exact proposed bytes before
// publication, without establishing the phase or granting recovery authority.
func (release ManagementRelease) ValidateEncoding(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("management release requires context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := decodeManagementRelease(release.content)
	if err != nil {
		return fmt.Errorf("management release encoding is not recoverable: %w", err)
	}
	return ctx.Err()
}

// DecodeManagementReleaseSnapshot admits only this purpose, with exact
// canonical bytes so the phase witness and retirement identify one record.
func DecodeManagementReleaseSnapshot(ctx context.Context, snapshot mutationfs.RegularFileSnapshot, path string, _ durable.SnapshotCodec) (Loaded, error) {
	if ctx == nil {
		return Loaded{}, fmt.Errorf("management release requires context")
	}
	if err := ctx.Err(); err != nil {
		return Loaded{}, err
	}
	if snapshot.Identity() == nil || snapshot.Identity().Kind() != mutationfs.EntryKindFile {
		return Loaded{}, fmt.Errorf("management release journal %q requires a regular-file snapshot", path)
	}
	release, err := decodeManagementRelease(snapshot.Content())
	if err != nil {
		return Loaded{}, err
	}
	if err := ctx.Err(); err != nil {
		return Loaded{}, err
	}
	return Loaded{managementRelease: &release}, nil
}

func decodeManagementRelease(content []byte) (ManagementRelease, error) {
	if int64(len(content)) > MaximumBytes {
		return ManagementRelease{}, fmt.Errorf("management release exceeds the journal byte envelope")
	}
	if err := jsonstrict.ValidateRecord(content, "management release", MaximumJSONDepth); err != nil {
		return ManagementRelease{}, err
	}
	var wire managementReleaseWire
	if err := decodeRecoveryJSONStrict(content, &wire); err != nil {
		return ManagementRelease{}, err
	}
	if !SupportsManagementReleaseVersion(wire.Version) || (wire.Version == StateReleaseVersion) != (wire.Storage != nil) || wire.Purpose != managementReleasePurpose {
		return ManagementRelease{}, fmt.Errorf("invalid management release journal purpose or version")
	}
	owner, err := wire.Owner.canonical()
	if err != nil {
		return ManagementRelease{}, err
	}
	input := ManagementReleaseInput{OperationID: wire.OperationID, Owner: owner}
	if storage := wire.Storage; storage != nil {
		parent, err := storage.Parent.canonical()
		if err != nil {
			return ManagementRelease{}, err
		}
		input.Storage = &StateStorage{Parent: parent, BeforeBytes: storage.BeforeBytes, AfterBytes: storage.AfterBytes}
	}
	for _, row := range wire.Controls {
		namespace, err := canonicalPathAuthority(row.Namespace)
		if err != nil {
			return ManagementRelease{}, err
		}
		input.Controls = append(input.Controls, ReleaseControl{
			Role: row.Role, Namespace: namespace,
			BeforeSHA256: row.BeforeSHA256, BeforeMode: fs.FileMode(row.BeforeMode), AfterSHA256: row.AfterSHA256,
		})
	}
	if wire.Outputs != nil {
		input.Outputs, err = wire.Outputs.canonical(owner)
		if err != nil {
			return ManagementRelease{}, err
		}
	}
	if wire.Carriers != nil {
		input.Carriers, err = wire.Carriers.canonical(owner)
		if err != nil {
			return ManagementRelease{}, err
		}
	}
	release, err := NewManagementRelease(input)
	if err != nil {
		return ManagementRelease{}, err
	}
	if !bytes.Equal(release.content, content) {
		return ManagementRelease{}, fmt.Errorf("management release does not have the canonical journal encoding")
	}
	return release, nil
}

func (wire releaseOutputsWire) canonical(owner stateauthority.Authority) (*ReleaseOutputs, error) {
	registry, err := canonicalPathAuthority(wire.Registry)
	if err != nil {
		return nil, err
	}
	unbound, err := releaseClaims(wire.Unbound)
	if err != nil {
		return nil, err
	}
	documents := make([]ownership.OwnDocumentRelease, 0, len(wire.Documents))
	for _, row := range wire.Documents {
		document, err := row.canonical(owner)
		if err != nil {
			return nil, err
		}
		documents = append(documents, document)
	}
	selected, err := ownership.NewOwnOutputRelease(owner, unbound, documents)
	if err != nil {
		return nil, err
	}
	return &ReleaseOutputs{Registry: registry, Selected: selected}, nil
}

func (wire releaseDocumentWire) canonical(owner stateauthority.Authority) (ownership.OwnDocumentRelease, error) {
	destination, err := output.Parse(wire.Destination)
	if err != nil {
		return ownership.OwnDocumentRelease{}, err
	}
	if err := wire.Namespace.validate(); err != nil {
		return ownership.OwnDocumentRelease{}, err
	}
	var scope ownership.DocumentScope
	if wire.Namespace.Kind == "exact" {
		exact, _ := canonicalPathAuthority(*wire.Namespace.Authority)
		scope, err = ownership.NewDocumentScope([]pathauthority.Exact{exact}, nil)
	} else {
		missing, _ := wire.Namespace.provisional()
		scope, err = ownership.NewDocumentScope(nil, []pathauthority.Provisional{missing})
	}
	if err != nil {
		return ownership.OwnDocumentRelease{}, err
	}
	before, err := releaseClaims(wire.Before)
	if err != nil {
		return ownership.OwnDocumentRelease{}, err
	}
	removed, err := releaseClaims(wire.Removed)
	if err != nil {
		return ownership.OwnDocumentRelease{}, err
	}
	addresses := make([]ownership.ManagedAddress, len(removed))
	for index, claim := range removed {
		addresses[index] = claim.Address()
	}
	binding := ownership.NoDocumentBinding()
	retain := false
	if wire.Binding != nil {
		bindingOwner, err := wire.Binding.Owner.canonical()
		if err != nil || !bindingOwner.Equal(owner) {
			return ownership.OwnDocumentRelease{}, fmt.Errorf("management release binding differs from the selected owner")
		}
		exact, err := canonicalPathAuthority(wire.Binding.Authority)
		if err != nil {
			return ownership.OwnDocumentRelease{}, err
		}
		value, err := ownership.NewDocumentBinding(bindingOwner, destination, exact)
		if err != nil {
			return ownership.OwnDocumentRelease{}, err
		}
		binding, err = ownership.PresentDocumentBinding(value)
		if err != nil {
			return ownership.OwnDocumentRelease{}, err
		}
		retain = wire.Binding.Retain
	}
	return ownership.NewOwnDocumentRelease(ownership.OwnDocumentReleaseInput{
		Owner: owner, Scope: scope, BeforeClaims: before, RemovalAddresses: addresses,
		BindingDestination: destination, BindingBefore: binding, RetainBinding: retain,
	})
}

func (wire releaseCarriersWire) canonical(owner stateauthority.Authority) (*ReleaseCarriers, error) {
	registry, err := canonicalPathAuthority(wire.Registry)
	if err != nil {
		return nil, err
	}
	selected, err := carrierclaim.DecodeReleaseClaimsV28(wire.Selected, owner)
	if err != nil {
		return nil, err
	}
	return &ReleaseCarriers{Registry: registry, Selected: selected}, nil
}
