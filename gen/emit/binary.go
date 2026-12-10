package emit

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/jsnum"
	"github.com/microsoft/typescript-go/internal/scanner"
)

func (e *Emitter) binary(n *ast.Node) expr {
	be := n.AsBinaryExpression()
	kind := be.OperatorToken.Kind
	switch kind {
	case ast.KindCommaToken:
		l := e.expr(be.Left)
		r := e.expr(be.Right)
		if r.t == "" {
			if l.t == "" {
				return expr{c: "func() { " + l.c + "; " + r.c + " }()", t: ""}
			}
			return expr{c: "func() { _ = " + l.c + "; " + r.c + " }()", t: ""}
		}
		if l.t == "" {
			return expr{c: "func() " + r.t + " { " + l.c + "; return " + r.c + " }()", t: r.t}
		}
		return expr{c: "func() " + r.t + " { _ = " + l.c + "; return " + r.c + " }()", t: r.t}
	case ast.KindAmpersandAmpersandToken, ast.KindBarBarToken, ast.KindQuestionQuestionToken:
		return e.logical(n)
	case ast.KindInKeyword:
		obj := e.expr(be.Right)
		if e.maybeSymbol(be.Left) {
			return expr{c: "rt.HasIndex(" + e.coerce(obj, Dyn, be.Right) + ", " + e.coerce(e.expr(be.Left), Dyn, be.Left) + ")", t: "bool"}
		}
		key := e.coerce(e.expr(be.Left), "string", be.Left)
		switch {
		case hasPrefix(obj.t, "*rt.Record["):
			return expr{c: obj.c + ".Has(" + key + ")", t: "bool"}
		case e.plan.structOf(obj.t) != nil || obj.t == Dyn || isClassPointer(obj.t) || isClassInterface(obj.t) || e.plan.unionOf(obj.t) != nil || e.isTypeParamName(obj.t) || obj.t == "*rt.Error" || obj.t == "*rt.Object" || hasPrefix(obj.t, "*rt.Array[") || obj.t == ReadonlyArrayType:
			return expr{c: "rt.HasProp(" + obj.c + ", " + key + ")", t: "bool"}
		}
		e.fail(n, "in on "+obj.t)
	case ast.KindInstanceOfKeyword:
		v := e.expr(be.Left)
		if v.t == "*rt.Error" {
			// A subclass instance held as a plain Error is checked as itself.
			v = expr{c: "rt.ErrorOuter(" + v.c + ")", t: Dyn}
		}
		if ast.IsPropertyAccessExpression(be.Right) && ast.IsIdentifier(be.Right.Expression()) {
			if ref, ok := e.plan.boundSyms[e.c.GetSymbolAtLocation(be.Right.Expression())]; ok && (ref.isNamespace || ref.isDefault) {
				e.useAlias(ref.spec.Alias, ref.spec.Package)
				clsName := be.Right.Name().Text()
				target := "*" + ref.spec.Alias + "." + GoExportName(clsName)
				if custom, ok := ref.spec.Types[clsName]; ok {
					if strings.Contains(custom, ".") {
						target = custom
					} else if strings.HasPrefix(custom, "*") {
						target = "*" + ref.spec.Alias + "." + custom[1:]
					} else {
						target = ref.spec.Alias + "." + custom
					}
				}
				return expr{c: "rt.Is[" + target + "](" + v.c + ")", t: "bool"}
			}
		}
		s := e.c.GetSymbolAtLocation(be.Right)
		if s == nil && ast.IsPropertyAccessExpression(be.Right) {
			s = e.c.GetSymbolAtLocation(be.Right.Name())
		}
		if s == nil {
			if ast.IsPropertyAccessExpression(be.Right) {
				cname := be.Right.Name().Text()
				return expr{c: "rt.IsErrorNamed(" + v.c + ", " + strconv.Quote(cname) + ")", t: "bool"}
			}
			e.fail(be.Right, "instanceof target")
		}
		if ref, ok := e.plan.boundSyms[s]; ok && !ref.isNamespace {
			e.useAlias(ref.spec.Alias, ref.spec.Package)
			goName := GoExportName(ref.exportName)
			target := "*" + ref.spec.Alias + "." + goName
			if custom, ok := ref.spec.Types[ref.exportName]; ok {
				if strings.HasPrefix(custom, "*") {
					target = "*" + ref.spec.Alias + "." + custom[1:]
				} else {
					target = ref.spec.Alias + "." + custom
				}
			}
			return expr{c: "rt.Is[" + target + "](" + v.c + ")", t: "bool"}
		}
		if bi := e.plan.lookupBoundType(s); bi != nil {
			if bi.spec != nil {
				e.useAlias(bi.spec.Alias, bi.spec.Package)
			}
			return expr{c: "rt.Is[" + bi.goType + "](" + v.c + ")", t: "bool"}
		}
		if s.Flags&ast.SymbolFlagsAlias != 0 {
			if aliased := e.c.GetAliasedSymbol(s); aliased != nil && aliased != s {
				if bi := e.plan.lookupBoundType(aliased); bi != nil {
					if bi.spec != nil {
						e.useAlias(bi.spec.Alias, bi.spec.Package)
					}
					return expr{c: "rt.Is[" + bi.goType + "](" + v.c + ")", t: "bool"}
				}
			}
		}
		var target string
		switch cls := e.plan.classType(s); {
		case cls != "":
			if decl := e.plan.declarationOf(s); decl != nil && len(e.plan.classTypeParams(decl)) > 0 {
				target = "is_" + e.plan.nameOf(decl)
			} else {
				target = cls
			}
		case e.isLib(s):
			switch s.Name {
			case "Error", "AggregateError":
				return expr{c: "rt.IsError(" + v.c + ")", t: "bool"}
			case "Headers", "Request", "Response", "ReadableStream":
				e.useAlias("node_fetch", "scriptgo/rt/node/fetch")
				target = "*node_fetch." + s.Name
			case "TypeError", "RangeError", "SyntaxError", "EvalError", "ReferenceError", "URIError":
				return expr{c: "rt.IsErrorNamed(" + v.c + ", " + strconv.Quote(s.Name) + ")", t: "bool"}
			case "Date":
				target = "*rt.Date"
			case "RegExp":
				target = "*rt.RegExp"
			case "Uint8Array", "Buffer", "ArrayBuffer":
				target = "*rt.Bytes"
			case "SharedArrayBuffer":
				target = "*rt.SharedArrayBuffer"
			case "Int32Array":
				target = "*rt.Int32Array"
			case "DataView":
				target = "*rt.DataView"
			case "AbortSignal":
				target = "*rt.AbortSignal"
			case "URL":
				e.useAlias("node_url", "scriptgo/rt/node/url")
				target = "*node_url.URL"
			case "URLSearchParams":
				e.useAlias("node_url", "scriptgo/rt/node/url")
				target = "*node_url.URLSearchParams"
			case "Array":
				return expr{c: "rt.IsArray(" + v.c + ")", t: "bool"}
			case "Map":
				return expr{c: "rt.IsMap(" + v.c + ")", t: "bool"}
			case "Set":
				return expr{c: "rt.IsSet(" + v.c + ")", t: "bool"}
			default:
				e.fail(be.Right, "instanceof target")
			}
		default:
			// Dynamic / externally re-exported constructor target (e.g. from dynamic import or workspace subpath).
			if ast.IsPropertyAccessExpression(be.Right) {
				cname := be.Right.Name().Text()
				return expr{c: "rt.IsErrorNamed(" + v.c + ", " + strconv.Quote(cname) + ")", t: "bool"}
			}
			if ast.IsIdentifier(be.Right) {
				cname := be.Right.Text()
				return expr{c: "rt.IsErrorNamed(" + v.c + ", " + strconv.Quote(cname) + ")", t: "bool"}
			}
			e.fail(be.Right, "instanceof target")
		}
		return expr{c: "rt.Is[" + target + "](" + v.c + ")", t: "bool"}
	}
	isNullishLit := func(x *ast.Node) bool {
		return x.Kind == ast.KindNullKeyword || (ast.IsIdentifier(x) && x.Text() == "undefined")
	}
	var left, right expr
	switch kind {
	case ast.KindEqualsEqualsEqualsToken, ast.KindExclamationEqualsEqualsToken, ast.KindEqualsEqualsToken, ast.KindExclamationEqualsToken:
		if isNullishLit(be.Right) {
			left, right = e.maybeMissing(be.Left), e.expr(be.Right)
		} else if isNullishLit(be.Left) {
			left, right = e.expr(be.Left), e.maybeMissing(be.Right)
		}
	}
	if left.c == "" {
		left, right = e.expr(be.Left), e.expr(be.Right)
	}
	op := scanner.TokenToString(kind)
	if left.k != nil && right.k != nil {
		if k, ok := foldNumber(op, *left.k, *right.k); ok {
			x := num(k)
			x.c = e.numberCode(k)
			return x
		}
	}
	if left.t == "*rt.BigInt" || right.t == "*rt.BigInt" {
		bothBig := left.t == "*rt.BigInt" && right.t == "*rt.BigInt"
		lb := left.c
		if left.t != "*rt.BigInt" {
			lb = "rt.BigIntFrom(" + left.c + ")"
		}
		rb := right.c
		if right.t != "*rt.BigInt" {
			rb = "rt.BigIntFrom(" + right.c + ")"
		}
		switch op {
		case "+":
			return expr{c: lb + ".Add(" + rb + ")", t: "*rt.BigInt"}
		case "-":
			return expr{c: lb + ".Sub(" + rb + ")", t: "*rt.BigInt"}
		case "*":
			return expr{c: lb + ".Mul(" + rb + ")", t: "*rt.BigInt"}
		case "/":
			return expr{c: lb + ".Div(" + rb + ")", t: "*rt.BigInt"}
		case "%":
			return expr{c: lb + ".Mod(" + rb + ")", t: "*rt.BigInt"}
		case "**":
			return expr{c: lb + ".Pow(" + rb + ")", t: "*rt.BigInt"}
		case "&":
			return expr{c: lb + ".BitAnd(" + rb + ")", t: "*rt.BigInt"}
		case "|":
			return expr{c: lb + ".BitOr(" + rb + ")", t: "*rt.BigInt"}
		case "^":
			return expr{c: lb + ".BitXor(" + rb + ")", t: "*rt.BigInt"}
		case "<<":
			return expr{c: lb + ".Lsh(" + rb + ")", t: "*rt.BigInt"}
		case ">>":
			return expr{c: lb + ".Rsh(" + rb + ")", t: "*rt.BigInt"}
		case "===", "==":
			if bothBig {
				return expr{c: lb + ".Eq(" + rb + ")", t: "bool"}
			}
		case "!==", "!=":
			if bothBig {
				return expr{c: "!" + lb + ".Eq(" + rb + ")", t: "bool"}
			}
		case "<", "<=", ">", ">=":
			if bothBig {
				return expr{c: lb + ".Cmp(" + rb + ") " + op + " 0", t: "bool"}
			}
		}
	}
	resT := binaryResultType(op, left, right)
	if op == "+" && resT == Dyn && e.m.isNumber(e.typeOf(be.Left)) && e.m.isNumber(e.typeOf(be.Right)) {
		resT = "float64"
	} else if op == "+" && resT == Dyn && (e.m.isString(e.typeOf(be.Left)) || e.m.isString(e.typeOf(be.Right))) {
		resT = "string"
	}
	return expr{c: e.binaryCode(op, left, right, be.Left, be.Right, n), t: resT}
}

