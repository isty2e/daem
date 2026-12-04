package repair

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"

	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	skillcompat "github.com/isty2e/daem/internal/supply/compat/skill"
	"github.com/isty2e/daem/internal/supply/compat/skill/documentlimit"
	skillrecipe "github.com/isty2e/daem/internal/supply/compat/skill/recipe"
)

func applyOperation(
	ctx context.Context,
	root string,
	operation skillrecipe.Operation,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := operation.Validate(); err != nil {
		return err
	}
	if body, ok := operation.Rename(); ok {
		return applyRename(ctx, root, body)
	}
	if body, ok := operation.ReplaceBytes(); ok {
		return applyReplaceBytes(ctx, root, body)
	}
	if body, ok := operation.SetFrontmatterString(); ok {
		return applySetFrontmatterString(ctx, root, body)
	}
	return fmt.Errorf("unknown repair operation kind %q", operation.Kind())
}

func applyRename(ctx context.Context, root string, operation skillrecipe.RenameOperation) error {
	state, err := skillDocumentState(ctx, root, operation.From())
	if err != nil {
		return err
	}
	if state.Hash != operation.FileHash() {
		return fmt.Errorf("%s hash %q does not match expected %q", operation.From(), state.Hash, operation.FileHash())
	}
	if state.Mode != operation.Mode() {
		return fmt.Errorf("%s mode %#o does not match expected %#o", operation.From(), state.Mode, operation.Mode())
	}
	toPath, err := artifactPath(root, operation.To())
	if err != nil {
		return err
	}
	fromPath, err := artifactPath(root, operation.From())
	if err != nil {
		return err
	}
	fromInfo, err := os.Lstat(fromPath)
	if err != nil {
		return fmt.Errorf("stat %s: %w", operation.From(), err)
	}
	if toInfo, err := os.Lstat(toPath); err == nil {
		if !os.SameFile(fromInfo, toInfo) {
			return fmt.Errorf("%s already exists", operation.To())
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect %s: %w", operation.To(), err)
	}
	if err := os.Rename(fromPath, toPath); err != nil {
		return fmt.Errorf("rename %s to %s: %w", operation.From(), operation.To(), err)
	}
	return verifyRenamePostcondition(ctx, root, operation)
}

func verifyRenamePostcondition(
	ctx context.Context,
	root string,
	operation skillrecipe.RenameOperation,
) error {
	view, err := access.OpenView(root)
	if err != nil {
		return fmt.Errorf("inspect renamed artifact: %w", err)
	}
	fromKind, fromPresent, err := exactDirectoryEntry(ctx, view, operation.From())
	if err != nil {
		return err
	}
	if fromPresent {
		return fmt.Errorf("rename source %s remains as exact %s entry", operation.From(), fromKind)
	}
	toKind, toPresent, err := exactDirectoryEntry(ctx, view, operation.To())
	if err != nil {
		return err
	}
	if !toPresent || toKind != access.EntryKindFile {
		return fmt.Errorf("rename destination %s is not an exact regular-file entry", operation.To())
	}
	state, err := skillDocumentState(ctx, root, operation.To())
	if err != nil {
		return err
	}
	if state.Hash != operation.FileHash() || state.Mode != operation.Mode() {
		return fmt.Errorf("rename destination %s does not preserve source bytes and mode", operation.To())
	}
	return nil
}

func exactDirectoryEntry(
	ctx context.Context,
	view access.View,
	relativePath string,
) (access.EntryKind, bool, error) {
	directory := path.Dir(relativePath)
	name := path.Base(relativePath)
	entries, err := view.ReadDirectory(ctx, directory)
	if err != nil {
		return "", false, fmt.Errorf("inspect repair directory %s: %w", directory, err)
	}
	for _, entry := range entries {
		if entry.Name() == name {
			return entry.Kind(), true, nil
		}
	}
	return "", false, nil
}

func applyReplaceBytes(ctx context.Context, root string, operation skillrecipe.ReplaceBytesOperation) error {
	oldBytes, newBytes := operation.Old(), operation.New()
	content, err := applyBytesPrecondition(
		ctx,
		root,
		operation.Path(),
		operation.Offset(),
		oldBytes,
		operation.InputHash(),
	)
	if err != nil {
		return err
	}
	if err := checkSkillDocumentReplacementSize(
		len(content),
		len(oldBytes),
		len(newBytes),
	); err != nil {
		return err
	}
	repaired := replaceAt(content, operation.Offset(), oldBytes, newBytes)
	if err := documentlimit.CheckSize(int64(len(repaired))); err != nil {
		return err
	}
	if outputHash := artifact.HashFileContent(repaired); outputHash != operation.OutputHash() {
		return fmt.Errorf("%s output hash %q does not match expected %q", operation.Path(), outputHash, operation.OutputHash())
	}
	path, err := artifactPath(root, operation.Path())
	if err != nil {
		return err
	}
	return writeExistingFile(path, repaired)
}

func applySetFrontmatterString(
	ctx context.Context,
	root string,
	operation skillrecipe.SetFrontmatterStringOperation,
) error {
	oldBytes, newBytes := operation.Old(), operation.New()
	content, err := applyBytesPrecondition(
		ctx,
		root,
		operation.Path(),
		operation.Offset(),
		oldBytes,
		operation.InputHash(),
	)
	if err != nil {
		return err
	}
	frontmatter, err := skillcompat.ParseSkillFrontmatter(content)
	if err != nil {
		return err
	}
	if err := validateFrontmatterStringPrecondition(frontmatter, operation); err != nil {
		return err
	}
	if err := checkSkillDocumentReplacementSize(
		len(content),
		len(oldBytes),
		len(newBytes),
	); err != nil {
		return err
	}
	repaired := replaceAt(content, operation.Offset(), oldBytes, newBytes)
	if err := documentlimit.CheckSize(int64(len(repaired))); err != nil {
		return err
	}
	if outputHash := artifact.HashFileContent(repaired); outputHash != operation.OutputHash() {
		return fmt.Errorf("%s output hash %q does not match expected %q", operation.Path(), outputHash, operation.OutputHash())
	}
	repairedFrontmatter, err := skillcompat.ParseSkillFrontmatter(repaired)
	if err != nil {
		return err
	}
	if err := validateFrontmatterStringPostcondition(repairedFrontmatter, operation); err != nil {
		return err
	}
	path, err := artifactPath(root, operation.Path())
	if err != nil {
		return err
	}
	if err := writeExistingFile(path, repaired); err != nil {
		return err
	}

	return nil
}

func validateFrontmatterStringPrecondition(
	frontmatter skillcompat.SkillFrontmatter,
	operation skillrecipe.SetFrontmatterStringOperation,
) error {
	_, fieldPresent := frontmatter.Fields[operation.Field()]
	expected, hasOldValue := operation.OldValue()
	if !hasOldValue {
		if fieldPresent {
			return fmt.Errorf(
				"SKILL.md frontmatter field %q is present but repair expects it absent",
				operation.Field(),
			)
		}
		return nil
	}
	if !fieldPresent {
		return fmt.Errorf("SKILL.md frontmatter field %q is absent", operation.Field())
	}
	actual, isString := frontmatter.StringField(operation.Field())
	if !isString {
		return fmt.Errorf("SKILL.md frontmatter field %q is not a string", operation.Field())
	}
	if actual != expected {
		return fmt.Errorf(
			"SKILL.md frontmatter field %q value %q does not match expected %q",
			operation.Field(),
			actual,
			expected,
		)
	}
	return nil
}

func validateFrontmatterStringPostcondition(
	frontmatter skillcompat.SkillFrontmatter,
	operation skillrecipe.SetFrontmatterStringOperation,
) error {
	actual, isString := frontmatter.StringField(operation.Field())
	if !isString {
		return fmt.Errorf("SKILL.md frontmatter field %q is not a string after repair", operation.Field())
	}
	if actual != operation.NewValue() {
		return fmt.Errorf(
			"SKILL.md frontmatter field %q value %q does not match expected %q after repair",
			operation.Field(),
			actual,
			operation.NewValue(),
		)
	}
	return nil
}

func applyBytesPrecondition(
	ctx context.Context,
	root string,
	path string,
	offset int,
	oldBytes []byte,
	inputHash artifact.ContentHash,
) ([]byte, error) {
	state, err := skillDocumentState(ctx, root, path)
	if err != nil {
		return nil, err
	}
	if state.Hash != inputHash {
		return nil, fmt.Errorf("%s hash %q does not match expected %q", path, state.Hash, inputHash)
	}
	if offset < 0 || offset > len(state.Content) || len(oldBytes) > len(state.Content)-offset {
		return nil, fmt.Errorf("%s byte range is outside the file", path)
	}
	if !bytes.Equal(state.Content[offset:offset+len(oldBytes)], oldBytes) {
		return nil, fmt.Errorf("%s bytes at offset %d do not match repair precondition", path, offset)
	}
	return state.Content, nil
}
