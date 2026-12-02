package record

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/journal/recovery"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/encoding/jsonstrict"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

const (
	SelectedFileVersion   = 27
	selectedFileOperation = "replace-selected-file"
)

// SelectedFileImage is ordinary no-follow file evidence, not an attachment or an
// aggregate/file-container authority. The zero image denotes qualified absence.
type SelectedFileImage struct {
	Present bool        `json:"present"`
	Mode    fs.FileMode `json:"mode,omitempty"`
	Group   string      `json:"group,omitempty"`
	Size    int64       `json:"size,omitempty"`
	Digest  string      `json:"digest,omitempty"`
}

func (image SelectedFileImage) validate() error {
	if !image.Present {
		if image != (SelectedFileImage{}) {
			return fmt.Errorf("absent selected file has image evidence")
		}
		return nil
	}
	if image.Mode != image.Mode.Perm() || !validSelectedGroup(image.Group) || image.Size < 0 || image.Size > artifact.MaximumInstalledTreeBytes || artifact.ContentHash(image.Digest).Validate() != nil {
		return fmt.Errorf("invalid selected file image")
	}
	return nil
}

type SelectedFilePlacement struct {
	SubjectKey        string                           `json:"subject"`
	Projection        string                           `json:"projection"`
	Scope             target.Scope                     `json:"scope"`
	Destination       string                           `json:"destination"`
	Consumers         []target.Target                  `json:"consumers"`
	HostPath          string                           `json:"host_path"`
	RootPath          string                           `json:"root_path"`
	RootObject        string                           `json:"root_object"`
	RootMount         string                           `json:"root_mount"`
	ParentObject      string                           `json:"parent_object"`
	ParentMount       string                           `json:"parent_mount"`
	InstalledBaseline artifact.ContentHash             `json:"installed_baseline"`
	InstalledMode     fs.FileMode                      `json:"installed_mode,omitempty"`
	DesiredSource     artifact.ContentHash             `json:"desired_source"`
	DesiredInstalled  artifact.ContentHash             `json:"desired_installed"`
	Permissions       realization.PathPermissionPolicy `json:"permissions"`
	DesiredMode       fs.FileMode                      `json:"desired_mode,omitempty"`
	Before            SelectedFileImage                `json:"before"`
	After             SelectedFileImage                `json:"after"`
}

func (p SelectedFilePlacement) Provenance() (rootedpath.AuthorityProvenance, error) {
	return rootedpath.NewAuthorityProvenance(p.RootPath, p.RootObject, p.RootMount)
}

func (p SelectedFilePlacement) ParentProvenance() (rootedpath.AuthorityProvenance, error) {
	return rootedpath.NewAuthorityProvenance(filepath.Dir(p.HostPath), p.ParentObject, p.ParentMount)
}

func (p SelectedFilePlacement) LogicalDestination() (output.Destination, error) {
	logical, err := output.Parse(p.Destination)
	if err != nil {
		return output.Destination{}, err
	}
	return logical, logical.ValidateScope(p.Scope)
}

func (p SelectedFilePlacement) Fingerprint() (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return Fingerprint(encoded), nil
}

func (p SelectedFilePlacement) Validate() error {
	logical, err := p.LogicalDestination()
	if err != nil {
		return err
	}
	if _, err := p.Provenance(); err != nil {
		return err
	}
	if _, err := p.ParentProvenance(); err != nil {
		return err
	}
	if err := validateSelectedHostPath(p.HostPath, p.RootPath); err != nil {
		return err
	}
	id, err := entity.Parse(p.SubjectKey)
	if err != nil {
		return err
	}
	if !p.After.Present || p.Before.Size > recovery.MaximumRecoveryBackupFileBytes && p.Before != p.After {
		return fmt.Errorf("selected file requires a publish image and bounded displaced image")
	}
	if err := p.Before.validate(); err != nil {
		return err
	}
	if err := p.After.validate(); err != nil {
		return err
	}
	if p.Before.Present && p.Before.Group != p.After.Group {
		return fmt.Errorf("selected file cannot change the ordinary group")
	}
	if p.InstalledBaseline.ValidateManaged() != nil || p.DesiredSource.Validate() != nil || !p.DesiredInstalled.IsInstalled() || p.DesiredInstalled.ValidateManaged() != nil {
		return fmt.Errorf("selected file requires its installed and desired content identities")
	}
	consumers, err := target.CanonicalSet(p.Consumers)
	if err != nil || len(consumers) == 0 || !slices.Equal(consumers, p.Consumers) {
		return fmt.Errorf("invalid selected file consumers")
	}
	switch id.Kind() {
	case entity.KindInstructions:
		if p.Permissions != realization.PathPermissionsExecutableClass || p.DesiredMode != 0 || (p.Before.Present && p.Before.Mode != p.After.Mode) ||
			(!p.Before.Present && p.After.Mode != 0o600 && p.After.Mode != 0o700) {
			return fmt.Errorf("invalid instruction replacement mode")
		}
		for _, c := range p.Consumers {
			placement, err := profile.ManagedFilePlacementFor(id.Kind(), c, p.Scope, logical)
			if err != nil || placement.ID() != p.Projection {
				return fmt.Errorf("invalid recorded instruction placement")
			}
		}
	case entity.KindHookAsset:
		placement, err := profile.HookAssetPlacementFor(p.Scope, p.Consumers)
		if err != nil || placement.ID() != p.Projection || p.Permissions != realization.PathPermissionsExact || p.After.Mode != p.DesiredMode ||
			(p.DesiredMode != 0o600 && p.DesiredMode != 0o700) {
			return fmt.Errorf("invalid recorded hook asset placement or mode")
		}
		dest, err := placement.Destination(id.Name(), p.DesiredSource)
		if err != nil || dest != logical {
			return fmt.Errorf("hook asset repair cannot move a content-addressed placement")
		}
	default:
		return fmt.Errorf("selected file recovery requires an instruction or hook asset")
	}
	return nil
}