// concatCode is the Go for concatenating string code parts. Where two parts
// meet that may hold lone UTF-16 surrogates (a high one ending the first, a
// low one starting the second), it calls rt.StrCat, which joins such a pair;
// a string literal on either side needs no check. A variable followed by a
// literal (s + ",", how a string is built up in a loop) goes through
// rt.StrAdd, which extends it in place instead of copying it each time.
func concatCode(parts ...string) string {
	out := parts[0]
	for _, p := range parts[1:] {
		if isGoIdent(out) && !endsWithPlainLiteral(out) && startsWithPlainLiteral(p) {
			out = "rt.StrAdd(" + out + ", " + p + ")"
		} else if endsWithPlainLiteral(out) || startsWithPlainLiteral(p) {
			out += " + " + p
		} else {
			out = "rt.StrCat(" + out + ", " + p + ")"
		}
	}
	return out
}

// startsWithPlainLiteral reports whether Go string code c starts with a
// quoted literal that holds no surrogate bytes (strconv.Quote shows those
// as \xed).
func startsWithPlainLiteral(c string) bool {
	return strings.HasPrefix(c, `"`) && !strings.Contains(c, `\xed`)
}

func endsWithPlainLiteral(c string) bool {
	return strings.HasSuffix(c, `"`) && !strings.Contains(c, `\xed`)
}

