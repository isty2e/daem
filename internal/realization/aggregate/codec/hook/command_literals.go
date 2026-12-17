package hookcodec

import (
	"path"
	"regexp"
	"strings"
	"unicode"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/pattern"
	"mvdan.cc/sh/v3/syntax"
)

type hookOperandReader struct {
	paths, opaque []string
	source        string
	scripts       []string
	inlineScripts map[*syntax.Word]struct{}
}

// The command remains host-owned; no shell or expansion runs here.
func hookCommandOperands(command string) (paths, opaque []string) {
	parser := syntax.NewParser()
	reader := hookOperandReader{scripts: []string{command}, inlineScripts: make(map[*syntax.Word]struct{})}
	for len(reader.scripts) != 0 {
		last := len(reader.scripts) - 1
		reader.source = reader.scripts[last]
		reader.scripts = reader.scripts[:last]
		var parsed uint
		for statement, err := range parser.StmtsSeq(strings.NewReader(reader.source)) {
			if err != nil {
				reader.candidate(reader.source[parsed:])
				break
			}
			syntax.Walk(statement, reader.visit)
			parsed = statement.End().Offset()
		}
	}
	return reader.paths, reader.opaque
}

func (reader *hookOperandReader) visit(node syntax.Node) bool {
	switch node := node.(type) {
	case *syntax.CallExpr:
		if operand := shellScriptOperand(node.Args); operand != nil {
			if script := literalHookWord(operand); script != "" {
				reader.inlineScripts[operand] = struct{}{}
				reader.scripts = append(reader.scripts, script)
			}
		}
	case *syntax.Assign:
		// The parser separates leading assignments. Keep the first '=' so
		// that a second assignment or an option in the value isn't stripped.
		if node.Name != nil && node.Value != nil && node.Index == nil {
			reader.word(node.Value, node.Name.Value+"=")
			return false
		}
	case *syntax.Word:
		if _, inline := reader.inlineScripts[node]; inline {
			delete(reader.inlineScripts, node)
		} else {
			reader.word(node, "")
		}
		return false
	}
	return true
}

func (reader *hookOperandReader) word(word *syntax.Word, prefix string) {
	if value := literalHookWord(word); value != "" {
		value = prefix + value
		if !reader.path(value) {
			reader.embedded(value)
		}
		return
	}
	// Parameter defaults are not separate static operands. Nested commands
	// do have their own operands; don't count them again as opaque text.
	start := word.Pos().Offset()
	syntax.Walk(word, func(node syntax.Node) bool {
		switch node.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst:
			reader.candidate(reader.source[start:node.Pos().Offset()])
			syntax.Walk(node, reader.visit)
			start = node.End().Offset()
			return false
		}
		return true
	})
	reader.candidate(reader.source[start:word.End().Offset()])
}

// This is only a footprint shared by both placements. Readiness compares
// each candidate against the full destination suffix for the given scope.
var hookAssetFootprint = regexp.MustCompile(`/hook-assets/[^/]+/[^/]+/asset`)

func (reader *hookOperandReader) candidate(text string) {
	if hookAssetFootprint.MatchString(text) {
		reader.opaque = append(reader.opaque, text)
	}
}

func (reader *hookOperandReader) path(word string) bool {
	value := absoluteHookOperand(word)
	if value == "" {
		return false
	}
	reader.paths = append(reader.paths, value)
	// A slash after the first suffix also covers another placement in this
	// value. Never split a possible list into confirmed paths.
	if match := hookAssetFootprint.FindStringIndex(value); match != nil &&
		(strings.ContainsAny(value, ",:;") || strings.Contains(value[match[1]:], "/")) {
		reader.opaque = append(reader.opaque, value)
	}
	return true
}

func absoluteHookOperand(word string) string {
	if prefix, value, assigned := strings.Cut(word, "="); assigned && !strings.Contains(prefix, "/") {
		if prefix == "" || strings.IndexFunc(prefix, unicode.IsSpace) >= 0 {
			return ""
		}
		word = value
	} else if strings.HasPrefix(word, "-") {
		prefix, _, attached := strings.Cut(word, "/")
		if !attached || strings.IndexFunc(prefix, unicode.IsSpace) >= 0 {
			return ""
		}
		word = word[len(prefix):]
		if strings.HasSuffix(prefix, ":") && strings.HasPrefix(word, "//") {
			return ""
		}
	}
	word = strings.TrimPrefix(word, "file://")
	if strings.HasPrefix(word, "/") {
		return word
	}
	return ""
}

// A script argument may contain explicit quoted values without being shell
// source. Keep unrecognized text separate from each complete decoded path.
func (reader *hookOperandReader) embedded(word string) {
	rest := 0
	for index := 0; index < len(word); index++ {
		quote := word[index]
		if quote == '\\' {
			index++
			continue
		}
		if quote != '\'' && quote != '"' {
			continue
		}
		start := index + 1
		for index = start; index < len(word); index++ {
			if word[index] == '\\' {
				index++
			} else if word[index] == quote {
				break
			}
		}
		if index >= len(word) {
			break
		}
		reader.candidate(word[rest : start-1])
		value := word[start:index]
		if strings.ContainsRune(value, '\\') || !reader.path(value) {
			reader.candidate(value)
		}
		rest = index + 1
	}
	reader.candidate(word[rest:])
}

// Parse a shell's literal script operand as source rather than as a path word.
func shellScriptOperand(args []*syntax.Word) *syntax.Word {
	if len(args) < 3 {
		return nil
	}
	switch path.Base(literalHookWord(args[0])) {
	case "sh", "bash", "dash", "ksh", "zsh":
	default:
		return nil
	}
	for index := 1; index < len(args)-1; index++ {
		option := literalHookWord(args[index])
		flags, short := strings.CutPrefix(option, "-")
		if !short || flags == "" || strings.HasPrefix(flags, "-") {
			return nil
		}
		if strings.Contains(flags, "c") {
			return args[index+1]
		}
	}
	return nil
}

// Decode quotes and escapes only after excluding dynamic word parts, globs and
// brace expansion. With an empty config there is no environment or filesystem input.
func literalHookWord(word *syntax.Word) string {
	for index, part := range word.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			if (index == 0 && strings.HasPrefix(part.Value, "~")) || pattern.HasMeta(part.Value, 0) {
				return ""
			}
		case *syntax.SglQuoted:
		case *syntax.DblQuoted:
			if part.Dollar {
				return ""
			}
			for _, inner := range part.Parts {
				if _, literal := inner.(*syntax.Lit); !literal {
					return ""
				}
			}
		default:
			return ""
		}
	}
	// SplitBraces reports an expansion without enumerating its alternatives.
	check := *word
	if syntax.SplitBraces(&check) {
		return ""
	}
	fields, err := expand.Fields(&expand.Config{}, word)
	if err != nil || len(fields) != 1 {
		return ""
	}
	return fields[0]
}
