package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/desired/entity"
)

// ReplacementSelection distinguishes a key command (including all declared
// keys) from explicit replacement of the owned file itself.
type ReplacementSelection interface {
	Declaration() entity.ID
	Validate() error
	replacementSelection()
}

func (AgentConfigKeySelection) replacementSelection()  {}
func (FileReplacementSelection) replacementSelection() {}

// FileReplacementSelection names a declaration whose locked placements may be
// individual owned files. It does not qualify any destination or authorize I/O.
type FileReplacementSelection struct{ declaration entity.ID }

func SelectOwnedFiles(id entity.ID) (FileReplacementSelection, error) {
	s := FileReplacementSelection{id}
	if err := s.Validate(); err != nil {
		return FileReplacementSelection{}, err
	}
	return s, nil
}

func (s FileReplacementSelection) Declaration() entity.ID { return s.declaration }

func (s FileReplacementSelection) Validate() error {
	if err := s.declaration.Validate(); err != nil {
		return err
	}
	switch s.declaration.Kind() {
	case entity.KindInstructions, entity.KindHookAsset, entity.KindAgentConfig:
		return nil
	default:
		return fmt.Errorf("%s is not a whole-file replacement", s.declaration)
	}
}