func (e *Emitter) binaryCode(op string, left, right expr, ln, rn, n *ast.Node) string {
	numc := func(v expr, x *ast.Node) string { return e.coerce(v, "float64", x) }
	switch op {
	case "+", "-", "*", "/", "%", "**", "<", ">", "<=", ">=":
		// An optional operand is its value or undefined (NaN in arithmetic,
		// "undefined" in concatenation).
		if _, ok := isOptType(left.t); ok {
			left = expr{c: left.c + ".OptValue()", t: Dyn}
		}
		if _, ok := isOptType(right.t); ok {
			right = expr{c: right.c + ".OptValue()", t: Dyn}
		}
	}
	switch op {
	case "+":
		if left.t == "float64" && right.t == "float64" {
			return left.c + " + " + right.c
		}
		if e.m.isNumber(e.typeOf(ln)) && e.m.isNumber(e.typeOf(rn)) {
			return numc(left, ln) + " + " + numc(right, rn)
		}
		if left.t == "string" || right.t == "string" || e.m.isString(e.typeOf(ln)) || e.m.isString(e.typeOf(rn)) {
			return concatCode(e.toStringCode(left), e.toStringCode(right))
		}
		return "rt.Add(" + e.coerce(left, Dyn, ln) + ", " + e.coerce(right, Dyn, rn) + ")"
	case "-", "*", "/":
		return numc(left, ln) + " " + op + " " + numc(right, rn)
	case "%":
		return "rt.Mod(" + numc(left, ln) + ", " + numc(right, rn) + ")"
	case "**":
		e.use("math")
		return "math.Pow(" + numc(left, ln) + ", " + numc(right, rn) + ")"
	case "<", ">", "<=", ">=":
		if left.t == "string" && right.t == "string" {
			return left.c + " " + op + " " + right.c
		}
		if left.t == "float64" && right.t == "float64" {
			return left.c + " " + op + " " + right.c
		}
		if left.t == Dyn || right.t == Dyn || left.t == "*rt.BigInt" || right.t == "*rt.BigInt" {
			var fn string
			switch op {
			case "<":
				fn = "rt.RelLt"
			case "<=":
				fn = "rt.RelLe"
			case ">":
				fn = "rt.RelGt"
			case ">=":
				fn = "rt.RelGe"
			}
			return fn + "(" + e.coerce(left, Dyn, ln) + ", " + e.coerce(right, Dyn, rn) + ")"
		}
		return numc(left, ln) + " " + op + " " + numc(right, rn)
	case "===", "!==", "==", "!=":
		negate, loose := op[0] == '!', len(op) == 2
		isNullishLit := func(x *ast.Node) bool {
			return x.Kind == ast.KindNullKeyword || (ast.IsIdentifier(x) && x.Text() == "undefined")
		}
		var other *expr
		if isNullishLit(rn) {
			other = &left
		} else if isNullishLit(ln) {
			other = &right
		}
		eq, ne := "==", "!="
		if negate {
			eq, ne = ne, eq
		}
		_ = ne
		if other != nil && (nilable(other.t) || e.plan.unionOf(other.t) != nil) {
			return other.c + " " + eq + " nil"
		}
		if other != nil {
			if _, ok := isOptType(other.t); ok {
				if loose || isUndefinedLiteral(ln) || isUndefinedLiteral(rn) {
					if negate {
						return other.c + ".Ok"
					}
					return "!" + other.c + ".Ok"
				}
				// opt === null is always false; opt !== null is always true
				if negate {
					return "true"
				}
				return "false"
			}
		}
		if inner, ok := isOptType(left.t); ok && right.t == inner {
			if negate {
				return "rt.OptNe(" + left.c + ", " + right.c + ")"
			}
			return "rt.OptEq(" + left.c + ", " + right.c + ")"
		}
		if inner, ok := isOptType(right.t); ok && left.t == inner {
			if negate {
				return "rt.OptNe(" + right.c + ", " + left.c + ")"
			}
			return "rt.OptEq(" + right.c + ", " + left.c + ")"
		}
		bang := ""
		if negate {
			bang = "!"
		}
		if other != nil && loose {
			return bang + "rt.IsNullish(" + other.c + ")"
		}
		isActualDyn := func(x expr, node *ast.Node) bool {
			if x.t != Dyn {
				return false
			}
			node = ast.SkipParentheses(node)
			if ast.IsPropertyAccessExpression(node) {
				recvT := e.m.goType(e.typeOf(node.Expression()))
				if e.plan.isBoundType(recvT) != nil && !isWorkspaceType(recvT) {
					return false
				}
			}
			return true
		}
		if other != nil && !loose {
			if isUndefinedLiteral(ln) || isUndefinedLiteral(rn) {
				return bang + "rt.IsUndefined(" + other.c + ")"
			}
			otherNode := ln
			if isNullishLit(ln) {
				otherNode = rn
			}
			if isActualDyn(*other, otherNode) {
				return other.c + " " + eq + " rt.Null"
			}
		}
		if !loose {
			if isActualDyn(left, ln) && right.t == "string" {
				return bang + "rt.StrEq(" + left.c + ", " + right.c + ")"
			}
			if isActualDyn(right, rn) && left.t == "string" {
				return bang + "rt.StrEq(" + right.c + ", " + left.c + ")"
			}
			if isActualDyn(left, ln) && right.t == "bool" {
				return bang + "rt.BoolEq(" + left.c + ", " + right.c + ")"
			}
			if isActualDyn(right, rn) && left.t == "bool" {
				return bang + "rt.BoolEq(" + right.c + ", " + left.c + ")"
			}
		}
		if left.t == right.t && left.t != Dyn && left.t != "" && !hasPrefix(left.t, "func(") && !hasPrefix(left.t, "*rt.Record[") && !e.m.inScopeTP[left.t] {
			// (a type parameter's values are not Go-comparable: rt.StrictEquals)
			// (records compare through rt.StrictEquals: two records made
			// from one object are that object)
			if (hasPrefix(left.t, "*rt.Array[") || left.t == ReadonlyArrayType) && left.c != "nil" && right.c != "nil" {
				// Copies of one array made by element-type conversions
				// are that array (rt.SameArray).
				return bang + "rt.SameArray(" + left.c + ", " + right.c + ")"
			}
			if _, ok := isOptType(left.t); !ok {
				if left.t == "float64" {
					if rf, ok := parseConstFloat(right, right.c); ok && rf == 0 {
						if inner, _, ok := unwrapBitwiseFloat64(left.c, ln); ok {
							return "(" + inner + " " + eq + " 0)"
						}
					}
					if lf, ok := parseConstFloat(left, left.c); ok && lf == 0 {
						if inner, _, ok := unwrapBitwiseFloat64(right.c, rn); ok {
							return "(0 " + eq + " " + inner + ")"
						}
					}
				}
				return left.c + " " + eq + " " + right.c
			}
		}
		f := "rt.StrictEquals"
		if loose {
			f = "rt.LooseEquals"
		}
		return bang + f + "(" + left.c + ", " + right.c + ")"
	case "&", "|", "^":
		return "float64(" + toInt32Expr(left, numc(left, ln), ln) + " " + op + " " + toInt32Expr(right, numc(right, rn), rn) + ")"
	case "<<", ">>":
		return "float64(" + toInt32Expr(left, numc(left, ln), ln) + " " + op + " " + toUint32ShiftExpr(right, numc(right, rn), rn) + ")"
	case ">>>":
		return "float64(" + toUint32Expr(left, numc(left, ln), ln) + " >> " + toUint32ShiftExpr(right, numc(right, rn), rn) + ")"
	}
	e.fail(n, "operator "+op)
	return ""
}

