package skillcompat

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/supply/compat/skill/documentlimit"
)

// ReadSkillDocument reads one caller-identified skill compatibility document
// without parsing or truncating it.
func ReadSkillDocument(
	ctx context.Context,
	view access.View,
	relativePath string,
) (access.FileContent, error) {
	if relativePath != "SKILL.md" && relativePath != "skill.md" {
		return access.FileContent{}, fmt.Errorf(
			"skill document path must be SKILL.md or skill.md",
		)
	}
	content, err := view.ReadFile(ctx, relativePath, documentlimit.MaximumBytes)
	if err != nil {
		var limitErr *access.LimitError
		if errors.As(err, &limitErr) {
			if sizeErr := documentlimit.CheckSize(limitErr.Observed()); sizeErr != nil {
				return access.FileContent{}, sizeErr
			}
		}
		return access.FileContent{}, err
	}
	return content, nil
}
