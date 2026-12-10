package emit

import (
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
)

// Dyn is the Go type of a value the generator holds dynamically.
const Dyn = "rt.Value"

var goReserved = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`break case chan const continue default defer else fallthrough for
		func go goto if import interface map package range return select struct switch type var
		any append bool cap close copy delete error false float64 int iota len make max min new nil
		panic print println real recover string true rt math strings main init`) {
		goReserved[w] = true
	}
}

// GoName is the Go identifier for a TypeScript name: `$` is not allowed in
// Go, and Go keywords and the predeclared names the output uses get a
// trailing underscore.
func GoName(name string) string {
	safe := strings.ReplaceAll(name, "$", "_S_")
	if strings.Trim(safe, "_") == "" && safe != "" {
		// Go's blank identifier cannot be read; a JS variable named _ can.
		// (_ is __, __ is ___, ...: one more underscore keeps them apart.)
		return safe + "_"
	}
	if goReserved[safe] {
		return safe + "_"
	}
	return safe
}

type typeMapper struct {
	c               *checker.Checker
	plan            *Plan
	classOf         func(*ast.Symbol) string
	classType       func(*ast.Symbol) string
	isLib           func(*ast.Symbol) bool
	onBoundUse      func(*BindingSpec)
	onFetchUse      func()
	eraseTypeParams bool
	inScopeTP       map[string]bool
	visiting        map[*checker.Type]bool
}

// enter marks t as being mapped by an anonymous-type branch (array, tuple,
// function signature) and reports false when t is already on the stack:
// such types can recurse without passing a named struct (type F = (x: F[]) =>
// void), and resolveStruct, which breaks struct cycles, never sees them.
func (m *typeMapper) enter(t *checker.Type) bool {
	if m.visiting[t] {
		return false
	}
	if m.visiting == nil {
		m.visiting = make(map[*checker.Type]bool)
	}
	m.visiting[t] = true
	return true
}

func (m *typeMapper) leave(t *checker.Type) { delete(m.visiting, t) }

// named runs a resolver that produces a named Go type (struct, union). Those
// break their own cycles, so a member may map an array or function type that
// is already on the anonymous-type stack (Node { children: Node[] }): the
// stack starts afresh inside.
func (m *typeMapper) named(resolve func() string) string {
	saved := m.visiting
	m.visiting = nil
	defer func() { m.visiting = saved }()
	return resolve()
}

// isOptType reports whether t is "rt.Opt[T]" and returns T.
func isOptType(t string) (string, bool) {
	if strings.HasPrefix(t, "rt.Opt[") && strings.HasSuffix(t, "]") {
		return t[len("rt.Opt[") : len(t)-1], true
	}
	return "", false
}

// brandedPrimitive returns the underlying primitive TypeFlags (StringLike,
// NumberLike, BooleanLike, or Void) when t is a branded-primitive intersection
// such as `string & { __brand: any }` or `void & { __brand: void }`, or 0.
// Every non-primitive constituent must be a pure object brand (no call or
// construct signatures).
func (m *typeMapper) brandedPrimitive(t *checker.Type) checker.TypeFlags {
	if !t.IsIntersection() {
		return 0
	}
	var prim checker.TypeFlags
	hasBrand := false
	for _, p := range t.Types() {
		f := p.Flags()
		switch {
		case f&checker.TypeFlagsStringLike != 0:
			if prim != 0 && prim != checker.TypeFlagsStringLike {
				return 0
			}
			prim = checker.TypeFlagsStringLike
		case f&checker.TypeFlagsNumberLike != 0:
			if prim != 0 && prim != checker.TypeFlagsNumberLike {
				return 0
			}
			prim = checker.TypeFlagsNumberLike
		case f&checker.TypeFlagsBooleanLike != 0:
			if prim != 0 && prim != checker.TypeFlagsBooleanLike {
				return 0
			}
			prim = checker.TypeFlagsBooleanLike
		case f&(checker.TypeFlagsVoid|checker.TypeFlagsUndefined) != 0:
			if prim != 0 && prim != checker.TypeFlagsVoid {
				return 0
			}
			prim = checker.TypeFlagsVoid
		case f&checker.TypeFlagsObject != 0:
			if len(m.c.GetSignaturesOfType(p, checker.SignatureKindCall)) != 0 ||
				len(m.c.GetSignaturesOfType(p, checker.SignatureKindConstruct)) != 0 {
				return 0
			}
			hasBrand = true
		default:
			return 0
		}
	}
	if !hasBrand {
		return 0
	}
	return prim
}