func unwrapBitwiseFloat64(code string, n *ast.Node) (string, bool, bool) {
	if n == nil {
		return "", false, false
	}
	for len(code) >= 2 && code[0] == '(' && matchingClose(code, 0) == len(code)-1 {
		code = code[1 : len(code)-1]
	}
	if !strings.HasPrefix(code, "float64(") || matchingClose(code, len("float64(")-1) != len(code)-1 {
		return "", false, false
	}
	cur := n
	for cur != nil && (ast.IsParenthesizedExpression(cur) || ast.IsAsExpression(cur) || cur.Kind == ast.KindTypeAssertionExpression || cur.Kind == ast.KindNonNullExpression) {
		cur = cur.Expression()
	}
	if cur == nil {
		return "", false, false
	}
	switch cur.Kind {
	case ast.KindBinaryExpression:
		switch cur.AsBinaryExpression().OperatorToken.Kind {
		case ast.KindAmpersandToken, ast.KindBarToken, ast.KindCaretToken,
			ast.KindLessThanLessThanToken, ast.KindGreaterThanGreaterThanToken:
			return code[len("float64(") : len(code)-1], false, true
		case ast.KindGreaterThanGreaterThanGreaterThanToken:
			return code[len("float64(") : len(code)-1], true, true
		}
	case ast.KindPrefixUnaryExpression:
		if cur.AsPrefixUnaryExpression().Operator == ast.KindTildeToken {
			return code[len("float64(") : len(code)-1], false, true
		}
	}
	return "", false, false
}

