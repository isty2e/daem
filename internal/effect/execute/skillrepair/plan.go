// Package skillrepair qualifies and changes only the shipped members of a
// selected copied skill. The caller owns selection, consent and the journal fence.
package skillrepair

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/isty2e/daem/internal/effect/execute/mutationnamespace"
	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
)

type Options struct {
	Namespace   mutationnamespace.Namespace
	Destination mutationnamespace.Destination
	Installed   artifact.TreeMembers
	Source      access.View
	Desired     artifact.ExactIdentity
	Filesystem  mutationfs.RootedReader
}

type Plan struct {
	options     Options
	placement   record.SkillPlacement
	membership  artifact.TreeMembers
	fingerprint string
	qualified   map[string]mutationfs.EntryIdentity
}

func (p Plan) Fingerprint() string              { return p.fingerprint }
func (p Plan) Membership() artifact.TreeMembers { return p.membership }

func (p Plan) Placement() record.SkillPlacement {
	out := p.placement
	out.Installed = slices.Clone(out.Installed)
	out.Desired = slices.Clone(out.Desired)
	out.Effects = slices.Clone(out.Effects)
	for i := range out.Effects {
		out.Effects[i].Before.Content = slices.Clone(out.Effects[i].Before.Content)
		out.Effects[i].After.Content = slices.Clone(out.Effects[i].After.Content)
	}
	return out
}

