package codec

import (
	"bytes"
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/declaration"
	"github.com/isty2e/daem/internal/declarationartifact"
	"github.com/isty2e/daem/internal/desired"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/encoding/toml"
	tomlfields "github.com/isty2e/daem/internal/encoding/toml/fields"
	"github.com/isty2e/daem/internal/target"
)

type unmanagedRows struct {
	Rows []declaration.Unmanaged `toml:"unmanaged"`
}

// UnmanagedBlock addresses one table or the complete root array assignment.
// Replacing the latter in place with tables would capture subsequent root keys.
type UnmanagedBlock struct {
	Rows     []declaration.Unmanaged
	span     declaration.DocumentRange
	comments []tomlsyntax.Span
	Inline   bool
}

// ScanUnmanagedBlocks locates policy rows only. The manifest reader owns
// validation of the surrounding declarations.
func ScanUnmanagedBlocks(content []byte) ([]UnmanagedBlock, error) {
	ctx := context.Background()
	if err := declarationartifact.Admit(content); err != nil {
		return nil, err
	}
	if err := tomlsyntax.Admit(ctx, content, tomlsyntax.StandardLimits()); err != nil {
		return nil, err
	}

	var decoded unmanagedRows
	metadata, err := tomlfields.DecodeAdmitted(ctx, content, &decoded)
	if err := declaration.ValidateManifestFields(content, declaration.DocumentRange{End: len(content)}, metadata, err); err != nil {
		return nil, err
	}
	for _, key := range metadata.Undecoded() {
		if key[0] == "unmanaged" {
			return nil, fmt.Errorf("unknown manifest key %q", key.String())
		}
	}
	if !metadata.IsDefined("unmanaged") {
		return nil, nil
	}

	index := metadata.Index()
	rows := decoded.Rows
	var blocks []UnmanagedBlock
	for _, expr := range index.Expressions() {
		if expr.Path[0] != "unmanaged" {
			continue
		}
		span := declaration.DocumentRange(expr.Span)
		switch {
		case expr.Kind == tomlsyntax.ArrayTable && len(expr.Path) == 1 && len(rows) > 0:
			blocks = append(blocks, UnmanagedBlock{Rows: rows[:1:1], span: span})
			rows = rows[1:]
		case expr.Kind == tomlsyntax.KeyValue && len(expr.Path) == 1:
			blocks = append(blocks, UnmanagedBlock{Rows: rows, span: span, Inline: true})
			rows = nil
		case expr.Kind == tomlsyntax.KeyValue && len(expr.Path) == 2 && len(blocks) > 0:
			blocks[len(blocks)-1].span.End = span.End
		default:
			return nil, fmt.Errorf("cannot safely edit %q as an unmanaged declaration", expr.Path.String())
		}
	}
	if len(rows) != 0 {
		return nil, fmt.Errorf("cannot locate every unmanaged declaration")
	}

	comments := index.Comments()
	for i, block := range blocks {
		for len(comments) > 0 && comments[0].Start < block.span.End {
			if comments[0].Start >= block.span.Start {
				blocks[i].comments = append(blocks[i].comments, comments[0])
			}
			comments = comments[1:]
		}
	}
	return blocks, nil
}

// RewriteUnmanaged removes whole blocks in source order and appends new
// selections as tables. Keep comments from inside removed arrays and tables.
func RewriteUnmanaged(content []byte, remove []UnmanagedBlock, add desired.UnmanagedSet) ([]byte, error) {
	output := declarationartifact.NewOutputBuffer()
	cursor := 0
	for _, block := range remove {
		if block.span.Start < cursor || block.span.End > len(content) {
			return nil, fmt.Errorf("invalid unmanaged block range")
		}
		if _, err := output.Write(content[cursor:block.span.Start]); err != nil {
			return nil, err
		}
		for _, comment := range block.comments {
			if _, err := fmt.Fprintf(&output, "%s\n", content[comment.Start:comment.End]); err != nil {
				return nil, err
			}
		}
		cursor = block.span.End
		if bytes.HasPrefix(content[cursor:], []byte("\r\n")) {
			cursor += 2
		} else if cursor < len(content) && content[cursor] == '\n' {
			cursor++
		}
	}
	if _, err := output.Write(content[cursor:]); err != nil {
		return nil, err
	}
	if !add.Empty() {
		if !bytes.HasSuffix(output.Bytes(), []byte("\n")) {
			if _, err := output.Write([]byte("\n")); err != nil {
				return nil, err
			}
		}
		if err := tomlsyntax.Encode(&output, groupUnmanaged(add)); err != nil {
			return nil, fmt.Errorf("render unmanaged declarations: %w", err)
		}
	}
	return output.Bytes(), nil
}

// Whole resources can share a row by scope and target. Keys can share one
// only within the same configuration.
func groupUnmanaged(set desired.UnmanagedSet) unmanagedRows {
	type group struct {
		scope  target.Scope
		target target.Target
		config entity.ID
	}
	var result unmanagedRows
	indices := make(map[group]int)
	for _, unit := range set.Units() {
		id := unit.Resource()
		g := group{scope: unit.Scope(), target: unit.Target()}
		if !unit.Key().IsRoot() {
			g.config = id
		}
		index, ok := indices[g]
		if !ok {
			index = len(result.Rows)
			indices[g] = index
			row := declaration.Unmanaged{Scope: string(g.scope)}
			if g.target != "" {
				row.Targets = []string{string(g.target)}
			}
			result.Rows = append(result.Rows, row)
		}
		row := &result.Rows[index]
		if unit.Key().IsRoot() || len(row.Resources) == 0 {
			row.Resources = append(row.Resources, id.Kind().PublicName()+"/"+id.Name())
		}
		if !unit.Key().IsRoot() {
			row.Keys = append(row.Keys, unit.Key().String())
		}
	}
	return result
}