func parseConstFloat(e expr, code string) (float64, bool) {
	if e.k != nil {
		return *e.k, true
	}
	if len(code) == 0 {
		return 0, false
	}
	c0 := code[0]
	if (c0 < '0' || c0 > '9') && c0 != '-' && c0 != '.' {
		return 0, false
	}
	f, err := strconv.ParseFloat(code, 64)
	if err != nil || f != f || f > 1e308 || f < -1e308 {
		return 0, false
	}
	return f, true
}

func toInt32Expr(v expr, code string, n *ast.Node) string {
	if f, ok := parseConstFloat(v, code); ok {
		return fmt.Sprintf("int32(%d)", int32(jsnum.Number(f).BitwiseOR(0)))
	}
	if v.t == "rt.Opt[float64]" {
		return "rt.OptToInt32(" + v.c + ")"
	}
	if inner, isU32, ok := unwrapBitwiseFloat64(code, n); ok {
		if isU32 {
			return "int32(" + inner + ")"
		}
		return "(" + inner + ")"
	}
	return "rt.ToInt32(" + code + ")"
}

func toUint32Expr(v expr, code string, n *ast.Node) string {
	if f, ok := parseConstFloat(v, code); ok {
		return fmt.Sprintf("uint32(%d)", uint32(jsnum.Number(f).UnsignedRightShift(0)))
	}
	if v.t == "rt.Opt[float64]" {
		return "rt.OptToUint32(" + v.c + ")"
	}
	if inner, isU32, ok := unwrapBitwiseFloat64(code, n); ok {
		if isU32 {
			return "(" + inner + ")"
		}
		return "uint32(" + inner + ")"
	}
	return "rt.ToUint32(" + code + ")"
}

func toUint32ShiftExpr(v expr, code string, n *ast.Node) string {
	if f, ok := parseConstFloat(v, code); ok {
		return fmt.Sprintf("uint32(%d)", uint32(jsnum.Number(f).UnsignedRightShift(0))&31)
	}
	if v.t == "rt.Opt[float64]" {
		return "(rt.OptToUint32(" + v.c + ") & 31)"
	}
	if inner, isU32, ok := unwrapBitwiseFloat64(code, n); ok {
		if isU32 {
			return "(" + inner + " & 31)"
		}
		return "(uint32(" + inner + ") & 31)"
	}
	return "(rt.ToUint32(" + code + ") & 31)"
}

func binaryResultType(op string, left, right expr) string {
	switch op {
	case "<", ">", "<=", ">=", "===", "!==", "==", "!=":
		return "bool"
	case "+":
		if left.t == "float64" && right.t == "float64" {
			return "float64"
		}
		if left.t == "string" || right.t == "string" {
			return "string"
		}
		return Dyn
	}
	return "float64"
}