func Prepare(ctx context.Context, options Options) (Plan, error) {
	if ctx == nil || options.Filesystem == nil || !options.Destination.IsRooted() {
		return Plan{}, fmt.Errorf("skill repair requires rooted placement observation")
	}
	if !options.Installed.Known() {
		return Plan{}, fmt.Errorf("installed skill membership is unavailable")
	}
	desired, err := readSource(ctx, options.Source, options.Desired)
	if err != nil {
		return Plan{}, err
	}
	installed := map[string]record.SkillMemberKind{".": record.SkillDirectory}
	for _, raw := range options.Installed.Entries() {
		name, directory := strings.CutSuffix(raw, "/")
		if err := record.ValidateSkillMemberPath(name); err != nil {
			return Plan{}, err
		}
		kind := record.SkillFile
		if directory {
			kind = record.SkillDirectory
		}
		installed[name] = kind
	}
	aliases := make(map[string]string, len(installed)+len(desired))
	for name := range installed {
		aliases[record.SkillMemberAliasKey(name)] = name
	}
	for name := range installed {
		if aliases[record.SkillMemberAliasKey(name)] != name {
			return Plan{}, fmt.Errorf("unsafe installed skill alias at %q", name)
		}
	}
	for name := range desired {
		key := record.SkillMemberAliasKey(name)
		if previous, ok := aliases[key]; ok && previous != name {
			return Plan{}, fmt.Errorf("unsafe desired skill alias at %q", name)
		}
		aliases[key] = name
	}
	names := make([]string, 0, len(aliases))
	for _, name := range aliases {
		names = append(names, name)
	}
	slices.Sort(names)
	// The root sorts first even if a child starts with punctuation.
	if i, _ := slices.BinarySearch(names, "."); i > 0 {
		copy(names[1:i+1], names[:i])
		names[0] = "."
	}
	b := binding{options.Namespace, options.Destination, options.Filesystem}
	entries := make(map[string]observed, len(names))
	listings := make(map[string]listing)
	remainingEntries := artifact.MaximumInstalledTreeEntries
	remainingBytes := artifact.MaximumInstalledTreeBytes
	remainingBackup := record.SkillMemberBytes
	unchanged := make(map[string]bool)
	for _, name := range names {
		var p listing
		if name != "." {
			parent := path.Dir(name)
			parentState := entries[parent]
			if parentState.state.Kind != record.SkillDirectory {
				entries[name] = observed{state: absent}
				continue
			}
			p, err = loadListing(ctx, b, parent, parentState, listings, &remainingEntries)
			if err != nil {
				return Plan{}, err
			}
		}
		o, err := b.observe(ctx, name, p, 0, false)
		if err != nil {
			return Plan{}, fmt.Errorf("observe skill member %q: %w", name, err)
		}
		if o.state.Kind != record.SkillAbsent && installed[name] == "" {
			return Plan{}, fmt.Errorf("unmanaged entry occupies newly shipped skill member %q", name)
		}
		if o.state.Kind != record.SkillAbsent && o.state.Kind != installed[name] {
			return Plan{}, fmt.Errorf("installed skill member %q has unexpected type", name)
		}
		if o.state.Kind == record.SkillFile {
			size := p.entries[path.Base(name)].Size()
			if size < 0 || size > remainingBytes {
				return Plan{}, fmt.Errorf("skill member %q exceeds the remaining live file byte budget", name)
			}
			remainingBytes -= size
			want := desired[name]
			if want != nil && want.kind == record.SkillFile {
				digest, err := b.hashFile(ctx, name, size, o)
				if err != nil {
					return Plan{}, fmt.Errorf("hash skill member %q: %w", name, err)
				}
				unchanged[name] = digest == want.digest
			}
			if !unchanged[name] {
				if size > remainingBackup {
					return Plan{}, fmt.Errorf("skill member recovery payload exceeds the journal envelope")
				}
				full, err := b.observe(ctx, name, p, size, true)
				if err != nil {
					return Plan{}, err
				}
				if !o.id.Equal(full.id) {
					return Plan{}, fmt.Errorf("skill member %q changed while capturing its displaced content", name)
				}
				o = full
				remainingBackup -= size
			}
		}
		entries[name] = o
	}
	// Classify removed directories bottom-up before admitting mutation. A
	// container kept for an extra is not a member effect at all.
	kept := make(map[string]bool)
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		before, want := entries[name], desired[name]
		if before.state.Kind != record.SkillDirectory || (want != nil && want.kind == record.SkillDirectory) {
			continue
		}
		dir, err := loadListing(ctx, b, name, before, listings, &remainingEntries)
		if err != nil {
			return Plan{}, err
		}
		for child := range dir.entries {
			member := path.Join(name, child)
			if installed[member] == "" || kept[member] {
				kept[name] = true
				break
			}
		}
		if kept[name] && want != nil {
			return Plan{}, fmt.Errorf("unmanaged entries prevent a kind change at skill member %q", name)
		}
	}
	// The effect budget is for payloads actually displaced or published; an
	// unchanged shipped file never becomes a journal backup.
	var retainedBytes int64
	effects := make([]record.SkillMemberEffect, 0)
	for _, name := range names {
		if kept[name] || unchanged[name] {
			continue
		}
		before, want := entries[name], desired[name]
		after := absent
		if want != nil {
			after = record.SkillMemberState{Kind: want.kind, Mode: want.mode}
			if before.state.Kind == want.kind {
				if want.kind == record.SkillDirectory {
					continue
				}
				after.Mode = before.state.Mode
			}
			if want.kind == record.SkillFile {
				limit := record.SkillMemberBytes - retainedBytes - int64(len(before.state.Content))
				if limit < 0 {
					return Plan{}, fmt.Errorf("skill member recovery payload exceeds %d bytes", record.SkillMemberBytes)
				}
				if limit == 0 {
					limit = 1
				}
				content, err := options.Source.ReadFile(ctx, name, limit)
				if err != nil {
					return Plan{}, err
				}
				after.Content = content.Bytes()
				if sha256.Sum256(after.Content) != want.digest {
					return Plan{}, fmt.Errorf("desired skill member %q changed after source verification", name)
				}
			}
		}
		if before.state.Equal(after) {
			continue
		}
		if before.state.Kind != record.SkillAbsent && before.state.Kind != after.Kind {
			if err := b.qualifyRemoval(ctx, name, before); err != nil {
				return Plan{}, fmt.Errorf("qualify removal at %q: %w", name, err)
			}
		}
		retainedBytes += int64(len(before.state.Content)) + int64(len(after.Content))
		if retainedBytes > record.SkillMemberBytes {
			return Plan{}, fmt.Errorf("skill member recovery payload exceeds %d bytes", record.SkillMemberBytes)
		}
		effects = append(effects, record.SkillMemberEffect{Path: name, Before: before.state, After: after})
	}
	slices.SortFunc(effects, func(a, b record.SkillMemberEffect) int { return strings.Compare(a.Path, b.Path) })
	provenance, err := options.Destination.RootedPath().Root().Provenance()
	if err != nil {
		return Plan{}, err
	}
	membership, err := desired.membership()
	if err != nil {
		return Plan{}, err
	}
	placement := record.SkillPlacement{Scope: options.Destination.Scope(), Destination: options.Destination.Logical().String(), HostPath: options.Destination.HostPath(), RootPath: provenance.PhysicalRoot(), RootObject: provenance.ObjectFingerprint(), RootMount: provenance.MountFingerprint(), Effects: effects, Installed: options.Installed.Entries(), Desired: membership.Entries()}
	memberFingerprint, err := placement.Fingerprint()
	if err != nil {
		return Plan{}, err
	}
	qualified := make(map[string]mutationfs.EntryIdentity)
	for _, effect := range effects {
		for name := effect.Path; ; name = path.Dir(name) {
			if id := entries[name].id; id != nil {
				qualified[name] = id
			}
			if name == "." {
				break
			}
		}
	}
	identity, err := approvalFingerprint(options.Desired, memberFingerprint, qualified)
	if err != nil {
		return Plan{}, err
	}
	return Plan{options: options, placement: placement, membership: membership, fingerprint: identity, qualified: qualified}, nil
}

func approvalFingerprint(source artifact.ExactIdentity, members string, qualified map[string]mutationfs.EntryIdentity) (string, error) {
	facts := make(map[string]string, len(qualified))
	for name, identity := range qualified {
		token, ok := identity.(interface{ ObjectFingerprint() (string, error) })
		if !ok {
			return "", fmt.Errorf("skill placement identity at %q is unavailable", name)
		}
		fingerprint, err := token.ObjectFingerprint()
		if err != nil {
			return "", err
		}
		facts[name] = fingerprint
	}
	data, err := json.Marshal(struct {
		Source  artifact.SourceID
		Ref     artifact.ResolvedRef
		Lock    artifact.ContentHash
		Members string
		Objects map[string]string
	}{source.SourceID(), source.ResolvedRef(), source.ContentHash(), members, facts})
	if err != nil {
		return "", err
	}
	return record.Fingerprint(data), nil
}

func loadListing(ctx context.Context, b binding, name string, before observed, cached map[string]listing, remaining *int) (listing, error) {
	if dir, ok := cached[name]; ok {
		return dir, nil
	}
	dir, err := b.captureListing(ctx, name, before.id, *remaining)
	if err != nil {
		return listing{}, err
	}
	*remaining -= len(dir.entries)
	cached[name] = dir
	return dir, nil
}