func (p SelectedFilePlacement) matchState(path durable.ManagedPathState, published bool) error {
	id, ok := topologyprojection.EntityID(path.Subject())
	if !ok || id.String() != p.SubjectKey || path.Subject().Namespace() != p.Projection || path.Subject().Kind() != topology.SubjectProjection ||
		path.Scope() != p.Scope || path.Destination().String() != p.Destination || !slices.Equal(path.ConsumerTargets(), p.Consumers) ||
		path.ContentKind() != realization.PathProjectionFile || path.TreeMembers().Known() || path.PermissionPolicy() != p.Permissions {
		return fmt.Errorf("state no longer identifies the recorded selected file %q", p.Destination)
	}
	if !published {
		if path.ContentHash() != p.InstalledBaseline || path.FileMode() != p.InstalledMode {
			return fmt.Errorf("selected file baseline changed at %q", p.Destination)
		}
	} else if (path.ContentHash() != p.DesiredInstalled && path.ContentHash() != p.DesiredSource) || path.FileMode() != p.DesiredMode {
		return fmt.Errorf("selected file successor does not record the selected desired state at %q", p.Destination)
	}
	return nil
}

type (
	SelectedFile     struct{ wire selectedFileWire }
	selectedFileWire struct {
		Version    int                     `json:"version"`
		Operation  string                  `json:"operation"`
		ID         string                  `json:"operation_id"`
		Before     string                  `json:"state_before"`
		After      string                  `json:"state_after"`
		Placements []SelectedFilePlacement `json:"placements"`
	}
)

func NewSelectedFile(id string, before, after durable.Snapshot, placements []SelectedFilePlacement, codec durable.SnapshotEncoder) (SelectedFile, error) {
	oldBytes, newBytes, err := EncodeSnapshots(before, after, codec)
	if err != nil {
		return SelectedFile{}, err
	}
	w := selectedFileWire{SelectedFileVersion, selectedFileOperation, id, Fingerprint(oldBytes), Fingerprint(newBytes), cloneSelectedFiles(placements)}
	slices.SortFunc(w.Placements, func(a, b SelectedFilePlacement) int { return strings.Compare(a.HostPath, b.HostPath) })
	value := SelectedFile{w}
	if err := value.Validate(); err != nil {
		return SelectedFile{}, err
	}
	if err := value.matchState(before, false); err != nil {
		return SelectedFile{}, err
	}
	if err := value.matchState(after, true); err != nil {
		return SelectedFile{}, err
	}
	oldPaths, newPaths := before.ManagedPaths(), after.ManagedPaths()
	if len(oldPaths) != len(newPaths) {
		return SelectedFile{}, fmt.Errorf("selected file repair cannot acquire or release a path")
	}
	selected := make(map[string]bool, len(placements))
	for _, p := range placements {
		selected[string(p.Scope)+":"+p.Destination] = true
	}
	for i, old := range oldPaths {
		now := newPaths[i]
		if old.Subject() != now.Subject() || old.Scope() != now.Scope() || old.Destination() != now.Destination() || !selected[string(old.Scope())+":"+old.Destination().String()] && !old.Equal(now) {
			return SelectedFile{}, fmt.Errorf("selected file successor changes an unrelated path")
		}
	}
	untouched, err := before.WithManagedPaths(newPaths)
	if err != nil || !untouched.Equal(after) {
		return SelectedFile{}, fmt.Errorf("selected file successor changes unrelated management state")
	}
	if _, err := value.Encode(); err != nil {
		return SelectedFile{}, err
	}
	return value, nil
}

func cloneSelectedFiles(placements []SelectedFilePlacement) []SelectedFilePlacement {
	out := slices.Clone(placements)
	for i := range out {
		out[i].Consumers = slices.Clone(out[i].Consumers)
	}
	return out
}

func (r SelectedFile) OperationID() string { return r.wire.ID }
func (r SelectedFile) Placements() []SelectedFilePlacement {
	return cloneSelectedFiles(r.wire.Placements)
}