func foldNumber(op string, a, b float64) (float64, bool) {
	x, y := jsnum.Number(a), jsnum.Number(b)
	switch op {
	case "+":
		return a + b, true
	case "-":
		return a - b, true
	case "*":
		return a * b, true
	case "/":
		return a / b, true
	case "%":
		return float64(x.Remainder(y)), true
	case "**":
		return float64(x.Exponentiate(y)), true
	case "&":
		return float64(x.BitwiseAND(y)), true
	case "|":
		return float64(x.BitwiseOR(y)), true
	case "^":
		return float64(x.BitwiseXOR(y)), true
	case "<<":
		return float64(x.LeftShift(y)), true
	case ">>":
		return float64(x.SignedRightShift(y)), true
	case ">>>":
		return float64(x.UnsignedRightShift(y)), true
	}
	return 0, false
}

func (e *Emitter) logical(n *ast.Node) expr {
	be := n.AsBinaryExpression()
	kind := be.OperatorToken.Kind
	e.lastLogical = nil
	var left expr
	if kind == ast.KindQuestionQuestionToken {
		left = e.maybeMissing(be.Left)
	} else {
		left = e.expr(be.Left)
	}
	leftParts := e.lastLogical
	if leftParts != nil && leftParts.node != ast.SkipParentheses(be.Left) {
		leftParts = nil
	}
	t := e.goTypeOf(n)
	if t == "" {
		t = Dyn
	}
	if kind != ast.KindQuestionQuestionToken && t == "bool" && left.t == "bool" {
		right := e.coerce(e.expr(be.Right), "bool", be.Right)
		op := "||"
		if kind == ast.KindAmpersandAmpersandToken {
			op = "&&"
		}
		return expr{c: left.c + " " + op + " " + right, t: "bool"}
	}
	e.lastLogical = nil
	rightExpr := e.expr(be.Right)
	rightParts := e.lastLogical
	if rightParts != nil && rightParts.node != ast.SkipParentheses(be.Right) {
		rightParts = nil
	}
	if kind == ast.KindQuestionQuestionToken && t != Dyn && !e.canCoerce(rightExpr.t, t) {
		if isEmptyArrayLiteral(be.Right) && hasPrefix(t, "*rt.Array[") {
			el := t[len("*rt.Array[") : len(t)-1]
			rightExpr = expr{c: "rt.NewArray[" + el + "]()", t: t}
		} else {
			t = Dyn
		}
	}
	right := e.coerce(rightExpr, t, be.Right)
	// Skip single-expression helpers when left is already an IIFE (leftParts != nil),
	// so `a?.b ?? c` flattens cleanly instead of wrapping an IIFE with `.Or(...)`.
	if isPureSimpleGo(right) && !(leftParts != nil && strings.HasPrefix(left.c, "func() ")) {
		switch kind {
		case ast.KindQuestionQuestionToken:
			if inner, ok := isOptType(left.t); ok {
				if t == inner {
					return expr{c: left.c + ".Or(" + right + ")", t: t}
				}
				if t == left.t {
					if right == t+"{}" {
						return expr{c: left.c, t: t}
					}
					return expr{c: left.c + ".OrOpt(" + right + ")", t: t}
				}
			}
			if left.t == Dyn {
				if t == Dyn {
					return expr{c: "rt.NullishOr(" + left.c + ", " + right + ")", t: Dyn}
				}
				if t == "string" || t == "float64" || t == "bool" {
					return expr{c: "rt.OptFrom[" + t + "](" + left.c + ").Or(" + right + ")", t: t}
				}
			}
			if hasPrefix(t, "*") && left.t == t {
				if right == "nil" {
					return expr{c: left.c, t: t}
				}
				if left.c == "nil" {
					return expr{c: right, t: t}
				}
				if rightExpr.t == t {
					return expr{c: "rt.PtrOr(" + left.c + ", " + right + ")", t: t}
				}
			}
		case ast.KindBarBarToken:
			if left.t == "string" && t == "string" {
				return expr{c: "rt.StrOr(" + left.c + ", " + right + ")", t: "string"}
			}
		}
	}
	makeTestAndKeep := func(lv expr, node *ast.Node) (string, string) {
		var test string
		switch kind {
		case ast.KindQuestionQuestionToken:
			switch {
			case nilable(lv.t) || e.plan.unionOf(lv.t) != nil:
				test = lv.c + " != nil"
			case func() bool { _, ok := isOptType(lv.t); return ok }():
				test = lv.c + ".Ok"
			case lv.t == Dyn:
				test = "!rt.IsNullish(" + lv.c + ")"
			default:
				test = "true"
			}
		case ast.KindBarBarToken:
			test = e.truthy(lv, node)
		default:
			test = negateCond(e.truthy(lv, node))
		}
		keep := e.coerce(lv, t, node)
		if kind == ast.KindAmpersandAmpersandToken && lv.t != t && nilable(lv.t) && lv.t != "*rt.BigInt" && e.plan.unionOf(lv.t) == nil {
			// A falsy object is nil (undefined): the result's undefined, not
			// the nil pointer converted to the result's type.
			if nilable(t) || e.plan.unionOf(t) != nil {
				keep = "nil"
			} else if _, ok := isOptType(t); ok {
				keep = t + "{}"
			}
		}
		return test, keep
	}

	var arms []logicalArm
	switch {
	case leftParts != nil && leftParts.op == kind && (leftParts.t == t || (kind != ast.KindAmpersandAmpersandToken && e.canCoerce(leftParts.t, t))):
		// Flatten left-associative chains: (a || b) || c -> [arm(a), arm(b)], right=c.
		coerceKeep := func(k string) string {
			if leftParts.t == t {
				return k
			}
			if innerOpt, ok := isOptType(leftParts.t); ok && innerOpt == t {
				if raw, ok := unwrapRtSome(k); ok {
					return raw
				}
			}
			return e.coerce(expr{c: k, t: leftParts.t}, t, be.Left)
		}
		arms = make([]logicalArm, 0, len(leftParts.arms)+1)
		for _, a := range leftParts.arms {
			arms = append(arms, logicalArm{heads: a.heads, keep: coerceKeep(a.keep)})
		}
		if !leftParts.rightIsZero {
			v := e.fresh("v")
			bind := v + " := " + leftParts.right + "; "
			if leftParts.rightNode != nil {
				if l := ast.SkipParentheses(leftParts.rightNode); ast.IsIdentifier(l) && isGoIdent(leftParts.right) {
					v, bind = leftParts.right, ""
				}
			}
			test, keep := makeTestAndKeep(expr{c: v, t: leftParts.t}, leftParts.rightNode)
			arms = append(arms, logicalArm{heads: []string{bind + test}, keep: keep})
		}
	case leftParts != nil && leftParts.op == ast.KindAmpersandAmpersandToken && kind == ast.KindBarBarToken && len(leftParts.arms) >= 1 && allSingleHead(leftParts.arms):
		// Flatten (a && b) || c: a && b is truthy iff a is truthy and b is truthy.
		heads := make([]string, 0, len(leftParts.arms)+1)
		for _, a := range leftParts.arms {
			heads = append(heads, negateLogicalHead(a.heads[0]))
		}
		v := e.fresh("v")
		bind := v + " := " + leftParts.right + "; "
		if leftParts.rightNode != nil {
			if l := ast.SkipParentheses(leftParts.rightNode); ast.IsIdentifier(l) && isGoIdent(leftParts.right) {
				v, bind = leftParts.right, ""
			}
		}
		test, keep := makeTestAndKeep(expr{c: v, t: leftParts.t}, leftParts.rightNode)
		heads = append(heads, bind+test)
		arms = []logicalArm{{heads: heads, keep: keep}}
	case leftParts != nil && leftParts.zeroRight && leftParts.op == 0 && len(leftParts.arms) == 1 && (kind == ast.KindQuestionQuestionToken || kind == ast.KindBarBarToken):
		// Flatten optional chain on LHS of ?? or ||: when any ?. fails,
		// the optional chain yields nullish/falsy and falls through to right.
		oc := leftParts.arms[0]
		if kind == ast.KindQuestionQuestionToken {
			if innerOpt, ok := isOptType(left.t); ok {
				if raw, ok := unwrapRtSome(oc.keep); ok {
					// rt.Some(raw) is always non-nullish: no extra .Ok check needed.
					arms = []logicalArm{{
						heads: append([]string(nil), oc.heads...),
						keep:  e.coerce(expr{c: raw, t: innerOpt}, t, be.Left),
					}}
					break
				}
			}
		}
		v := e.fresh("v")
		test, keep := makeTestAndKeep(expr{c: v, t: left.t}, be.Left)
		if test == "true" {
			arms = []logicalArm{{
				heads: append([]string(nil), oc.heads...),
				keep:  e.coerce(expr{c: oc.keep, t: left.t}, t, be.Left),
			}}
		} else {
			heads := append(append([]string(nil), oc.heads...), v+" := "+oc.keep+"; "+test)
			arms = []logicalArm{{heads: heads, keep: keep}}
		}
	default:
		v := e.fresh("v")
		bind := v + " := " + left.c + "; "
		if l := ast.SkipParentheses(be.Left); ast.IsIdentifier(l) && isGoIdent(left.c) {
			// A plain variable is tested and used as itself.
			v, bind = left.c, ""
		}
		test, keep := makeTestAndKeep(expr{c: v, t: left.t}, be.Left)
		arms = []logicalArm{{heads: []string{bind + test}, keep: keep}}
	}

	rightIsZero := false
	if kind == ast.KindQuestionQuestionToken && rightParts != nil && rightParts.zeroRight && rightParts.op == 0 && len(rightParts.arms) == 1 && rightParts.t == t {
		if _, ok := isOptType(t); ok {
			if _, isSome := unwrapRtSome(rightParts.arms[0].keep); isSome {
				// a ?? b?.c() where b?.c() returns rt.Some(raw): append as another arm.
				arms = append(arms, rightParts.arms[0])
				right = rightParts.right
				rightIsZero = true
			}
		}
	}

	// A statement writing this to a variable or returning it uses the parts
	// as if statements (assignLoweredParts, emitReturn).
	e.lastLogical = &logicalParts{
		node:        n,
		op:          kind,
		arms:        arms,
		right:       right,
		rightNode:   be.Right,
		t:           t,
		rightIsZero: rightIsZero,
	}
	return expr{c: formatLogicalIIFE(arms, right, t), t: t}
}

