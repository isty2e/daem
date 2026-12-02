package record

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/isty2e/daem/internal/effect/journal/recovery"

	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/target"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type SkillMemberKind string

const (
	SkillAbsent    SkillMemberKind = "absent"
	SkillDirectory SkillMemberKind = "directory"
	SkillFile      SkillMemberKind = "file"
)

type SkillMemberState struct {
	Kind   SkillMemberKind `json:"kind"`
	Mode   fs.FileMode     `json:"mode,omitempty"`
	Size   int64           `json:"size,omitempty"`
	Digest string          `json:"digest,omitempty"`
	Group  string          `json:"group,omitempty"`
}

func (s SkillMemberState) Equal(other SkillMemberState) bool {
	return s == other
}

// The group field is absent on platforms without numeric creation GIDs.
func validSelectedGroup(group string) bool {
	if group == "" {
		return true
	}
	value, ok := strings.CutPrefix(group, "gid:")
	if !ok {
		return false
	}
	n, err := strconv.ParseUint(value, 10, 32)
	return err == nil && value == strconv.FormatUint(n, 10)
}

func (s SkillMemberState) validate() error {
	switch s.Kind {
	case SkillAbsent:
		if s.Mode == 0 && s.Size == 0 && s.Digest == "" && s.Group == "" {
			return nil
		}
	case SkillDirectory:
		if s.Mode == s.Mode.Perm() && s.Size == 0 && s.Digest == "" && validSelectedGroup(s.Group) {
			return nil
		}
	case SkillFile:
		if s.Mode == s.Mode.Perm() && s.Size >= 0 && s.Size <= artifact.MaximumInstalledTreeBytes && artifact.ContentHash(s.Digest).Validate() == nil && validSelectedGroup(s.Group) {
			return nil
		}
	}
	return fmt.Errorf("invalid skill member state")
}

// SkillMemberEffect describes one exact member transition, not a tree backup.
// "." is admitted only for recreation of a missing skill root.
type SkillMemberEffect struct {
	Path   string           `json:"path"`
	Before SkillMemberState `json:"before"`
	After  SkillMemberState `json:"after"`
}

type SkillPlacement struct {
	Scope       target.Scope        `json:"scope"`
	Destination string              `json:"destination"`
	HostPath    string              `json:"host_path"`
	RootPath    string              `json:"root_path"`
	RootObject  string              `json:"root_object"`
	RootMount   string              `json:"root_mount"`
	Installed   []string            `json:"installed"`
	Desired     []string            `json:"desired"`
	Effects     []SkillMemberEffect `json:"effects"`
}

func (p SkillPlacement) Provenance() (rootedpath.AuthorityProvenance, error) {
	return rootedpath.NewAuthorityProvenance(p.RootPath, p.RootObject, p.RootMount)
}

func (p SkillPlacement) LogicalDestination() (output.Destination, error) {
	d, err := output.Parse(p.Destination)
	if err != nil {
		return output.Destination{}, err
	}
	return d, d.ValidateScope(p.Scope)
}

func (p SkillPlacement) Fingerprint() (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	content, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return Fingerprint(content), nil
}

func ValidateSkillMemberPath(name string) error {
	rel, err := rootedpath.NewRelativeDestination(name)
	if err != nil || !fs.ValidPath(name) || rel.Path() != name || strings.Count(name, "/") > artifact.MaximumInstalledTreeDepth {
		return fmt.Errorf("invalid skill member path %q", name)
	}
	return nil
}

// SkillMemberAliasKey rejects portable case and normalization aliases among
// shipped paths. Existing entries additionally undergo a native lookup.
func SkillMemberAliasKey(name string) string {
	return norm.NFC.String(cases.Fold().String(norm.NFC.String(name)))
}

