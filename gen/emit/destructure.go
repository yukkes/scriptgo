package emit

import (
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
)

// destructure binds the names of a binding pattern from the value src. The
// value is evaluated once into a temporary. declare is false for module-level
// bindings, which are package variables assigned in the module's init.
func (e *Emitter) destructure(pattern *ast.Node, src expr, declare bool) {
	bound := false
	hasInit := false
	shadowsSrc := false
	var scan func(pat *ast.Node)
	scan = func(pat *ast.Node) {
		for _, el := range pat.AsBindingPattern().Elements.Nodes {
			if ast.IsOmittedExpression(el) || el.Name() == nil {
				continue
			}
			bound = true
			if el.AsBindingElement().Initializer != nil {
				hasInit = true
			}
			nm := el.Name()
			if ast.IsBindingPattern(nm) {
				scan(nm)
			} else {
				goName := GoName(nm.Text())
				if top := e.plan.nameOf(el); top != "" {
					goName = top
				}
				if goName == src.c {
					shadowsSrc = true
				}
			}
		}
	}
	scan(pattern)
	// Reuse src directly when it is already a plain identifier (e.g. a
	// synthetic parameter `arg2` or an unshadowed local) and no initializer can
	// mutate it during destructuring.
	tmp := ""
	if bound && isGoIdent(src.c) && !shadowsSrc && (!hasInit || strings.HasPrefix(src.c, "arg")) {
		tmp = src.c
	} else {
		tmp = e.fresh("d")
		e.line("%s := %s", tmp, src.c)
		if !bound {
			// ({} = x): the value is evaluated for its effects only.
			e.line("_ = %s", tmp)
		}
	}
	value := expr{c: tmp, t: src.t}
	var seenKeys []string
	for i, el := range pattern.AsBindingPattern().Elements.Nodes {
		if ast.IsOmittedExpression(el) || el.Name() == nil {
			continue
		}
		be := el.AsBindingElement()
		var part expr
		if be.DotDotDotToken != nil {
			if ast.IsArrayBindingPattern(pattern) {
				if hasPrefix(value.t, "*rt.Array[") {
					part = expr{c: value.c + ".Slice(" + strconv.Itoa(i) + ".0)", t: value.t}
				} else {
					part = expr{c: "rt.NewArray(rt.IterValues(" + value.c + ")...).Slice(" + strconv.Itoa(i) + ".0)", t: "*rt.Array[rt.Value]"}
				}
			} else {
				part = e.objectRest(value, seenKeys, el)
			}
		} else if ast.IsObjectBindingPattern(pattern) {
			key := el.Name()
			if be.PropertyName != nil {
				key = be.PropertyName
			}
			if ast.IsComputedPropertyName(key) && ast.IsStringLiteralLike(key.Expression()) {
				key = key.Expression() // { ["resolution-mode"]: x }
			}
			if !ast.IsIdentifier(key) && !ast.IsStringLiteralLike(key) {
				e.fail(el, "computed key in a destructuring pattern")
			}
			seenKeys = append(seenKeys, key.Text())
			part = e.memberOf(value, key.Text(), pattern, el)
		} else {
			part = e.elementOf(value, i, be.Initializer != nil || e.missingElementLocal(el) || hasPrefix(e.paramType(el), "rt.Opt["), el)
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
		if e.missingElementLocal(el) {
			t = Dyn
		}
		goName := GoName(name.Text())
		if top := e.plan.nameOf(el); top != "" {
			goName = top
		} else if r := e.plan.localRenames[el]; r != "" {
			goName = r
		}
		v := e.coerce(part, t, el)
		if goName == "_" {
			e.line("_ = %s", v)
		} else if declare && !e.predeclared[el] {
			if e.canShortVarDecl(t, part, v) {
				e.line("%s := %s", goName, v)
			} else {
				e.line("var %s %s = %s", goName, t, v)
			}
			if e.unused(name) {
				e.line("_ = %s", goName)
			}
		} else {
			e.line("%s = %s", goName, v)
		}
	}
}

func (e *Emitter) objectRest(value expr, omit []string, el *ast.Node) expr {
	want := e.paramType(el)
	if dstSt, srcSt := e.plan.structOf(want), e.plan.structOf(value.t); dstSt != nil && srcSt != nil {
		var inits []string
		for _, f := range dstSt.fields {
			if sf, ok := srcSt.fieldMap[f.tsName]; ok {
				inits = append(inits, f.goName+": "+e.plan.convertFieldExpr(value.c+"."+sf.goName, sf.typ, f.typ))
			}
		}
		// The rest object keeps the source's property order (rt/keys.go).
		return expr{c: "rt.KeysFrom(&" + dstSt.name + "{" + strings.Join(inits, ", ") + "}, " + value.c + ")", t: want}
	}
	var quoted []string
	for _, k := range omit {
		quoted = append(quoted, strconv.Quote(k))
	}
	if hasPrefix(value.t, "*rt.Record[") {
		return expr{c: "rt.OmitRecord(" + value.c + ", " + strings.Join(quoted, ", ") + ")", t: value.t}
	}
	return expr{c: "rt.OmitObject(" + value.c + ", " + strings.Join(quoted, ", ") + ")", t: Dyn}
}

// memberOf reads a property of a destructured value.
func (e *Emitter) memberOf(value expr, key string, pattern, el *ast.Node) expr {
	switch {
	case e.plan.structOf(value.t) != nil:
		st := e.plan.structOf(value.t)
		if f, ok := st.fieldMap[key]; ok {
			return expr{c: value.c + "." + f.goName, t: f.typ}
		}
		return expr{c: "rt.GetProp(" + value.c + ", " + strconv.Quote(key) + ")", t: Dyn}
	case isClassPointer(value.t):
		if e.plan.isBoundType(value.t) != nil && !isWorkspaceType(value.t) {
			// An adapter type's field: its Go type is the adapter's.
			return expr{c: value.c + "." + GoExportName(key), t: Dyn}
		}
		s := e.c.GetPropertyOfType(e.typeOf(pattern), key)
		if s != nil && s.Flags&ast.SymbolFlagsGetAccessor != 0 {
			return expr{c: value.c + ".Get_" + key + "()", t: e.paramType(el)}
		}
		name := e.plan.memberGoName(key)
		if s != nil && len(s.Declarations) > 0 && e.plan.ws != nil {
			if owner := e.plan.ws.byFile[ast.GetSourceFileOfNode(s.Declarations[0])]; owner != nil {
				name = owner.memberGoName(key)
			}
		}
		return expr{c: value.c + "." + name, t: e.paramType(el)}
	case value.t == "*rt.SegmentData":
		f := map[string]string{"segment": "Segment", "index": "Index", "input": "Input", "isWordLike": "IsWordLike"}[key]
		t := map[string]string{"segment": "string", "index": "float64", "input": "string", "isWordLike": Dyn}[key]
		if f != "" {
			return expr{c: value.c + "." + f, t: t}
		}
	case hasPrefix(value.t, "*rt.Record["):
		return expr{c: value.c + ".Elem(" + strconv.Quote(key) + ")", t: Dyn}
	case value.t == "*rt.AbortController" && key == "signal":
		return expr{c: value.c + ".Signal", t: "*rt.AbortSignal"}
	}
	return expr{c: "rt.GetProp(" + value.c + ", " + strconv.Quote(key) + ")", t: Dyn}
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
	case func() bool { _, ok := isOptType(part.t); return ok }():
		test = "!" + v + ".Ok"
	default:
		// A typed value is never undefined.
		return part
	}
	keep := e.coerce(expr{c: v, t: part.t}, t, el)
	def := e.coerce(e.expr(init), t, init)
	return expr{c: "func() " + t + " { if " + v + " := " + part.c + "; !(" + test + ") { return " + keep + " }; return " + def + " }()", t: t}
}