func allSingleHead(arms []logicalArm) bool {
	for _, a := range arms {
		if len(a.heads) != 1 {
			return false
		}
	}
	return true
}

func negateLogicalHead(h string) string {
	// Split optional `v := rhs; cond` at the top-level `; `.
	depth := 0
	var quote byte
	for i := 0; i+1 < len(h); i++ {
		ch := h[i]
		if quote != 0 {
			if quote != '`' && ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'', '`':
			quote = ch
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ';':
			if depth == 0 && h[i+1] == ' ' {
				return h[:i+2] + negateCond(h[i+2:])
			}
		}
	}
	return negateCond(h)
}

func unwrapRtSome(s string) (string, bool) {
	if !strings.HasPrefix(s, "rt.Some(") || !strings.HasSuffix(s, ")") {
		return "", false
	}
	if matchingClose(s, len("rt.Some")) != len(s)-1 {
		return "", false
	}
	return s[len("rt.Some(") : len(s)-1], true
}

func formatLogicalIIFE(arms []logicalArm, right, t string) string {
	var b strings.Builder
	b.WriteString("func() ")
	b.WriteString(t)
	b.WriteString(" { ")
	for _, arm := range arms {
		for _, h := range arm.heads {
			b.WriteString("if ")
			b.WriteString(h)
			b.WriteString(" { ")
		}
		b.WriteString("return ")
		b.WriteString(arm.keep)
		for range arm.heads {
			b.WriteString(" }")
		}
		b.WriteString("; ")
	}
	b.WriteString("return ")
	b.WriteString(right)
	b.WriteString(" }()")
	return b.String()
}

