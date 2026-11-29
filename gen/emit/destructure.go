package emit

import (
	"strconv"

	"github.com/microsoft/typescript-go/internal/ast"
)

// destructure binds the names of a binding pattern from the value src. The
// value is evaluated once into a temporary. declare is false for module-level
// bindings, which are package variables assigned in the module's init.
func (e *Emitter) destructure(pattern *ast.Node, src expr, declare bool) {
	tmp := e.fresh("d")
	e.line("%s := %s", tmp, src.c)
	e.line("_ = %s", tmp)
	value := expr{c: tmp, t: src.t}
	for i, el := range pattern.AsBindingPattern().Elements.Nodes {
		if ast.IsOmittedExpression(el) || el.Name() == nil {
			continue
		}
		be := el.AsBindingElement()
		if be.DotDotDotToken != nil {
			e.fail(el, "rest element in a destructuring pattern")
		}
		var part expr
		if ast.IsObjectBindingPattern(pattern) {
			key := el.Name()
			if be.PropertyName != nil {
				key = be.PropertyName
			}
			if !ast.IsIdentifier(key) && !ast.IsStringLiteral(key) {
				e.fail(el, "computed key in a destructuring pattern")
			}
			part = e.memberOf(value, key.Text(), pattern, el)
		} else {
			part = e.elementOf(value, i, be.Initializer != nil, el)
		}
		if be.Initializer != nil {
			part = e.withDefault(part, be.Initializer, el)
		}
		name := el.Name()
		if ast.IsBindingPattern(name) {
			e.destructure(name, part, declare)
			continue
		}
		t := e.paramType(el)
		goName := GoName(name.Text())
		if top := e.plan.nameOf(el); top != "" {
			goName = top
		}
		v := e.coerce(part, t, el)
		if declare {
			e.line("var %s %s = %s", goName, t, v)
			if e.unused(name) {
				e.line("_ = %s", goName)
			}
		} else {
			e.line("%s = %s", goName, v)
		}
	}
}

// memberOf reads a property of a destructured value.
func (e *Emitter) memberOf(value expr, key string, pattern, el *ast.Node) expr {
	switch {
	case isClassPointer(value.t):
		s := e.c.GetPropertyOfType(e.typeOf(pattern), key)
		if s != nil && s.Flags&ast.SymbolFlagsGetAccessor != 0 {
			return expr{c: value.c + ".get_" + key + "()", t: e.paramType(el)}
		}
		return expr{c: value.c + "." + GoName(key), t: e.paramType(el)}
	case value.t == "*rt.SegmentData":
		f := map[string]string{"segment": "Segment", "index": "Index", "input": "Input", "isWordLike": "IsWordLike"}[key]
		t := map[string]string{"segment": "string", "index": "float64", "input": "string", "isWordLike": Dyn}[key]
		if f != "" {
			return expr{c: value.c + "." + f, t: t}
		}
	case hasPrefix(value.t, "*rt.Record["):
		return expr{c: value.c + ".Elem(" + strconv.Quote(key) + ")", t: Dyn}
	case value.t == Dyn:
		return expr{c: "rt.GetProp(" + value.c + ", " + strconv.Quote(key) + ")", t: Dyn}
	}
	e.fail(el, "destructuring a property of "+value.t)
	return expr{}
}

// elementOf reads an element of a destructured array. With a default the
// read must see undefined past the end, not the zero value.
func (e *Emitter) elementOf(value expr, i int, hasDefault bool, el *ast.Node) expr {
	index := strconv.Itoa(i) + ".0"
	switch {
	case hasPrefix(value.t, "*rt.Array[") && hasDefault:
		return expr{c: "rt.ArrayElem(" + value.c + ", " + index + ")", t: Dyn}
	case hasPrefix(value.t, "*rt.Array["):
		return expr{c: value.c + ".At(" + index + ")", t: value.t[len("*rt.Array[") : len(value.t)-1]}
	case value.t == Dyn:
		return expr{c: "rt.GetIndex(" + value.c + ", " + index + ")", t: Dyn}
	}
	e.fail(el, "destructuring an element of "+value.t)
	return expr{}
}

// withDefault applies a binding's default when the value is undefined.
func (e *Emitter) withDefault(part expr, init, el *ast.Node) expr {
	t := e.paramType(el)
	v := e.fresh("v")
	var test string
	switch {
	case part.t == Dyn:
		test = "rt.IsUndefined(" + v + ")"
	case nilable(part.t):
		test = v + " == nil"
	default:
		// A typed value is never undefined.
		return part
	}
	keep := e.coerce(expr{c: v, t: part.t}, t, el)
	def := e.coerce(e.expr(init), t, init)
	return expr{c: "func() " + t + " { if " + v + " := " + part.c + "; !(" + test + ") { return " + keep + " }; return " + def + " }()", t: t}
}
