package projection

import (
	"fmt"

	"github.com/isty2e/daem/internal/desired/entity"
)

// MCPReplacementSelection names a server's directly managed configuration entries.
type MCPReplacementSelection struct{ declaration entity.ID }

func SelectMCPBindings(id entity.ID) (MCPReplacementSelection, error) {
	s := MCPReplacementSelection{id}
	return s, s.Validate()
}

func (MCPReplacementSelection) replacementSelection()    {}
func (s MCPReplacementSelection) Declaration() entity.ID { return s.declaration }
func (s MCPReplacementSelection) Validate() error {
	if err := s.declaration.Validate(); err != nil {
		return err
	}
	if s.declaration.Kind() != entity.KindMCPServer {
		return fmt.Errorf("selected declaration is not an MCP server")
	}
	return nil
}