func (m *typeMapper) isNumber(t *checker.Type) bool {
	return t.Flags()&checker.TypeFlagsNumberLike != 0 || m.brandedPrimitive(t) == checker.TypeFlagsNumberLike
}
func (m *typeMapper) isString(t *checker.Type) bool {
	return t.Flags()&checker.TypeFlagsStringLike != 0 || m.brandedPrimitive(t) == checker.TypeFlagsStringLike
}
func (m *typeMapper) isBoolean(t *checker.Type) bool {
	return t.Flags()&checker.TypeFlagsBooleanLike != 0 || m.brandedPrimitive(t) == checker.TypeFlagsBooleanLike
}

// withoutNullish drops undefined and null from a union and reports whether
// either was present.
func (m *typeMapper) withoutNullish(t *checker.Type) (*checker.Type, bool) {
	if !t.IsUnion() {
		return t, false
	}
	var kept []*checker.Type
	for _, p := range t.Types() {
		if p.Flags()&checker.TypeFlagsNullable == 0 {
			kept = append(kept, p)
		}
	}
	nullish := len(kept) != len(t.Types())
	if len(kept) == 1 {
		return kept[0], nullish
	}
	if len(kept) > 1 {
		allBool := true
		for _, p := range kept {
			allBool = allBool && m.isBoolean(p)
		}
		if allBool {
			return m.c.GetBooleanType(), nullish
		}
	}
	return t, nullish
}

func (m *typeMapper) arrayElement(t *checker.Type) *checker.Type {
	if m.c.IsArrayType(t) {
		if args := m.c.GetTypeArguments(t); len(args) > 0 {
			return args[0]
		}
	}
	if s := t.Symbol(); s != nil && s.Name == "TemplateStringsArray" && m.isLib(s) {
		return m.c.GetStringType()
	}
	return nil
}

// arrayLikeMethod reports method as a member of t that comes from the
// built-in Array or ReadonlyArray (t extends or unions arrays).
func (m *typeMapper) arrayLikeMethod(t *checker.Type, method string) bool {
	p := m.c.GetPropertyOfType(t, method)
	if p == nil {
		return false
	}
	for _, d := range p.Declarations {
		if par := d.Parent; par != nil && ast.IsInterfaceDeclaration(par) {
			if n := par.Name().Text(); (n == "Array" || n == "ReadonlyArray") && ast.GetSourceFileOfNode(par).IsDeclarationFile {
				return true
			}
		}
	}
	return false
}

func (m *typeMapper) mapTypes(t *checker.Type) (*checker.Type, *checker.Type) {
	s := t.Symbol()
	if s == nil || s.Name != "Map" || !m.isLib(s) {
		return nil, nil
	}
	args := m.c.GetTypeArguments(t)
	if len(args) != 2 {
		return nil, nil
	}
	return args[0], args[1]
}

// className is the Go type name of the program class t instantiates, or "".
func (m *typeMapper) setElement(t *checker.Type) *checker.Type {
	s := t.Symbol()
	if s == nil || s.Name != "Set" || !m.isLib(s) {
		return nil
	}
	if args := m.c.GetTypeArguments(t); len(args) == 1 {
		return args[0]
	}
	return nil
}

func (m *typeMapper) promiseElement(t *checker.Type) *checker.Type {
	s := t.Symbol()
	if s == nil || s.Name != "Promise" || !m.isLib(s) {
		return nil
	}
	if args := m.c.GetTypeArguments(t); len(args) == 1 {
		return args[0]
	}
	return nil
}

func (m *typeMapper) generatorElement(t *checker.Type) (*checker.Type, bool) {
	s := t.Symbol()
	if s == nil || !m.isLib(s) {
		return nil, false
	}
	switch s.Name {
	case "Generator", "IterableIterator", "Iterator":
		if args := m.c.GetTypeArguments(t); len(args) >= 1 {
			return args[0], false
		}
	case "AsyncGenerator", "AsyncIterableIterator", "AsyncIterable", "AsyncIterator":
		if args := m.c.GetTypeArguments(t); len(args) >= 1 {
			return args[0], true
		}
	}
	return nil, false
}

