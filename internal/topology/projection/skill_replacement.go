package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/desired/entity"
)

// SkillReplacementSelection names the locked skill itself, including a generated
// child. It never grants authority to replace a whole directory.
type SkillReplacementSelection struct{ declaration entity.ID }

func (SkillReplacementSelection) replacementSelection()    {}
func (s SkillReplacementSelection) Declaration() entity.ID { return s.declaration }
func (s SkillReplacementSelection) Validate() error {
	if err := s.declaration.Validate(); err != nil {
		return err
	}
	if s.declaration.Kind() != entity.KindSkill {
		return fmt.Errorf("%s is not a skill", s.declaration)
	}
	return nil
}

func SelectSkillMembers(id entity.ID) (SkillReplacementSelection, error) {
	s := SkillReplacementSelection{id}
	if err := s.Validate(); err != nil {
		return SkillReplacementSelection{}, err
	}
	return s, nil
}
