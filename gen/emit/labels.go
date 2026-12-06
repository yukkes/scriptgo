package emit

import (
	"github.com/microsoft/typescript-go/internal/ast"
)

// Labeled statements.
//
// A labeled loop is a Go labeled `for`: break L and continue L are Go's.
// Any other labeled statement (a block, an if) can only be left by break L,
// which becomes a goto to a label right after it.

type labelCtx struct {
	name     string // the JavaScript label
	goLabel  string
	loop     bool // labels a loop: break/continue go to the Go label
	tryDepth int  // len(tryStack) where the label is
	endUsed  bool // a break L of a non-loop statement was emitted
}

func isLoopStatement(n *ast.Node) bool {
	switch n.Kind {
	case ast.KindForStatement, ast.KindForOfStatement, ast.KindForInStatement, ast.KindWhileStatement, ast.KindDoStatement:
		return true
	}
	return false
}

// labelTargeted reports whether a break or continue in body names label,
// not counting nested functions (a label does not reach into them).
func labelTargeted(body *ast.Node, label string) bool {
	found := false
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		if found {
			return true
		}
		switch {
		case ast.IsFunctionLike(n) || ast.IsClassLike(n):
			return false
		case n.Kind == ast.KindBreakStatement:
			if l := n.AsBreakStatement().Label; l != nil && l.Text() == label {
				found = true
			}
		case n.Kind == ast.KindContinueStatement:
			if l := n.AsContinueStatement().Label; l != nil && l.Text() == label {
				found = true
			}
		}
		n.ForEachChild(visit)
		return found
	}
	visit(body)
	return found
}

func (e *Emitter) labeledStatement(n *ast.Node) {
	ls := n.AsLabeledStatement()
	name := ls.Label.Text()
	body := ls.Statement
	if !labelTargeted(body, name) {
		e.statement(body)
		return
	}
	ctx := &labelCtx{name: name, goLabel: e.fresh(GoName(name) + "_"), loop: isLoopStatement(body), tryDepth: len(e.tryStack)}
	e.labels = append(e.labels, ctx)
	if ctx.loop {
		e.pendingLabel = ctx.goLabel
	}
	e.line("{")
	e.indent++
	e.statement(body)
	e.indent--
	e.line("}")
	e.labels = e.labels[:len(e.labels)-1]
	if ctx.loop && e.pendingLabel == ctx.goLabel {
		// The loop never wrote its `for`; a jump to it is unsupported.
		e.pendingLabel = ""
		e.fail(n, "labeled loop not emitted as a Go for")
	}
	if ctx.endUsed {
		e.line("%s_end:", ctx.goLabel)
	}
}

func (e *Emitter) labeledJump(n *ast.Node, label string, isContinue bool) {
	var ctx *labelCtx
	for i := len(e.labels) - 1; i >= 0; i-- {
		if e.labels[i].name == label {
			ctx = e.labels[i]
			break
		}
	}
	if ctx == nil {
		e.fail(n, "jump to an unknown label")
		return
	}
	if len(e.tryStack) > ctx.tryDepth {
		e.fail(n, "labeled jump out of a try block")
		return
	}
	switch {
	case ctx.loop && isContinue:
		e.line("continue %s", ctx.goLabel)
	case ctx.loop:
		e.line("break %s", ctx.goLabel)
	case isContinue:
		e.fail(n, "continue to a label that is not a loop")
	default:
		ctx.endUsed = true
		e.line("goto %s_end", ctx.goLabel)
	}
}
