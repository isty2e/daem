package repair

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/isty2e/daem/internal/supply/compat/skill/documentlimit"
	skillrecipe "github.com/isty2e/daem/internal/supply/compat/skill/recipe"

	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	skillcompat "github.com/isty2e/daem/internal/supply/compat/skill"
	"github.com/isty2e/daem/internal/target"
	"gopkg.in/yaml.v3"
)

var safeUnquotedFrontmatterString = regexp.MustCompile(`^[A-Za-z0-9._ -]+$`)

func planAndApplyFrontmatterDelimiter(
	ctx context.Context,
	root string,
	draft *repairDraft,
) error {
	state, err := skillDocumentState(ctx, root, "SKILL.md")
	if err != nil {
		if errors.Is(err, documentlimit.ErrTooLarge) {
			return err
		}
		draft.addManual(fmt.Sprintf("read SKILL.md: %v", err))
		return newManualError(*draft)
	}

	firstLineEnd := bytes.IndexByte(state.Content, '\n')
	if firstLineEnd < 0 {
		return nil
	}
	lineWithEnding := state.Content[:firstLineEnd+1]
	lineText := bytes.TrimSuffix(lineWithEnding, []byte("\n"))
	lineEnding := []byte("\n")
	if before, ok := bytes.CutSuffix(lineText, []byte("\r")); ok {
		lineText = before
		lineEnding = []byte("\r\n")
	}

	checkLine := bytes.TrimPrefix(lineText, []byte{0xef, 0xbb, 0xbf})
	if !bytes.Equal(bytes.TrimSpace(checkLine), []byte("---")) {
		return nil
	}
	if bytes.Equal(lineText, []byte("---")) {
		return nil
	}

	newLine := append([]byte{}, []byte("---")...)
	newLine = append(newLine, lineEnding...)
	operation, err := newReplaceBytesOperation(0, lineWithEnding, newLine, state.Content)
	if err != nil {
		return fmt.Errorf("construct SKILL.md delimiter repair: %w", err)
	}
	if err := applyOperation(ctx, root, operation); err != nil {
		return fmt.Errorf("apply SKILL.md delimiter repair: %w", err)
	}
	draft.operations = append(draft.operations, operation)
	return nil
}

func planAndApplyName(
	ctx context.Context,
	root string,
	sourceID artifact.SourceID,
	installName string,
	before skillcompat.SkillFrontmatter,
	required, additional []target.Target,
	draft *repairDraft,
) error {
	needsName := func(consumer target.Target) bool {
		return needsNameRepair(skillcompat.FrontmatterDiagnostics(sourceID, installName, consumer, before))
	}
	mandatory := slices.ContainsFunc(required, needsName)
	var requesters []target.Target
	if !mandatory {
		for _, consumer := range additional {
			if needsName(consumer) {
				requesters = append(requesters, consumer)
			}
		}
		if len(requesters) == 0 {
			return nil
		}
	}

	state, err := skillDocumentState(ctx, root, "SKILL.md")
	if err != nil {
		return err
	}
	operation, output, err := planNameEdit(state.Content, before, installName)
	if err != nil {
		manual, ok := err.(ManualError)
		if !mandatory && (ok || errors.Is(err, documentlimit.ErrTooLarge)) {
			return nil
		}
		if ok {
			manual.actions = draft.actions()
			return manual
		}
		return fmt.Errorf("construct SKILL.md name repair: %w", err)
	}

	// Every name repair sets the install name. An optional request only
	// counts if that same profile accepts the edited document.
	if !mandatory {
		after, err := skillcompat.ParseSkillFrontmatter(output)
		if err != nil || after.Name != installName {
			return nil
		}
		acceptsEdit := func(consumer target.Target) bool {
			diagnostics := skillcompat.FrontmatterDiagnostics(sourceID, installName, consumer, after)
			return !slices.ContainsFunc(diagnostics, skillcompat.Diagnostic.Blocking)
		}
		if !slices.ContainsFunc(requesters, acceptsEdit) {
			return nil
		}
	}

	if err := applyOperation(ctx, root, operation); err != nil {
		return fmt.Errorf("apply SKILL.md name repair: %w", err)
	}
	draft.operations = append(draft.operations, operation)
	return nil
}

func planNameEdit(
	content []byte,
	before skillcompat.SkillFrontmatter,
	installName string,
) (skillrecipe.Operation, []byte, error) {
	manual := func(reason string) (skillrecipe.Operation, []byte, error) {
		return skillrecipe.Operation{}, nil, ManualError{reasons: []string{reason}}
	}

	lines := splitLines(content)
	if len(lines) == 0 || !isOpeningDelimiter(lines[0].Text) {
		return manual("SKILL.md frontmatter opening delimiter must be exact before setting name")
	}

	closingIndex := -1
	for index := 1; index < len(lines); index++ {
		if isDelimiter(lines[index].Text) {
			closingIndex = index
			break
		}
	}
	if closingIndex < 0 {
		return manual("SKILL.md frontmatter closing delimiter is required before setting name")
	}

	replacement := []byte("name: " + yamlStringScalar(installName))
	oldValue, present := before.StringField("name")
	if !present {
		offset := len(lines[0].Text) + len(lines[0].Ending)
		return newSetFrontmatterStringOperation("name", nil, installName, offset, nil, append(replacement, lineEnding(lines)...), content)
	}
	for _, line := range lines[1:closingIndex] {
		if !bytes.HasPrefix(line.Text, []byte("name:")) {
			continue
		}
		if !isSimpleScalarLine(line.Text, "name") {
			break
		}
		return newSetFrontmatterStringOperation("name", &oldValue, installName, line.Offset, line.Text, replacement, content)
	}
	return manual(`SKILL.md frontmatter field "name" uses a complex YAML form; edit it manually`)
}

