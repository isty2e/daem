package declaration

import (
	"bytes"
	"errors"

	"github.com/isty2e/daem/internal/encoding/toml"
	tomlfields "github.com/isty2e/daem/internal/encoding/toml/fields"
)

// ValidateManifestFields rejects removed keys even in partial authoring reads.
// Metadata must describe exactly the document range; ranges start on a line.
func ValidateManifestFields(content []byte, span DocumentRange, metadata tomlsyntax.Metadata, cause error) error {
	var canonical *tomlfields.NonCanonicalKeyError
	var key tomlsyntax.Key
	switch {
	case metadata.IsDefined("mcp_server", "backend"):
		key = tomlsyntax.Key{"mcp_server", "backend"}
		cause = errors.New("mcp_server.backend is no longer supported; remove the field and run daem lock. Explicit packages remain separate")
	case errors.As(cause, &canonical):
		key = canonical.Key()
	default:
		return cause
	}
	line, column, ok := tomlsyntax.KeyPosition(content[span.Start:span.End], metadata, key)
	if ok {
		line += bytes.Count(content[:span.Start], []byte{'\n'})
	}
	return UnknownManifestKeyError{cause: cause, line: line, column: column}
}