func (p SkillPlacement) Validate() error {
	if _, err := p.LogicalDestination(); err != nil {
		return err
	}
	if _, err := p.Provenance(); err != nil {
		return err
	}
	if len(p.Effects) > 2*artifact.MaximumInstalledTreeEntries+1 {
		return fmt.Errorf("too many skill member effects")
	}
	if err := validateSelectedHostPath(p.HostPath, p.RootPath); err != nil {
		return err
	}
	oldMembers, err := skillMembership(p.Installed)
	if err != nil {
		return err
	}
	newMembers, err := skillMembership(p.Desired)
	if err != nil {
		return err
	}
	byPath := make(map[string]SkillMemberEffect, len(p.Effects))
	aliases := make(map[string]bool, len(p.Effects))
	var beforeBytes, afterBytes int64
	previous := ""
	for _, e := range p.Effects {
		if e.Path == "." {
			if e.Before.Kind != SkillAbsent || e.After.Kind != SkillDirectory {
				return fmt.Errorf("invalid skill root effect")
			}
		} else if err := ValidateSkillMemberPath(e.Path); err != nil {
			return err
		}
		if (e.Before.Kind != SkillAbsent && oldMembers[e.Path] != e.Before.Kind) ||
			(e.After.Kind != SkillAbsent && newMembers[e.Path] != e.After.Kind) {
			return fmt.Errorf("skill member effect at %q exceeds recorded membership", e.Path)
		}
		alias := SkillMemberAliasKey(e.Path)
		if e.Path <= previous || aliases[alias] || e.Before.Equal(e.After) {
			return fmt.Errorf("duplicate, unordered or unchanged skill member %q", e.Path)
		}
		previous, aliases[alias], byPath[e.Path] = e.Path, true, e
		if err := e.Before.validate(); err != nil {
			return err
		}
		if err := e.After.validate(); err != nil {
			return err
		}
		if e.Before.Kind == SkillDirectory && e.After.Kind == SkillDirectory {
			return fmt.Errorf("cannot replace a retained skill directory")
		}
		if e.Before.Size > recovery.MaximumRecoveryBackupFileBytes {
			return fmt.Errorf("displaced skill member exceeds %d bytes", recovery.MaximumRecoveryBackupFileBytes)
		}
		beforeBytes += e.Before.Size
		afterBytes += e.After.Size
		if beforeBytes > artifact.MaximumInstalledTreeBytes || afterBytes > artifact.MaximumInstalledTreeBytes {
			return fmt.Errorf("skill member images exceed the artifact tree byte bound")
		}
	}
	for _, e := range p.Effects {
		if e.Path == "." {
			continue
		}
		for parent := path.Dir(e.Path); ; parent = path.Dir(parent) {
			if change, ok := byPath[parent]; ok {
				if (change.Before.Kind != SkillDirectory && e.Before.Kind != SkillAbsent) || (change.After.Kind != SkillDirectory && e.After.Kind != SkillAbsent) {
					return fmt.Errorf("invalid skill member effect below %q", parent)
				}
			}
			if parent == "." {
				break
			}
		}
	}
	return nil
}

func validateSelectedHostPath(host, root string) error {
	rel, err := filepath.Rel(root, host)
	if err != nil || !filepath.IsAbs(host) || filepath.Clean(host) != host || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("selected destination is not below its recorded root")
	}
	return nil
}

func skillMembership(entries []string) (map[string]SkillMemberKind, error) {
	members, err := artifact.NewTreeMembers(entries)
	if err != nil {
		return nil, err
	}
	if !members.Known() {
		return nil, fmt.Errorf("skill journal requires known membership")
	}
	out := map[string]SkillMemberKind{".": SkillDirectory}
	aliases := make(map[string]bool)
	for _, item := range members.Entries() {
		name, dir := strings.CutSuffix(item, "/")
		if err := ValidateSkillMemberPath(name); err != nil {
			return nil, err
		}
		key := SkillMemberAliasKey(name)
		if aliases[key] {
			return nil, fmt.Errorf("skill journal membership contains a path alias")
		}
		aliases[key] = true
		kind := SkillFile
		if dir {
			kind = SkillDirectory
		}
		out[name] = kind
	}
	return out, nil
}
