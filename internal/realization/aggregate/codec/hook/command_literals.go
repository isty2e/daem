package hookcodec

import (
	"path"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// literalHookPaths reads complete absolute path operands from the recorded
// command. The command remains host-owned; no shell or expansion runs here.
func literalHookPaths(command string) []string {
	var paths []string
	parser := syntax.NewParser()
	inlineScripts := make(map[*syntax.Word]struct{})
	for scripts := []string{command}; len(scripts) != 0; {
		source := scripts[len(scripts)-1]
		scripts = scripts[:len(scripts)-1]
		for statement, err := range parser.StmtsSeq(strings.NewReader(source)) {
			if err != nil {
				break
			}
			syntax.Walk(statement, func(node syntax.Node) bool {
				switch node := node.(type) {
				case *syntax.CallExpr:
					if operand := shellScriptOperand(node.Args); operand != nil {
						if script := literalHookWord(operand); script != "" {
							inlineScripts[operand] = struct{}{}
							scripts = append(scripts, script)
						}
					}
				case *syntax.Word:
					if _, inline := inlineScripts[node]; inline {
						delete(inlineScripts, node)
						return false
					}
					word := literalHookWord(node)
					if operand := absoluteHookOperand(word); operand != "" {
						paths = append(paths, operand)
					} else {
						paths = appendEmbeddedHookPaths(paths, word)
					}
				}
				return true
			})
		}
	}
	return paths
}

func absoluteHookOperand(word string) string {
	if !strings.HasPrefix(word, "/") && !strings.HasPrefix(word, "file://") {
		option, value, assigned := strings.Cut(word, "=")
		if !assigned || strings.ContainsAny(option, "/ \t\r\n") {
			return ""
		}
		word = value
	}
	word = strings.TrimPrefix(word, "file://")
	if strings.HasPrefix(word, "/") {
		return word
	}
	return ""
}

// A script argument may contain an explicit quoted path without being shell
// source. Read the whole quoted value without interpreting that script's syntax.
func appendEmbeddedHookPaths(paths []string, word string) []string {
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
		value := strings.TrimPrefix(word[start:index], "file://")
		if strings.HasPrefix(value, "/") && !strings.ContainsRune(value, '\\') {
			paths = append(paths, value)
		}
	}
	return paths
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

// Decode quotes and escapes only after excluding dynamic word parts and brace
// expansion. With an empty config there is no environment or filesystem input.
func literalHookWord(word *syntax.Word) string {
	for index, part := range word.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			if index == 0 && strings.HasPrefix(part.Value, "~") {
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