func newReplaceBytesOperation(
	offset int,
	oldBytes []byte,
	newBytes []byte,
	input []byte,
) (skillrecipe.Operation, error) {
	if offset < 0 || offset > len(input) || len(oldBytes) > len(input)-offset {
		return skillrecipe.Operation{}, fmt.Errorf("repair byte range is outside SKILL.md")
	}
	if err := checkSkillDocumentReplacementSize(len(input), len(oldBytes), len(newBytes)); err != nil {
		return skillrecipe.Operation{}, err
	}
	output := replaceAt(input, offset, oldBytes, newBytes)
	if err := documentlimit.CheckSize(int64(len(output))); err != nil {
		return skillrecipe.Operation{}, err
	}
	return skillrecipe.NewReplaceBytesOperation(
		"SKILL.md",
		offset,
		oldBytes,
		newBytes,
		artifact.HashFileContent(input),
		artifact.HashFileContent(output),
	)
}

func newSetFrontmatterStringOperation(
	field string,
	oldValue *string,
	newValue string,
	offset int,
	oldBytes []byte,
	newBytes []byte,
	input []byte,
) (skillrecipe.Operation, []byte, error) {
	if offset < 0 || offset > len(input) || len(oldBytes) > len(input)-offset {
		return skillrecipe.Operation{}, nil, fmt.Errorf("repair byte range is outside SKILL.md")
	}
	if err := checkSkillDocumentReplacementSize(len(input), len(oldBytes), len(newBytes)); err != nil {
		return skillrecipe.Operation{}, nil, err
	}
	output := replaceAt(input, offset, oldBytes, newBytes)
	if err := documentlimit.CheckSize(int64(len(output))); err != nil {
		return skillrecipe.Operation{}, nil, err
	}
	operation, err := skillrecipe.NewSetFrontmatterStringOperation(
		"SKILL.md",
		field,
		oldValue,
		newValue,
		offset,
		oldBytes,
		newBytes,
		artifact.HashFileContent(input),
		artifact.HashFileContent(output),
	)
	return operation, output, err
}

func loadFrontmatter(
	ctx context.Context,
	root string,
	sourceID artifact.SourceID,
) (skillcompat.SkillFrontmatter, error) {
	view, err := access.OpenView(root)
	if err != nil {
		return skillcompat.SkillFrontmatter{}, err
	}
	return skillcompat.LoadSkillFrontmatter(ctx, view, sourceID)
}

type line struct {
	Text   []byte
	Ending []byte
	Offset int
}

func splitLines(content []byte) []line {
	lines := make([]line, 0)
	offset := 0
	for len(content) != 0 {
		lineEnd := bytes.IndexByte(content, '\n')
		if lineEnd < 0 {
			lines = append(lines, line{Text: append([]byte{}, content...), Offset: offset})
			break
		}
		text := append([]byte{}, content[:lineEnd]...)
		ending := []byte("\n")
		if before, ok := bytes.CutSuffix(text, []byte("\r")); ok {
			text = before
			ending = []byte("\r\n")
		}
		lines = append(lines, line{Text: text, Ending: ending, Offset: offset})
		offset += lineEnd + 1
		content = content[lineEnd+1:]
	}
	return lines
}

func lineEnding(lines []line) []byte {
	for _, line := range lines {
		if len(line.Ending) != 0 {
			return append([]byte{}, line.Ending...)
		}
	}
	return []byte("\n")
}

func isOpeningDelimiter(line []byte) bool {
	return isDelimiter(bytes.TrimPrefix(line, []byte{0xef, 0xbb, 0xbf}))
}

func isDelimiter(line []byte) bool {
	return bytes.Equal(bytes.TrimRight(line, " \t"), []byte("---"))
}

func isSimpleScalarLine(line []byte, field string) bool {
	afterField := strings.TrimSpace(string(line[len(field)+1:]))
	if afterField == "" {
		return false
	}
	if strings.HasPrefix(afterField, "|") || strings.HasPrefix(afterField, ">") {
		return false
	}
	return true
}

func yamlStringScalar(value string) string {
	if safeUnquotedFrontmatterString.MatchString(value) &&
		!strings.Contains(value, " #") &&
		plainYAMLStringPreservesValue(value) {
		return value
	}
	return strconv.Quote(value)
}

func plainYAMLStringPreservesValue(value string) bool {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(value), &document); err != nil ||
		document.Kind != yaml.DocumentNode ||
		len(document.Content) != 1 {
		return false
	}
	scalar := document.Content[0]
	return scalar.Kind == yaml.ScalarNode && scalar.Tag == "!!str" && scalar.Value == value
}