// recordValue is V for a type made only of a string index signature, such
// as Record<string, V>; nil for any other type.
func (m *typeMapper) recordValue(t *checker.Type) *checker.Type {
	if t.Flags()&checker.TypeFlagsObject == 0 || len(m.c.GetPropertiesOfType(t)) != 0 ||
		len(m.c.GetSignaturesOfType(t, checker.SignatureKindCall)) != 0 {
		return nil
	}
	infos := m.c.GetIndexInfosOfType(t)
	if len(infos) != 1 || infos[0].KeyType().Flags()&checker.TypeFlagsString == 0 {
		return nil
	}
	return infos[0].ValueType()
}

func (m *typeMapper) className(t *checker.Type) string {
	s := t.Symbol()
	if s == nil || s.Flags&ast.SymbolFlagsClass == 0 {
		return ""
	}
	return m.classOf(s)
}

// goType maps a checker type to Go. "" means no value (void).
func (m *typeMapper) goType(t *checker.Type) string {
	if t == nil {
		return Dyn
	}
	switch {
	case t.Flags()&(checker.TypeFlagsVoid|checker.TypeFlagsNever) != 0:
		return ""
	case m.isNumber(t):
		return "float64"
	case m.isString(t):
		return "string"
	case m.isBoolean(t):
		return "bool"
	case t.Flags()&checker.TypeFlagsBigIntLike != 0:
		return "*rt.BigInt"
	}
	if m.plan != nil && !m.plan.isAccessorTarget(t) {
		if base := m.plan.modifierView(t); base != nil && base != t {
			// { -readonly [K in keyof T]: T[K] } (Mutable<T>, Readonly<T>)
			// has T's properties: T's struct.
			if m.enter(t) {
				bt := m.goType(base)
				m.leave(t)
				if strings.HasPrefix(bt, "*") && m.plan.structOf(bt) != nil {
					return bt
				}
			}
		}
	}
	if stripped, _ := m.withoutNullish(t); stripped != t {
		hasNull := false
		for _, p := range t.Types() {
			if p.Flags()&checker.TypeFlagsNull != 0 {
				hasNull = true
			}
		}
		inner := m.goType(stripped)
		if strings.HasPrefix(inner, "*") || strings.HasPrefix(inner, "func(") || isClassInterface(inner) || (m.plan != nil && m.plan.unionOf(inner) != nil) {
			return inner
		}
		if !hasNull && (inner == "float64" || inner == "string" || inner == "bool") {
			return "rt.Opt[" + inner + "]"
		}
		if !hasNull && strings.HasPrefix(inner, "rt.Opt[") {
			return inner
		}
		return Dyn
	}
	if t.IsUnion() {
		allBool, allStr, allNum := true, true, true
		hasUndef, hasNonUndef := false, false
		for _, p := range t.Types() {
			if p.Flags()&checker.TypeFlagsUndefined != 0 || m.brandedPrimitive(p) == checker.TypeFlagsVoid {
				hasUndef = true
				continue
			}
			hasNonUndef = true
			allBool = allBool && m.isBoolean(p)
			allStr = allStr && m.isString(p)
			allNum = allNum && m.isNumber(p)
		}
		if hasNonUndef {
			if hasUndef {
				switch {
				case allBool:
					return "rt.Opt[bool]"
				case allStr:
					return "rt.Opt[string]"
				case allNum:
					return "rt.Opt[float64]"
				}
			} else {
				switch {
				case allBool:
					return "bool"
				case allStr:
					return "string"
				case allNum:
					return "float64"
				}
			}
		}
		if m.plan != nil && interfaceFamilies {
			// A union of interfaces of one family (Identifier | StringLiteral)
			// is the family's one struct.
			if st := m.named(func() string { return m.plan.familyUnionStruct(t, m) }); st != "" {
				return "*" + st
			}
		}
		if m.plan != nil {
			if u := m.named(func() string { return m.plan.resolveDiscriminatedUnion(t, m) }); u != "" {
				return u
			}
		}
	}
	if t.IsIntersection() && m.plan != nil && interfaceFamilies {
		if st := m.named(func() string { return m.plan.familyMemberStruct(t, m) }); st != "" {
			return "*" + st
		}
	}
	if el := m.arrayElement(t); el != nil {
		if !m.enter(t) {
			return Dyn
		}
		defer m.leave(t)
		if m.selfReferencingFunc(el) {
			// An array of a function type that takes such arrays itself
			// (type F = (stack: F[]) => number): dynamic everywhere, so F
			// and F[] map the same however deep the mapping starts.
			return "*rt.Array[" + Dyn + "]"
		}
		et := m.goType(el)
		if et == "" {
			et = "rt.Void"
		}
		return "*rt.Array[" + et + "]"
	}
	if checker.IsTupleType(t) {
		if !m.enter(t) {
			return Dyn
		}
		defer m.leave(t)
		// A tuple is an array: of its elements' Go type when they share one.
		el := ""
		for i, a := range m.c.GetTypeArguments(t) {
			g := m.goType(a)
			if i == 0 {
				el = g
			} else if g != el {
				el = Dyn
			}
		}
		if el == "" {
			el = Dyn
		}
		return "*rt.Array[" + el + "]"
	}
	if v := m.recordValue(t); v != nil {
		vt := m.goType(v)
		if vt == "" {
			vt = Dyn
		}
		return "*rt.Record[" + vt + "]"
	}
	if el := m.promiseElement(t); el != nil {
		inner := m.goType(el)
		if inner == "" {
			inner = "rt.Void"
		}
		return "*rt.Promise[" + inner + "]"
	}
	if el, isAsync := m.generatorElement(t); el != nil {
		inner := m.goType(el)
		if inner == "" {
			inner = Dyn
		}
		if isAsync {
			return "*rt.AsyncGenerator[" + inner + "]"
		}
		return "*rt.Generator[" + inner + "]"
	}
	if el := m.setElement(t); el != nil {
		return "*rt.OrderedSet[" + orDyn(m.goType(el)) + "]"
	}
	if k, v := m.mapTypes(t); k != nil {
		// Map<never, never> (an always-empty map) holds dynamic values.
		return "*rt.OrderedMap[" + orDyn(m.goType(k)) + ", " + orDyn(m.goType(v)) + "]"
	}
	if cls := m.className(t); cls != "" {
		base := m.classType(t.Symbol())
		if d := m.plan.declarationOf(t.Symbol()); d != nil && len(m.plan.classTypeParams(d)) > 0 {
			tps := m.plan.classTypeParams(d)
			if t.ObjectFlags()&checker.ObjectFlagsReference != 0 {
				if ta := m.c.GetTypeArguments(t); len(ta) > 0 {
					args := make([]string, len(ta))
					for i, a := range ta {
						gt := m.goType(a)
						if gt == "" {
							gt = Dyn
						}
						args[i] = gt
					}
					return base + "[" + strings.Join(args, ", ") + "]"
				}
			}
			args := make([]string, len(tps))
			for i, tp := range tps {
				// The class's own type parameter, inside the class; elsewhere
				// (typeof C) it is unbound: dynamic.
				args[i] = GoName(tp.Name().Text())
				if !m.inScopeTP[args[i]] {
					args[i] = Dyn
				}
			}
			return base + "[" + strings.Join(args, ", ") + "]"
		}
		return base
	}
	// A class of another workspace package is that package's Go type; its
	// type arguments are mapped here, in the package that uses it.
	if m.plan != nil {
		if s := t.Symbol(); s != nil && s.Flags&ast.SymbolFlagsClass != 0 {
			if owner := m.plan.foreignOwner(t); owner != nil {
				if base := owner.classType(s); base != "" {
					base = m.plan.qualify(owner, base)
					if d := owner.declarationOf(s); d != nil && len(owner.classTypeParams(d)) > 0 {
						var args []string
						var ta []*checker.Type
						if t.ObjectFlags()&checker.ObjectFlagsReference != 0 {
							ta = m.c.GetTypeArguments(t)
						}
						for i := range owner.classTypeParams(d) {
							gt := Dyn
							if i < len(ta) {
								if g := m.goType(ta[i]); g != "" {
									gt = g
								}
							}
							args = append(args, gt)
						}
						base += "[" + strings.Join(args, ", ") + "]"
					}
					return base
				}
			}
		}
	}
	if m.plan != nil {
		if s := t.Symbol(); s != nil {
			if bi := m.plan.lookupBoundType(s); bi != nil {
				if m.onBoundUse != nil && !strings.HasPrefix(bi.goType, "*rt.") && !strings.HasPrefix(bi.goType, "rt.") {
					m.onBoundUse(bi.spec)
				}
				return bi.goType
			}
		}
	}
	if s := t.Symbol(); s != nil && m.isLib(s) {
		switch s.Name {
		case "Error", "TypeError", "RangeError", "SyntaxError", "EvalError", "ReferenceError", "URIError":
			return "*rt.Error"
		case "Date":
			return "*rt.Date"
		case "WeakRef":
			if ta := m.c.GetTypeArguments(t); len(ta) == 1 {
				el := m.goType(ta[0])
				if el == "" {
					el = Dyn
				}
				return "*rt.WeakRef[" + el + "]"
			}
			return "*rt.WeakRef[rt.Value]"
		case "WeakMap":
			if ta := m.c.GetTypeArguments(t); len(ta) == 2 {
				k, v := m.goType(ta[0]), m.goType(ta[1])
				if k == "" {
					k = Dyn
				}
				if v == "" {
					v = Dyn
				}
				return "*rt.WeakMap[" + k + ", " + v + "]"
			}
			return "*rt.WeakMap[rt.Value, rt.Value]"
		case "FinalizationRegistry":
			if ta := m.c.GetTypeArguments(t); len(ta) == 1 {
				el := m.goType(ta[0])
				if el == "" {
					el = Dyn
				}
				return "*rt.FinalizationRegistry[" + el + "]"
			}
			return "*rt.FinalizationRegistry[rt.Value]"
		case "RegExp":
			return "*rt.RegExp"
		case "Segmenter":
			return "*rt.Segmenter"
		case "Segments":
			return "*rt.Segments"
		case "SegmentData":
			return "*rt.SegmentData"
		case "AbortController":
			return "*rt.AbortController"
		case "AbortSignal":
			return "*rt.AbortSignal"
		case "Uint8Array", "Buffer", "ArrayBuffer":
			return "*rt.Bytes"
		case "SharedArrayBuffer":
			return "*rt.SharedArrayBuffer"
		case "Int32Array":
			return "*rt.Int32Array"
		case "Float32Array":
			return "*rt.Float32Array"
		case "Uint16Array":
			return "*rt.Uint16Array"
		case "Blob":
			return "*rt.Blob"
		case "WeakSet":
			if ta := m.c.GetTypeArguments(t); len(ta) == 1 {
				el := m.goType(ta[0])
				if el == "" {
					el = Dyn
				}
				return "*rt.WeakSet[" + el + "]"
			}
			return "*rt.WeakSet[rt.Value]"
		case "FormData":
			if m.onFetchUse != nil {
				m.onFetchUse()
			}
			return "*node_fetch.FormData"
		case "DataView":
			return "*rt.DataView"
		case "TextEncoder":
			return "*rt.TextEncoder"
		case "TextDecoder":
			return "*rt.TextDecoder"
		case "URL":
			if m.onBoundUse != nil && m.plan != nil && m.plan.nodeDefaults["url"] != nil {
				m.onBoundUse(m.plan.nodeDefaults["url"])
			}
			return "*node_url.URL"
		case "URLSearchParams":
			if m.onBoundUse != nil && m.plan != nil && m.plan.nodeDefaults["url"] != nil {
				m.onBoundUse(m.plan.nodeDefaults["url"])
			}
			return "*node_url.URLSearchParams"
		case "Headers":
			if m.onFetchUse != nil {
				m.onFetchUse()
			}
			return "*node_fetch.Headers"
		case "Response":
			if m.onFetchUse != nil {
				m.onFetchUse()
			}
			return "*node_fetch.Response"
		}
	}
	if t.Flags()&checker.TypeFlagsTypeParameter != 0 && t.Symbol() != nil {
		gn := GoName(t.Symbol().Name)
		if m.eraseTypeParams || !m.inScopeTP[gn] {
			if c := m.c.GetBaseConstraintOfType(t); c != nil && c != t {
				ct := m.goType(c)
				// An object constraint erases to a dynamic value: a struct of
				// the constraint's shape would drop the fields of the actual
				// type argument (T extends Options, called with a subtype).
				if m.plan != nil && (m.plan.structOf(ct) != nil || m.plan.unionOf(ct) != nil) {
					return Dyn
				}
				return ct
			}
			return Dyn
		}
		return gn
	}
	sigs := m.c.GetSignaturesOfType(t, checker.SignatureKindCall)
	if len(sigs) == 1 && len(m.c.GetPropertiesOfType(t)) == 0 && declaresThis(m.c, sigs[0]) {
		// A function that reads `this` (this: T) is called with a receiver
		// (f.call(obj, ...)): a Go func has no place for one, so the value
		// stays dynamic, where calls carry it.
		return Dyn
	}
	if len(sigs) == 1 && len(m.c.GetPropertiesOfType(t)) == 0 {
		if !m.enter(t) {
			return Dyn
		}
		defer m.leave(t)
		sig := sigs[0]
		savedErase := m.eraseTypeParams
		if len(sig.TypeParameters()) > 0 {
			m.eraseTypeParams = true
		}
		var params []string
		sigParams := sig.Parameters()
		for i, p := range sigParams {
			pt := m.goType(m.c.GetTypeOfSymbol(p))
			if pt == "" {
				pt = Dyn
			}
			// A rest parameter is a Go variadic, as in declared functions.
			if i == len(sigParams)-1 && sig.HasRestParameter() {
				if el, ok := strings.CutPrefix(pt, "*rt.Array["); ok {
					params = append(params, "..."+strings.TrimSuffix(el, "]"))
				} else {
					params = append(params, "..."+Dyn)
				}
				continue
			}
			// A parameter with a default may be omitted too (the function type
			// TypeScript infers for (a, b = x) => ... has b optional).
			// (A default the caller fills in is a plain parameter, as in the
			// function's own Go signature.)
			defaulted := p.ValueDeclaration != nil && ast.IsParameterDeclaration(p.ValueDeclaration) && p.ValueDeclaration.Initializer() != nil &&
				m.plan != nil && !m.plan.callerSafeDefault(p.ValueDeclaration.Initializer())
			if (p.Flags&ast.SymbolFlagsOptional != 0 || defaulted) && (pt == "float64" || pt == "string" || pt == "bool") {
				pt = "rt.Opt[" + pt + "]"
			}
			params = append(params, pt)
		}
		ret := m.goType(m.c.GetReturnTypeOfSignature(sig))
		m.eraseTypeParams = savedErase
		if ret != "" {
			ret = " " + ret
		}
		return "func(" + strings.Join(params, ", ") + ")" + ret
	}
	if s := t.Symbol(); s != nil && s.Flags&ast.SymbolFlagsClass != 0 && !m.isLib(s) {
		// A function-scoped local class (not in plan.classes) is represented dynamically.
		return Dyn
	}
	if m.plan != nil {
		if st := m.named(func() string { return m.plan.resolveStruct(t, m) }); st != "" {
			return "*" + st
		}
	}
	return Dyn
}

