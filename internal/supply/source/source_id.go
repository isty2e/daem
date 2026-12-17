package source

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/isty2e/daem/internal/supply/artifact"
)

// FromID reconstructs the declared request, never a retrieval address inferred
// from a resolved revision. Accept only the spelling produced by SourceIDFor.
func FromID(id artifact.SourceID) (Source, error) {
	if err := id.Validate(); err != nil {
		return Source{}, err
	}
	kind, value, _ := strings.Cut(string(id), ":")
	var spec Source
	var err error
	switch SourceKind(kind) {
	case SourceKindLocal:
		if n := strings.LastIndex(value, "?mode="); n >= 0 {
			spec, err = NewLocalSource(filepath.FromSlash(value[:n]), LocalSourceMode(value[n+len("?mode="):]))
		}
	case SourceKindGit:
		fields, parseErr := url.ParseQuery(value)
		if parseErr != nil {
			return Source{}, fmt.Errorf("invalid Git source identity")
		}
		selector, name, _ := strings.Cut(fields.Get("ref"), ":")
		ref := GitRefSelector{kind: gitRefKind(selector), value: name}
		spec, err = NewGitSource(fields.Get("locator"), fields.Get("path"), ref.String())
	case SourceKindS3:
		uri, query, _ := strings.Cut(value, "?")
		fields, parseErr := url.ParseQuery(query)
		if parseErr != nil {
			return Source{}, fmt.Errorf("invalid S3 source identity")
		}
		spec, err = NewS3Source(uri, fields.Get("version_id"), fields.Get("region"), S3ObjectFormat(fields.Get("format")))
	}
	canonical, encodeErr := SourceIDFor(spec)
	if err != nil || encodeErr != nil || canonical != id {
		return Source{}, fmt.Errorf("invalid or non-canonical source identity")
	}
	return spec, nil
}
