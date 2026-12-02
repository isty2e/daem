package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/desired/entity"
)

// HookReplacementSelection selects a configuration handler, not its assets.
type HookReplacementSelection struct{ declaration entity.ID }

func SelectHookHandlers(id entity.ID) (HookReplacementSelection, error) {
	s := HookReplacementSelection{id}
	return s, s.Validate()
}

func (HookReplacementSelection) replacementSelection()    {}
func (s HookReplacementSelection) Declaration() entity.ID { return s.declaration }

func (s HookReplacementSelection) Validate() error {
	if err := s.declaration.Validate(); err != nil {
		return err
	}
	if s.declaration.Kind() != entity.KindHook {
		return fmt.Errorf("selected declaration is not a Hook handler")
	}
	return nil
}