// declaresThis reports whether sig declares a `this` parameter of a type
// other than void.
func declaresThis(c *checker.Checker, sig *checker.Signature) bool {
	tp := sig.ThisParameter()
	if tp == nil {
		return false
	}
	t := c.GetTypeOfSymbol(tp)
	return t != nil && t.Flags()&checker.TypeFlagsVoid == 0
}

// selfReferencingFunc reports whether t is a function type whose parameter
// or return types (through arrays, unions and other function types) contain
// t itself.
func (m *typeMapper) selfReferencingFunc(t *checker.Type) bool {
	sigs := m.c.GetSignaturesOfType(t, checker.SignatureKindCall)
	if len(sigs) == 0 || t.Flags()&checker.TypeFlagsObject == 0 {
		return false
	}
	seen := map[*checker.Type]bool{}
	var reaches func(x *checker.Type, depth int) bool
	reaches = func(x *checker.Type, depth int) bool {
		if x == nil || depth > 6 {
			return false
		}
		if x == t {
			return true
		}
		if seen[x] {
			return false
		}
		seen[x] = true
		if x.Flags()&checker.TypeFlagsUnion != 0 {
			for _, u := range x.Types() {
				if reaches(u, depth+1) {
					return true
				}
			}
			return false
		}
		if el := m.arrayElement(x); el != nil {
			return reaches(el, depth+1)
		}
		if x.Flags()&checker.TypeFlagsObject == 0 {
			return false
		}
		for _, sig := range m.c.GetSignaturesOfType(x, checker.SignatureKindCall) {
			for _, p := range sig.Parameters() {
				if reaches(m.c.GetTypeOfSymbol(p), depth+1) {
					return true
				}
			}
			if reaches(m.c.GetReturnTypeOfSignature(sig), depth+1) {
				return true
			}
		}
		return false
	}
	for _, sig := range sigs {
		for _, p := range sig.Parameters() {
			if reaches(m.c.GetTypeOfSymbol(p), 0) {
				return true
			}
		}
	}
	return false
}