// logicalArm is one short-circuiting branch of a logical expression or optional
// chain: when every condition in heads holds, the expression evaluates to keep.
type logicalArm struct {
	heads []string
	keep  string
}

// logicalParts are the pieces of a &&, ||, ?? or optional-chain expression,
// each arm evaluated in order before falling through to right (all of type t).
type logicalParts struct {
	node      *ast.Node
	op        ast.Kind // KindBarBarToken, KindQuestionQuestionToken, KindAmpersandAmpersandToken, or 0 for optionalChain
	arms      []logicalArm
	right     string
	rightNode *ast.Node
	t         string
	// zeroRight: right is the type's undefined, a constant (a chain that
	// stops), so it may be written before the conditions.
	zeroRight bool
	// rightIsZero: for ?? where every arm is already verified non-nullish and
	// right is the zero value, so an enclosing ?? can skip right completely.
	rightIsZero bool
	// rawKeep/rawKeepT: pre-coercion inner expression for optionalChain,
	// used when an optional-chain call statement discards its result.
	rawKeep  string
	rawKeepT string
}

// dynUpdate is ++/-- on a dynamic value: a property or element of a dynamic
// object, or a variable of dynamic type. post selects the old value.
func (e *Emitter) dynUpdate(operand *ast.Node, target expr, op string, post bool) (string, bool) {
	if target.t != Dyn {
		return "", false
	}
	delta := "1"
	if op == "--" {
		delta = "-1"
	}
	operand = ast.SkipParentheses(operand)
	switch {
	case ast.IsPropertyAccessExpression(operand) && !ast.IsPrivateIdentifier(operand.Name()):
		obj := e.coerce(e.expr(operand.Expression()), Dyn, operand.Expression())
		return fmt.Sprintf("rt.IncProp(%s, %q, %s, %v)", obj, operand.Name().Text(), delta, post), true
	case ast.IsElementAccessExpression(operand):
		obj := e.coerce(e.expr(operand.Expression()), Dyn, operand.Expression())
		arg := operand.AsElementAccessExpression().ArgumentExpression
		return fmt.Sprintf("rt.IncIndex(%s, %s, %s, %v)", obj, e.coerce(e.expr(arg), Dyn, arg), delta, post), true
	case ast.IsIdentifier(operand) && isGoIdent(target.c):
		v := e.fresh("v")
		ret := v
		if !post {
			ret = v + " + " + delta
		}
		return "func() float64 { " + v + " := rt.ToNumber(" + target.c + "); " + target.c + " = " + v + " + " + delta + "; return " + ret + " }()", true
	}
	return "", false
}
