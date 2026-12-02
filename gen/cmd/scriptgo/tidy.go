package main

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
)

// formatGo formats generated Go source after dropping the parentheses the
// emitter writes defensively where Go's precedence makes them redundant
// (!(x), ((a && b) && c), return (x)): the same program, easier to read.
func formatGo(src []byte) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ParseComments)
	if err != nil {
		return format.Source(src)
	}
	unparen(f)
	var b bytes.Buffer
	if err := format.Node(&b, fset, f); err != nil {
		return format.Source(src)
	}
	return b.Bytes(), nil
}

// unparen removes redundant parentheses throughout f.
func unparen(f *ast.File) {
	// inHeader counts the if/for/switch headers being walked: there a
	// composite literal must stay parenthesized.
	var walk func(n ast.Node, inHeader bool)
	strip := func(e ast.Expr, ok func(x ast.Expr) bool, inHeader bool) ast.Expr {
		for {
			p, isParen := e.(*ast.ParenExpr)
			if !isParen || !ok(p.X) || inHeader && hasCompositeLit(p.X) {
				return e
			}
			e = p.X
		}
	}
	always := func(ast.Expr) bool { return true }
	operand := func(x ast.Expr) bool { return isOperand(x) }
	walk = func(n ast.Node, inHeader bool) {
		if n == nil {
			return
		}
		switch x := n.(type) {
		case *ast.UnaryExpr:
			x.X = strip(x.X, operand, inHeader)
		case *ast.BinaryExpr:
			prec := x.Op.Precedence()
			x.X = strip(x.X, func(e ast.Expr) bool {
				if b, ok := e.(*ast.BinaryExpr); ok {
					return b.Op.Precedence() >= prec
				}
				return isOperand(e) || isUnary(e)
			}, inHeader)
			x.Y = strip(x.Y, func(e ast.Expr) bool {
				if b, ok := e.(*ast.BinaryExpr); ok {
					// a && (b && c) is the same; a - (b - c) is not.
					return b.Op.Precedence() > prec || b.Op == x.Op && (x.Op == token.LAND || x.Op == token.LOR)
				}
				return isOperand(e) || isUnary(e)
			}, inHeader)
		case *ast.ReturnStmt:
			for i := range x.Results {
				x.Results[i] = strip(x.Results[i], notFuncType, inHeader)
			}
		case *ast.AssignStmt:
			for i := range x.Rhs {
				x.Rhs[i] = strip(x.Rhs[i], notFuncType, inHeader)
			}
		case *ast.CallExpr:
			for i := range x.Args {
				x.Args[i] = strip(x.Args[i], notFuncType, inHeader)
			}
		case *ast.IfStmt:
			x.Cond = strip(x.Cond, always, true)
			walk(x.Init, true)
			walk(x.Cond, true)
			walk(x.Body, false)
			walk(x.Else, false)
			return
		case *ast.ForStmt:
			if x.Cond != nil {
				x.Cond = strip(x.Cond, always, true)
			}
			walk(x.Init, true)
			walk(x.Cond, true)
			walk(x.Post, true)
			walk(x.Body, false)
			return
		case *ast.RangeStmt:
			walk(x.Key, true)
			walk(x.Value, true)
			walk(x.X, true)
			walk(x.Body, false)
			return
		case *ast.TypeSwitchStmt:
			walk(x.Init, true)
			walk(x.Assign, true)
			walk(x.Body, false)
			return
		case *ast.SwitchStmt:
			walk(x.Init, true)
			walk(x.Tag, true)
			walk(x.Body, false)
			return
		case *ast.FuncLit:
			// A function literal's body is outside any header.
			walk(x.Type, false)
			walk(x.Body, false)
			return
		}
		ast.Inspect(n, func(c ast.Node) bool {
			if c == n {
				return true
			}
			walk(c, inHeader)
			return false
		})
	}
	walk(f, false)
}

// notFuncType keeps (func(...))(x) and (*T)(x) conversions, whose
// parentheses are part of the type.
func notFuncType(x ast.Expr) bool {
	switch x.(type) {
	case *ast.FuncType, *ast.StarExpr, *ast.ChanType, *ast.ArrayType, *ast.MapType, *ast.InterfaceType:
		return false
	}
	return true
}

// isOperand reports an operand that binds tighter than any operator.
func isOperand(x ast.Expr) bool {
	switch x.(type) {
	case *ast.Ident, *ast.BasicLit, *ast.SelectorExpr, *ast.CallExpr, *ast.IndexExpr, *ast.IndexListExpr,
		*ast.SliceExpr, *ast.TypeAssertExpr, *ast.CompositeLit:
		return true
	}
	return false
}

func isUnary(x ast.Expr) bool {
	u, ok := x.(*ast.UnaryExpr)
	return ok && u.Op != token.ARROW
}

func hasCompositeLit(x ast.Expr) bool {
	found := false
	ast.Inspect(x, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.CompositeLit:
			found = true
		case *ast.FuncLit:
			return false
		}
		return !found
	})
	return found
}