func (r SelectedFile) Validate() error {
	w := r.wire
	if w.Version != SelectedFileVersion || w.Operation != selectedFileOperation || !IsSafeOperationID(w.ID) || len(w.Placements) == 0 || artifact.ContentHash(w.Before).Validate() != nil || artifact.ContentHash(w.After).Validate() != nil {
		return fmt.Errorf("invalid selected file journal envelope")
	}
	paths, addresses := make(map[string]bool), make(map[string]bool)
	previous := ""
	change := w.Before != w.After
	for _, p := range w.Placements {
		if err := p.Validate(); err != nil {
			return err
		}
		change = change || p.Before != p.After
		address := string(p.Scope) + ":" + p.Destination
		host := SkillMemberAliasKey(p.HostPath)
		if p.SubjectKey != w.Placements[0].SubjectKey || p.HostPath <= previous || addresses[address] || paths[host] {
			return fmt.Errorf("selected file journal has overlapping placements or multiple selections")
		}
		previous, addresses[address], paths[host] = p.HostPath, true, true
	}
	for _, p := range w.Placements {
		for ancestor := filepath.Dir(p.HostPath); ancestor != filepath.Dir(ancestor); ancestor = filepath.Dir(ancestor) {
			if paths[SkillMemberAliasKey(ancestor)] {
				return fmt.Errorf("selected file journal has overlapping placements")
			}
		}
	}
	if !change {
		return fmt.Errorf("selected file journal has no effect")
	}
	return nil
}

func (r SelectedFile) Encode() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(r.wire)
	if err != nil {
		return nil, err
	}
	if int64(len(encoded)) > MaximumBytes {
		return nil, fmt.Errorf("selected file journal exceeds %d bytes", MaximumBytes)
	}
	return encoded, nil
}

func (r SelectedFile) matchState(snapshot durable.Snapshot, after bool) error {
	byAddress := make(map[string][]durable.ManagedPathState)
	for _, state := range snapshot.ManagedPaths() {
		key := string(state.Scope()) + ":" + state.Destination().String()
		byAddress[key] = append(byAddress[key], state)
	}
	for _, p := range r.wire.Placements {
		states := byAddress[string(p.Scope)+":"+p.Destination]
		if len(states) != 1 {
			return fmt.Errorf("selected file %q has no unique managed owner", p.Destination)
		}
		if err := p.matchState(states[0], after); err != nil {
			return err
		}
	}
	return nil
}

func (r SelectedFile) StateBoundary(snapshot durable.Snapshot, codec durable.SnapshotEncoder, prepared bool) (bool, error) {
	if codec == nil {
		return false, ErrStateCodecRequired
	}
	content, err := codec.Encode(snapshot)
	if err != nil {
		return false, err
	}
	digest := Fingerprint(content)
	before, after := digest == r.wire.Before, digest == r.wire.After
	if !before && !after {
		return false, fmt.Errorf("selected file management state is neither recorded state")
	}
	if err := r.matchState(snapshot, after && !before); err != nil {
		return false, err
	}
	return prepared || after && !before, nil
}

func (r SelectedFile) RequireTerminalState(snapshot durable.Snapshot, codec durable.SnapshotEncoder, after bool) error {
	if codec == nil {
		return ErrStateCodecRequired
	}
	content, err := codec.Encode(snapshot)
	if err != nil {
		return err
	}
	want := r.wire.Before
	if after {
		want = r.wire.After
	}
	if Fingerprint(content) != want {
		return fmt.Errorf("selected file replacement has not reached its terminal management state")
	}
	return r.matchState(snapshot, after)
}

func DecodeSelectedFileSnapshot(ctx context.Context, snapshot mutationfs.RegularFileSnapshot, _ string, _ durable.SnapshotCodec) (Loaded, error) {
	if err := ctx.Err(); err != nil {
		return Loaded{}, err
	}
	if snapshot.Identity() == nil || snapshot.Identity().Kind() != mutationfs.EntryKindFile {
		return Loaded{}, fmt.Errorf("selected file journal snapshot is uninitialized")
	}
	data := snapshot.Content()
	if int64(len(data)) > MaximumBytes {
		return Loaded{}, fmt.Errorf("selected file journal exceeds %d bytes", MaximumBytes)
	}
	version, err := jsonstrict.ValidateVersionedObject(data, "selected file journal", MaximumJSONDepth)
	if err != nil {
		return Loaded{}, err
	}
	if version != SelectedFileVersion {
		return Loaded{}, UnsupportedVersion(version)
	}
	var wire selectedFileWire
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return Loaded{}, err
	}
	value := SelectedFile{wire}
	if err := value.Validate(); err != nil {
		return Loaded{}, err
	}
	return Loaded{selectedFile: &value}, nil
}

// SelectedFileBlob uses a fixed basename derived solely from placement order.
type SelectedFileBlob struct {
	Placement int
	Before    bool
	Name      string
	Image     SelectedFileImage
}

func (r SelectedFile) Blobs() []SelectedFileBlob {
	var out []SelectedFileBlob
	for i, p := range r.wire.Placements {
		if p.Before == p.After {
			continue
		}
		if p.Before.Present {
			out = append(out, SelectedFileBlob{i, true, fmt.Sprintf("%d-before", i), p.Before})
		}
		out = append(out, SelectedFileBlob{i, false, fmt.Sprintf("%d-after", i), p.After})
	}
	return out
}
