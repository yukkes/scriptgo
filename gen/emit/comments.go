package emit

import (
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/scanner"
)

// leadingComments writes the comments written before n in the TypeScript
// source as Go line comments, so the generated code keeps the source's
// explanations. JSDoc blocks lose their * margins; tool directives
// (biome-ignore, eslint-disable, @ts-expect-error, ...) are dropped.
func (e *Emitter) leadingComments(n *ast.Node) {
	if n == nil || e.sf == nil || n.Pos() < 0 {
		return
	}
	if e.commented == nil {
		e.commented = map[int]bool{}
	}
	text := e.sf.Text()
	for c := range scanner.GetLeadingCommentRanges(nil, text, n.Pos()) {
		if e.commented[c.Pos()] {
			continue // already written (a node emitted twice)
		}
		e.commented[c.Pos()] = true
		if e.hoist != nil {
			e.hoist.comments = append(e.hoist.comments, c.Pos())
		}
		for _, l := range commentLines(text[c.Pos():c.End()], c.Kind == ast.KindMultiLineCommentTrivia) {
			e.line("%s", l)
		}
	}
}

// commentLines is a TypeScript comment as Go line comments, or nil for a
// tool directive.
func commentLines(raw string, multi bool) []string {
	var lines []string
	if multi {
		body := strings.TrimSuffix(strings.TrimPrefix(raw, "/*"), "*/")
		body = strings.TrimPrefix(body, "*") // /** JSDoc
		for _, l := range strings.Split(body, "\n") {
			l = strings.TrimSpace(l)
			l = strings.TrimSpace(strings.TrimPrefix(l, "*"))
			lines = append(lines, l)
		}
	} else {
		lines = []string{strings.TrimSpace(strings.TrimPrefix(raw, "//"))}
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 || isToolDirective(lines[0]) {
		return nil
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if l == "" {
			out[i] = "//"
		} else {
			out[i] = "// " + l
		}
	}
	return out
}

func isToolDirective(l string) bool {
	for _, p := range []string{"biome-ignore", "eslint-", "@ts-", "prettier-ignore", "istanbul ignore", "c8 ignore", "#region", "#endregion", "/ <reference", "@vitest-environment"} {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return strings.HasPrefix(l, "#!")
}

// sourceDoc is the comment written before declaration d, as Go comment
// lines (for declarations emitted away from their source position).
func sourceDoc(d *ast.Node) []string {
	if d == nil || d.Pos() < 0 {
		return nil
	}
	f := ast.GetSourceFileOfNode(d)
	if f == nil {
		return nil
	}
	text := f.Text()
	var out []string
	for c := range scanner.GetLeadingCommentRanges(nil, text, d.Pos()) {
		out = append(out, commentLines(text[c.Pos():c.End()], c.Kind == ast.KindMultiLineCommentTrivia)...)
	}
	return out
}
