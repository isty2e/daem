package lock

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/desired/skill"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/source"
)

// InactiveSkill records a selector match with no managed consumer or pinned artifact.
type InactiveSkill struct {
	ID          entity.ID
	Declaration skill.SkillSetDeclarationIdentity
}

func canonicalInactiveSkills(members []InactiveSkill, active map[entity.ID]LockedSubjectContract) ([]InactiveSkill, error) {
	result := slices.Clone(members)
	slices.SortFunc(result, func(a, b InactiveSkill) int { return entity.Compare(a.ID, b.ID) })
	for i, member := range result {
		name, err := skill.ParseName(member.ID.Name())
		if member.ID.Kind() != entity.KindSkill || err != nil || name != member.ID.Name() {
			return nil, fmt.Errorf("invalid inactive skill identity at index %d", i)
		}
		if err := member.Declaration.Validate(); err != nil {
			return nil, fmt.Errorf("inactive skill %q: %w", name, err)
		}
		if i > 0 && member.ID == result[i-1].ID {
			return nil, fmt.Errorf("duplicate inactive skill %q", name)
		}
		if _, exists := active[member.ID]; exists {
			return nil, fmt.Errorf("inactive skill %q also has locked subjects", name)
		}
	}
	return result, nil
}

// InactiveSkills returns selector matches that do not supply an installation.
func (section LockedSection) InactiveSkills() []InactiveSkill {
	return slices.Clone(section.inactiveSkills)
}

// ExpandSkills qualifies selector membership independently of other families
// and checks the generated recipes against the current direct declarations.
func (section LockedSection) ExpandSkills(env desired.Environment) (desired.Environment, error) {
	children, err := section.SkillSetChildren(env.Skills(), env.SkillSets(), env.Unmanaged())
	if err != nil {
		return desired.Environment{}, err
	}
	return env.WithGeneratedSkills(children)
}

// SkillSetChildren reconstructs all selector-backed recipes without listing a source.
// Membership alone is sufficient only while every consumer is excluded.
func (section LockedSection) SkillSetChildren(
	explicitSkills []skill.Skill,
	skillSets []skill.SkillSet,
	unmanaged desired.UnmanagedSet,
) ([]skill.Skill, error) {
	explicitIDs := make(map[entity.ID]struct{}, len(explicitSkills))
	for _, explicitSkill := range explicitSkills {
		explicitIDs[explicitSkill.ID()] = struct{}{}
	}

	listings := make(map[skill.SkillSetDeclarationIdentity]SkillListing)
	for _, listing := range section.SkillListings() {
		listings[listing.Declaration] = listing
	}
	setByIdentity := make(map[skill.SkillSetDeclarationIdentity]int, len(skillSets))
	for index, set := range skillSets {
		identity, err := set.DeclarationIdentity()
		if err != nil {
			return nil, fmt.Errorf("skill_group[%d] declaration identity: %w", index, err)
		}
		if previous, exists := setByIdentity[identity]; exists {
			return nil, fmt.Errorf("skill_group[%d] duplicates declaration identity of skill_group[%d]", index, previous)
		}
		if section.discovery != nil {
			root, err := source.SourceIDFor(set.Source())
			if err != nil || listings[identity].SourceID != root {
				return nil, fmt.Errorf("skill_group[%d]: missing or stale listing; run daem lock", index)
			}
		}
		setByIdentity[identity] = index
	}

	children := make([]skill.Skill, 0)
	matchedBySet := make([]int, len(skillSets))
	add := func(id entity.ID, declaration skill.SkillSetDeclarationIdentity, pin *artifact.ExactIdentity) error {
		if _, explicit := explicitIDs[id]; explicit {
			return fmt.Errorf(
				"locked skill %q is selector-backed but current manifest also declares it directly; run daem lock after narrowing one declaration",
				id.Name(),
			)
		}
		setIndex, current := setByIdentity[declaration]
		if !current {
			return fmt.Errorf("locked skill %q belongs to a stale skill_group declaration; run daem lock", id.Name())
		}
		set := skillSets[setIndex]
		var childSource source.Source
		var err error
		if listing, ok := listings[declaration]; ok {
			childSource, err = set.Source().ResolvedChild(id.Name(), listing.Revision)
		} else if pin == nil {
			childSource, err = set.Source().Child(id.Name())
		} else {
			childSource, err = lockedSkillSetChildSource(set.Source(), id.Name(), *pin)
		}
		if err != nil {
			return fmt.Errorf("skill_group[%d].include: %w", setIndex, err)
		}
		child, err := set.Child(id.Name(), childSource)
		if err != nil {
			return fmt.Errorf("skill_group[%d].include: %w", setIndex, err)
		}
		if pin == nil {
			_, managed, err := unmanaged.ManagedSkill(child)
			if err != nil {
				return err
			}
			if managed {
				return fmt.Errorf("locked skill %q is inactive but now has a managed target; run daem lock", id.Name())
			}
		}
		children = append(children, child)
		matchedBySet[setIndex]++
		return nil
	}

	for _, contract := range section.subjects {
		correlation, correlated := contract.SkillSetMemberCorrelation()
		if !correlated {
			continue
		}
		identity, ok := contract.ExactSupply()
		if !ok {
			return nil, fmt.Errorf("locked skill %q is missing exact Supply identity", contract.EntityID().Name())
		}
		if err := add(contract.EntityID(), correlation.DeclarationIdentity(), &identity); err != nil {
			return nil, err
		}
	}
	for _, member := range section.inactiveSkills {
		if err := add(member.ID, member.Declaration, nil); err != nil {
			return nil, err
		}
	}
	if len(section.inactiveSkills) > 0 {
		slices.SortFunc(children, func(a, b skill.Skill) int { return entity.Compare(a.ID(), b.ID()) })
	}

	for setIndex, count := range matchedBySet {
		if count == 0 {
			return nil, fmt.Errorf("skill_group[%d]: no locked members match the current declaration; run daem lock", setIndex)
		}
	}
	return children, nil
}

func lockedSkillSetChildSource(
	root source.Source,
	name string,
	identity artifact.ExactIdentity,
) (source.Source, error) {
	resolvedRef := artifact.ResolvedRef("")
	if root.Kind() == source.SourceKindGit {
		resolvedRef = identity.ResolvedRef()
	}
	child, err := root.ResolvedChild(name, resolvedRef)
	if err != nil {
		return source.Source{}, err
	}
	sourceID, err := source.SourceIDFor(child)
	if err != nil {
		return source.Source{}, err
	}
	if sourceID != identity.SourceID() {
		return source.Source{}, fmt.Errorf("locked skill %q source identity does not belong to its skill_group root", name)
	}
	return child, nil
}
