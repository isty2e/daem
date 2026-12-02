package record

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/desired/entity"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/encoding/jsonstrict"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/supply/artifact"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

const SkillVersion = 26

const SkillBlobDirectory = "members"

const skillOperation = "replace-skill-members"

type Skill struct {
	wire skillWire
}

type skillWire struct {
	Version    int              `json:"version"`
	Operation  string           `json:"operation"`
	ID         string           `json:"operation_id"`
	Before     string           `json:"state_before"`
	After      string           `json:"state_after"`
	Placements []SkillPlacement `json:"placements"`
}

func NewSkill(id string, before, after durable.Snapshot, placements []SkillPlacement, codec durable.SnapshotEncoder) (Skill, error) {
	if codec == nil {
		return Skill{}, ErrStateCodecRequired
	}
	beforeBytes, afterBytes, err := EncodeSnapshots(before, after, codec)
	if err != nil {
		return Skill{}, err
	}
	wire := skillWire{Version: SkillVersion, Operation: skillOperation, ID: id, Before: Fingerprint(beforeBytes), After: Fingerprint(afterBytes), Placements: cloneSkillPlacements(placements)}
	slices.SortFunc(wire.Placements, func(a, b SkillPlacement) int { return strings.Compare(a.HostPath, b.HostPath) })
	record := Skill{wire: wire}
	if err := record.Validate(); err != nil {
		return Skill{}, err
	}
	byDestination := make(map[string]SkillPlacement, len(placements))
	for _, p := range placements {
		byDestination[string(p.Scope)+":"+p.Destination] = p
	}
	beforePaths, afterPaths := before.ManagedPaths(), after.ManagedPaths()
	if len(beforePaths) != len(afterPaths) {
		return Skill{}, fmt.Errorf("skill repair cannot acquire or release installed paths")
	}
	selected := make(map[string]bool)
	for i, old := range beforePaths {
		want := afterPaths[i]
		key := string(old.Scope()) + ":" + old.Destination().String()
		p, ok := byDestination[key]
		if !ok {
			if !old.Equal(want) {
				return Skill{}, fmt.Errorf("unselected managed path changed in skill state successor")
			}
			continue
		}
		if err := p.validateManagedState(old, false); err != nil {
			return Skill{}, err
		}
		if err := p.validateManagedState(want, true); err != nil {
			return Skill{}, err
		}
		if old.Subject() != want.Subject() || !slices.Equal(old.ConsumerTargets(), want.ConsumerTargets()) {
			return Skill{}, fmt.Errorf("skill repair cannot change the owner or consumers")
		}
		selected[key] = true
	}
	if len(selected) != len(placements) {
		return Skill{}, fmt.Errorf("every repaired skill placement requires verified installed state")
	}
	expected, err := before.WithManagedPaths(afterPaths)
	if err != nil || !expected.Equal(after) {
		return Skill{}, fmt.Errorf("skill repair cannot change other state")
	}
	if _, err := record.Encode(); err != nil {
		return Skill{}, err
	}
	return record, nil
}

func (r Skill) OperationID() string { return r.wire.ID }

func (r Skill) Placements() []SkillPlacement { return cloneSkillPlacements(r.wire.Placements) }

func cloneSkillPlacements(in []SkillPlacement) []SkillPlacement {
	out := slices.Clone(in)
	for i := range out {
		p := &out[i]
		p.Installed = slices.Clone(p.Installed)
		p.Desired = slices.Clone(p.Desired)
		p.Effects = slices.Clone(p.Effects)
	}
	return out
}

// StateBoundary matches canonical management state, never the latest lock.
// A prepared retirement is independently matched to the same wire record by
// inventory and means completion even when the state images are identical.
func (r Skill) StateBoundary(snapshot durable.Snapshot, codec durable.SnapshotEncoder, prepared bool) (bool, error) {
	if codec == nil {
		return false, ErrStateCodecRequired
	}
	content, err := codec.Encode(snapshot)
	if err != nil {
		return false, err
	}
	hash := Fingerprint(content)
	before, after := hash == r.wire.Before, hash == r.wire.After
	if !before && !after {
		return false, fmt.Errorf("skill replacement management state is neither recorded state")
	}
	if err := r.validatePlacementsIn(snapshot, after && !before); err != nil {
		return false, err
	}
	return prepared || (after && !before), nil
}

// RequireTerminalState proves the selected state image before retirement.
func (r Skill) RequireTerminalState(snapshot durable.Snapshot, codec durable.SnapshotEncoder, published bool) error {
	if codec == nil {
		return ErrStateCodecRequired
	}
	content, err := codec.Encode(snapshot)
	if err != nil {
		return err
	}
	hex := r.wire.Before
	if published {
		hex = r.wire.After
	}
	if Fingerprint(content) != hex {
		return fmt.Errorf("skill replacement did not reach the selected management state")
	}
	return r.validatePlacementsIn(snapshot, published)
}

func (r Skill) validatePlacementsIn(snapshot durable.Snapshot, after bool) error {
	byPath := make(map[string]durable.ManagedPathState)
	for _, state := range snapshot.ManagedPaths() {
		byPath[string(state.Scope())+":"+state.Destination().String()] = state
	}
	for _, p := range r.wire.Placements {
		state := byPath[string(p.Scope)+":"+p.Destination]
		if err := p.validateManagedState(state, after); err != nil {
			return err
		}
	}
	return nil
}

func (p SkillPlacement) validateManagedState(state durable.ManagedPathState, after bool) error {
	id, ok := topologyprojection.EntityID(state.Subject())
	if !ok || id.Kind() != entity.KindSkill || state.ContentKind() != realization.PathProjectionDirectory ||
		state.Scope() != p.Scope || state.Destination().String() != p.Destination || !state.TreeMembers().Known() {
		return fmt.Errorf("skill journal has no copied-skill ownership at %q", p.Destination)
	}
	membership := p.Installed
	if after {
		membership = p.Desired
	}
	if !slices.Equal(state.TreeMembers().Entries(), membership) {
		return fmt.Errorf("skill journal membership differs from recorded state at %q", p.Destination)
	}
	return nil
}

func (r Skill) Validate() error {
	w := r.wire
	if w.Version != SkillVersion || w.Operation != skillOperation || !IsSafeOperationID(w.ID) || len(w.Placements) == 0 ||
		artifact.ContentHash(w.Before).Validate() != nil || artifact.ContentHash(w.After).Validate() != nil {
		return fmt.Errorf("invalid skill replacement journal envelope")
	}
	paths := make(map[string]bool, len(w.Placements))
	seen := make(map[string]bool, len(w.Placements))
	previous := ""
	for _, p := range w.Placements {
		if err := p.Validate(); err != nil {
			return err
		}
		key := string(p.Scope) + ":" + p.Destination
		if p.HostPath <= previous || seen[key] {
			return fmt.Errorf("unordered or duplicate skill journal placement")
		}
		previous, seen[key], paths[SkillMemberAliasKey(p.HostPath)] = p.HostPath, true, true
	}
	if len(paths) != len(w.Placements) {
		return fmt.Errorf("skill journal placement alias")
	}
	for _, p := range w.Placements {
		for current := filepath.Dir(p.HostPath); current != filepath.Dir(current); current = filepath.Dir(current) {
			if paths[SkillMemberAliasKey(current)] {
				return fmt.Errorf("overlapping skill journal placements")
			}
		}
	}
	return nil
}

func (r Skill) Encode() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(r.wire)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > MaximumBytes {
		return nil, fmt.Errorf("skill replacement journal exceeds %d bytes", MaximumBytes)
	}
	return data, nil
}

func DecodeSkillSnapshot(ctx context.Context, snapshot mutationfs.RegularFileSnapshot, _ string, _ durable.SnapshotCodec) (Loaded, error) {
	if err := ctx.Err(); err != nil {
		return Loaded{}, err
	}
	if snapshot.Identity() == nil || snapshot.Identity().Kind() != mutationfs.EntryKindFile {
		return Loaded{}, fmt.Errorf("skill journal snapshot is uninitialized")
	}
	data := snapshot.Content()
	if int64(len(data)) > MaximumBytes {
		return Loaded{}, fmt.Errorf("skill replacement journal exceeds %d bytes", MaximumBytes)
	}
	version, err := jsonstrict.ValidateVersionedObject(data, "skill replacement journal", MaximumJSONDepth)
	if err != nil {
		return Loaded{}, err
	}
	if version != SkillVersion {
		return Loaded{}, UnsupportedVersion(version)
	}
	var wire skillWire
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return Loaded{}, err
	}
	journal := Skill{wire: wire}
	if err := journal.Validate(); err != nil {
		return Loaded{}, err
	}
	return Loaded{skill: &journal}, nil
}

func DecodeOrdinaryOrSelectedSnapshot(ctx context.Context, snapshot mutationfs.RegularFileSnapshot, path string, codec durable.SnapshotCodec) (Loaded, error) {
	version, err := jsonstrict.ValidateVersionedObject(snapshot.Content(), "recovery inventory journal", MaximumJSONDepth)
	if err != nil {
		return Loaded{}, err
	}
	return decodePathOrOrdinary(ctx, snapshot, path, codec, version)
}

func DecodeInventorySnapshot(ctx context.Context, snapshot mutationfs.RegularFileSnapshot, path string, codec durable.SnapshotCodec) (Loaded, error) {
	version, err := jsonstrict.ValidateVersionedObject(snapshot.Content(), "recovery inventory journal", MaximumJSONDepth)
	if err != nil {
		return Loaded{}, err
	}
	if version == SelectedContributionVersion {
		return DecodeSelectedContributionSnapshot(ctx, snapshot, path, codec)
	}
	return decodePathOrOrdinary(ctx, snapshot, path, codec, version)
}

func decodePathOrOrdinary(ctx context.Context, snapshot mutationfs.RegularFileSnapshot, path string, codec durable.SnapshotCodec, version int) (Loaded, error) {
	if version == SelectedFileVersion {
		return DecodeSelectedFileSnapshot(ctx, snapshot, path, nil)
	}
	if version == SkillVersion {
		return DecodeSkillSnapshot(ctx, snapshot, path, codec)
	}
	return DecodeOrdinarySnapshot(ctx, snapshot, path, codec)
}

// SkillBlob identifies one recorded file image under the private journal. Its
// basename is derived from canonical record order, never from an artifact path.
type SkillBlob struct {
	Name      string
	Placement int
	Member    string
	Before    bool
	State     SkillMemberState
}

func (r Skill) Blobs() []SkillBlob {
	var blobs []SkillBlob
	for i, p := range r.wire.Placements {
		for j, e := range p.Effects {
			if e.Before.Kind == SkillFile {
				blobs = append(blobs, SkillBlob{fmt.Sprintf("%d-%d-before", i, j), i, e.Path, true, e.Before})
			}
			if e.After.Kind == SkillFile {
				blobs = append(blobs, SkillBlob{fmt.Sprintf("%d-%d-after", i, j), i, e.Path, false, e.After})
			}
		}
	}
	return blobs
}
