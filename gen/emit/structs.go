package emit

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
)

type structField struct {
	keyExpr  string // Go expression of a computed (symbol) key, if any
	tsName   string
	goName   string
	typ      string
	optional bool
	// keepsUndefined: an rt.Value field whose undefined value is still an
	// own property (only nil is absent), as for a property a constructor
	// sets to undefined.
	keepsUndefined bool
}

type structInfo struct {
	name string
	// doc is the source comment of the named type, as Go comment lines.
	doc      []string
	fields   []structField
	fieldMap map[string]structField
	// litOrder is the key order of the object literal that builds this
	// type with the most of its fields: JS objects keep insertion order,
	// so the fields are laid out (and serialized) in it.
	litOrder []string
	// lateOrder lists fields no literal sets in the order assignments to
	// them are first emitted: properties added later go after the
	// literal's, in the order the code adds them.
	lateOrder []string
	// ctorOrder lists the fields constructor functions assign to this, in
	// order; they come before lateOrder.
	ctorOrder []string
	// src is the owner package's struct when this is another workspace
	// package's struct seen from here (foreignStruct): its field order.
	src *structInfo
	// keyTouchConst maps TS field name -> Go const name for rt.KeyTouchAt / rt.KeyTouchHi.
	keyTouchConst map[string]string
	// needReqConst marks that xreq_<name> is referenced by rt.KeyTouchHi.
	needReqConst bool
	// ctorOrderChecks maps Go const name (xctor_<fn>_inOrder) -> declared field
	// names assigned in AST order by pure this-constructor <fn>.
	ctorOrderChecks map[string][]string
}

// finalFields is the field layout the struct is declared with, once all code
// is emitted (orderedFields depends on the literals the code builds).
func (st *structInfo) finalFields() []structField {
	if st.src == nil {
		return st.orderedFields()
	}
	var out []structField
	for _, f := range st.src.orderedFields() {
		out = append(out, st.fieldMap[f.tsName])
	}
	return out
}

// sameLayout reports whether *a converts to *b by a Go pointer conversion:
// the same field names and types in the same order (identical underlying
// struct types). Such a conversion keeps the object's identity, as a JS
// object passed as another interface type of the same shape is the same
// object.
func sameLayout(a, b *structInfo) bool {
	fa, fb := a.finalFields(), b.finalFields()
	if len(fa) != len(fb) {
		return false
	}
	for i := range fa {
		if fa[i].goName != fb[i].goName || fa[i].typ != fb[i].typ {
			return false
		}
	}
	return true
}

// noteCtorAssign records an assignment to field name of a constructor
// function's this.
func (st *structInfo) noteCtorAssign(name string) {
	if _, ok := st.fieldMap[name]; !ok {
		return
	}
	for _, k := range st.ctorOrder {
		if k == name {
			return
		}
	}
	st.ctorOrder = append(st.ctorOrder, name)
}

// noteAssign records an assignment to field name of an existing object.
func (st *structInfo) noteAssign(name string) {
	if _, ok := st.fieldMap[name]; !ok {
		return
	}
	for _, k := range st.lateOrder {
		if k == name {
			return
		}
	}
	st.lateOrder = append(st.lateOrder, name)
}

// litKeysVar returns the package variable holding an object literal's key
// order (rt.LitKeys), emitted with the types file.
func (p *Plan) litKeysVar(keys []string) string {
	name := fmt.Sprintf("xlit_%d", p.litSeq)
	p.litSeq++
	p.litKeys = append(p.litKeys, fmt.Sprintf("var %s = rt.LitKeys{Names: %s}\n", name, strconv.Quote(strings.Join(keys, "\x00"))))
	return "&" + name
}

// adaptCacheVar returns a new package variable caching one adapter site's
// last adapter (rt.Adapt), emitted with the types file.
func (p *Plan) adaptCacheVar() string {
	name := fmt.Sprintf("xadapt_%d", p.adaptSeq)
	p.adaptSeq++
	p.litKeys = append(p.litKeys, fmt.Sprintf("var %s rt.AdaptCache\n", name))
	return "&" + name
}

// namespaceVar returns the package variable holding namespace mod's object
// (one object per namespace, built on first use), emitted with the types
// file.
func (p *Plan) namespaceVar(mod *ast.Symbol) string {
	if v, ok := p.nsVars[mod]; ok {
		return v
	}
	if p.nsVars == nil {
		p.nsVars = map[*ast.Symbol]string{}
	}
	name := fmt.Sprintf("xns_%d", len(p.nsVars))
	p.nsVars[mod] = name
	p.litKeys = append(p.litKeys, fmt.Sprintf("var %s rt.Value\n", name))
	return name
}

// ctorFuncVar returns the package variable holding a top-level this-constructor's
// *rt.CtorFunc (emitted once in scriptgo_types.go).
func (p *Plan) ctorFuncVar(fnName, callFn, newFn string) string {
	vName := "xctorfn_" + localIdent(fnName)
	if p.ctorFuncVars[vName] {
		return vName
	}
	if p.ctorFuncVars == nil {
		p.ctorFuncVars = map[string]bool{}
	}
	p.ctorFuncVars[vName] = true
	p.litKeys = append(p.litKeys, fmt.Sprintf("var %s = &rt.CtorFunc{CallFn: %s, New: %s}\n", vName, callFn, newFn))
	return vName
}

// noteLiteralOrder records the key order of an object literal of st.
func (st *structInfo) noteLiteralOrder(keys []string) {
	n := 0
	for _, k := range keys {
		if _, ok := st.fieldMap[k]; ok {
			n++
		}
	}
	if n > len(st.litOrder) {
		st.litOrder = st.litOrder[:0:0]
		for _, k := range keys {
			if _, ok := st.fieldMap[k]; ok {
				st.litOrder = append(st.litOrder, k)
			}
		}
	}
}

// orderedFields is st.fields in literal order, the fields no literal sets
// after them in declaration order.
func (st *structInfo) orderedFields() []structField {
	if len(st.litOrder) == 0 && len(st.lateOrder) == 0 && len(st.ctorOrder) == 0 {
		return st.fields
	}
	out := make([]structField, 0, len(st.fields))
	seen := map[string]bool{}
	first, second := st.litOrder, st.ctorOrder
	if len(st.ctorOrder) > len(st.litOrder) {
		first, second = st.ctorOrder, st.litOrder
	}
	for _, k := range append(append(append([]string(nil), first...), second...), st.lateOrder...) {
		if seen[k] {
			continue
		}
		out = append(out, st.fieldMap[k])
		seen[k] = true
	}
	for _, f := range st.fields {
		if !seen[f.tsName] {
			out = append(out, f)
		}
	}
	return out
}

// fieldGoName turns a JS property name into a valid Go struct field name.
func fieldGoName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	s := b.String()
	if s == "" || s == "_" || (s[0] >= '0' && s[0] <= '9') {
		s = "f_" + s
	}
	return GoName(s)
}

// collectImplementedInterfaces records every interface that a program class
// implements, so those interfaces are not turned into concrete structs.
func (p *Plan) collectImplementedInterfaces() {
	for decl := range p.classes {
		clauses := decl.AsClassDeclaration().HeritageClauses
		if clauses == nil {
			continue
		}
		for _, h := range clauses.Nodes {
			hc := h.AsHeritageClause()
			if hc.Token != ast.KindImplementsKeyword {
				continue
			}
			for _, tn := range hc.Types.Nodes {
				if sym := p.c.GetSymbolAtLocation(tn.Expression()); sym != nil {
					if sym.Flags&ast.SymbolFlagsAlias != 0 {
						if t := p.c.GetAliasedSymbol(sym); t != nil {
							sym = t
						}
					}
					p.implemented[sym] = true
				}
			}
		}
	}
}

// structOf returns the structInfo if t is "*<StructName>" for a generated struct.
func (p *Plan) structOf(t string) *structInfo {
	if !strings.HasPrefix(t, "*") {
		return nil
	}
	if st := p.structs[t[1:]]; st != nil {
		return st
	}
	return p.foreignStruct(t[1:])
}

// resolveStruct maps a plain TypeScript object/interface type to a generated
// Go struct name, or "" if the type should not be a struct.
func (p *Plan) resolveStruct(t *checker.Type, m *typeMapper) string {
	if t == nil || t.Flags()&checker.TypeFlagsObject == 0 {
		return ""
	}
	if p.isPredShape(t) || p.isAccessorTarget(t) {
		return ""
	}
	// A type another workspace package declares is that package's struct.
	if owner := p.foreignOwner(t); owner != nil {
		if name := p.delegate(owner, func(o *Plan) string { return o.resolveStruct(t, o.mapper()) }); name != "" {
			return name
		}
	}
	// An npm package's declared shapes stay dynamic: its runtime values come
	// from a Go adapter (or JSON), whose Go types the generator does not
	// know, and .d.ts shapes are not guaranteed to match runtime values.
	if s := typeOwnerSymbol(t); s != nil && p.declaredInPackage(s) {
		return ""
	}
	// The type of imported JSON data (keys are data, not a fixed shape).
	if s := t.Symbol(); s != nil && len(s.Declarations) > 0 {
		if f := ast.GetSourceFileOfNode(s.Declarations[0]); f != nil && strings.HasSuffix(f.FileName(), ".json") {
			return ""
		}
	}
	if len(p.c.GetSignaturesOfType(t, checker.SignatureKindCall)) > 0 ||
		len(p.c.GetSignaturesOfType(t, checker.SignatureKindConstruct)) > 0 ||
		len(p.c.GetIndexInfosOfType(t)) > 0 {
		return ""
	}
	if s := t.Symbol(); s != nil {
		if s.Flags&ast.SymbolFlagsClass != 0 || m.isLib(s) || p.implemented[s] {
			return ""
		}
	}
	props := p.c.GetPropertiesOfType(t)
	if len(props) == 0 {
		return ""
	}
	methodCount, reqMethodCount := 0, 0
	for _, prop := range props {
		if strings.HasPrefix(prop.Name, "__@") {
			return ""
		}
		if m.isLib(prop) {
			return ""
		}
		if prop.Flags&ast.SymbolFlagsMethod != 0 ||
			(prop.ValueDeclaration != nil && prop.ValueDeclaration.Kind == ast.KindMethodSignature) {
			methodCount++
			if prop.Flags&ast.SymbolFlagsOptional == 0 {
				reqMethodCount++
			}
		}
	}

	// A named interface or type alias of the program is one Go struct. A
	// generic one is erased to a single struct over its declared members (type
	// parameters become their constraints) instead of one struct per
	// instantiation: one type, one set of methods, whatever the type arguments.
	var namedSym *ast.Symbol
	generic := false
	// A type alias that only names an instantiation of a program interface
	// (type Env = Environment<A, B>) is that interface: one struct, so a
	// value converted between the two names stays one object.
	aliasOfInterface := false
	if al := t.Alias(); al != nil && al.Symbol() != nil {
		if d := p.declarationOf(al.Symbol()); d != nil && ast.IsTypeAliasDeclaration(d) && d.Type() != nil && ast.IsTypeReferenceNode(d.Type()) {
			if s := t.Symbol(); s != nil && !m.isLib(s) {
				if id := p.declarationOf(s); id != nil && ast.IsInterfaceDeclaration(id) && p.byFile[ast.GetSourceFileOfNode(id)] != nil {
					aliasOfInterface = true
				}
			}
		}
	}
	if al := t.Alias(); !aliasOfInterface && al != nil && al.Symbol() != nil && !m.isLib(al.Symbol()) {
		if d := p.declarationOf(al.Symbol()); d != nil && ast.IsTypeAliasDeclaration(d) && p.byFile[ast.GetSourceFileOfNode(d)] != nil {
			namedSym = al.Symbol()
			generic = len(d.TypeParameters()) > 0
		}
	} else if s := t.Symbol(); s != nil && !m.isLib(s) {
		if d := p.declarationOf(s); d != nil && ast.IsInterfaceDeclaration(d) && p.byFile[ast.GetSourceFileOfNode(d)] != nil {
			namedSym = s
			generic = len(d.TypeParameters()) > 0
		}
	}

	if methodCount > 0 {
		// Method-bearing named interfaces (e.g. Scanner, BaseNodeFactory, TypeChecker)
		// become typed Go structs with direct function fields, eliminating dynamic
		// rt.CallMethod map lookups on every method call. Keep anonymous shapes,
		// generic interfaces, class-implemented interfaces, multi-interface families,
		// and small/data-heavy structural view interfaces (e.g. SourceFileLike,
		// SourceMapSource, HasCurrentDirectory) dynamic so passing larger structs
		// never allocates a copy or drops mutations.
		if !methodStructs || namedSym == nil || generic || p.implemented[namedSym] ||
			methodCount < 2 || reqMethodCount == 0 || methodCount < len(props)-methodCount {
			return ""
		}
		if interfaceFamilies {
			if p.familyRoot(namedSym) != namedSym || len(p.getFamilyMembers(namedSym)) > 1 {
				return ""
			}
		}
	}
	if namedSym != nil && interfaceFamilies {
		if root := p.familyRoot(namedSym); root != namedSym {
			return p.resolveStruct(p.c.GetDeclaredTypeOfSymbol(root), m)
		}
	}
	if namedSym != nil {
		if name, ok := p.structBySym[namedSym]; ok {
			return name
		}
		if generic {
			// Erasure needs members that do not depend on the type arguments.
			// A generic mapped type ({ [K in keyof T]: ... }) has a different
			// set of keys per instantiation: it stays a dynamic object.
			dt := p.c.GetDeclaredTypeOfSymbol(namedSym)
			if dt == nil {
				return ""
			}
			dp := p.c.GetPropertiesOfType(dt)
			if len(dp) == 0 {
				return ""
			}
			props = dp
		}
		name := p.allocStructName(namedSym)
		st := &structInfo{name: name, fieldMap: map[string]structField{}, doc: sourceDoc(p.declarationOf(namedSym))}
		p.structBySym[namedSym] = name
		p.structs[name] = st
		p.structOrder = append(p.structOrder, name)
		p.populateStruct(st, props, m)
		if interfaceFamilies {
			p.addFamilyFields(namedSym, st, m)
		}
		if !generic {
			p.structTypes[name] = t
			key := shapeKey(st.fields)
			p.namedShapes[key] = append(p.namedShapes[key], shapeCand{name, t})
		}
		return name
	}

	// Guard against recursive anonymous object types.
	if p.resolving[t] {
		return ""
	}
	p.resolving[t] = true
	defer delete(p.resolving, t)

	if name := p.spreadCopyStruct(t, m); name != "" {
		return name
	}
	if name := p.paramSuperStruct(t, props, m); name != "" {
		return name
	}
	fields := p.buildFields(props, m)
	key := shapeKey(fields)
	if name := p.sharedShape(key, t); name != "" {
		return name
	}
	if name, ok := p.structByShape[key]; ok {
		return name
	}
	name := p.anonTypeName(t, "Obj")
	st := &structInfo{name: name, fields: fields, fieldMap: map[string]structField{}}
	for _, f := range fields {
		st.fieldMap[f.tsName] = f
	}
	p.structByShape[key] = name
	p.structTypes[name] = t
	p.structs[name] = st
	p.structOrder = append(p.structOrder, name)
	return name
}

type shapeCand struct {
	name string
	t    *checker.Type
}

// sharedShape is the Go struct an anonymous object type t of shape key is: a
// named struct of this package, or a struct of an earlier workspace package,
// whose TypeScript type is the same as t (mutually assignable: a different
// literal type, such as a union tag, keeps them apart even where the Go
// fields agree). A JS object passed between such types is one object;
// sharing the Go type keeps it one (no conversion copies it), and declares
// the struct once.
func (p *Plan) sharedShape(key string, t *checker.Type) string {
	if name, ok := p.sharedByType[t]; ok {
		return name
	}
	name := p.findSharedShape(key, t)
	p.sharedByType[t] = name
	return name
}

func (p *Plan) findSharedShape(key string, t *checker.Type) string {
	if p.ws != nil {
		for _, o := range p.ws.plans[:p.wsIndex] {
			if !o.Exported || o.tests {
				continue
			}
			for ; p.shapeScan[o] < len(o.structOrder); p.shapeScan[o]++ {
				local := o.structOrder[p.shapeScan[o]]
				ot := o.structTypes[local]
				if ot == nil {
					continue
				}
				qn := o.wsAlias + "." + local
				if st := p.foreignStruct(qn); st != nil {
					k := shapeKey(st.fields)
					p.namedShapes[k] = append(p.namedShapes[k], shapeCand{qn, ot})
				}
			}
		}
	}
	for _, c := range p.namedShapes[key] {
		if c.t == t || p.c.IsTypeAssignableTo(t, c.t) && p.c.IsTypeAssignableTo(c.t, t) {
			return c.name
		}
	}
	return ""
}

func (p *Plan) allocStructName(sym *ast.Symbol) string {
	d := p.declarationOf(sym)
	base := GoName(sym.Name)
	if p.Exported {
		base = GoExportName(sym.Name)
	}
	if !p.usedNames[base] {
		p.usedNames[base] = true
		return base
	}
	stem := "t"
	if f := ast.GetSourceFileOfNode(d); f != nil {
		if mod := p.byFile[f]; mod != nil {
			stem = mod.Stem
		}
	}
	name := stem + "_" + sym.Name
	if p.Exported {
		name = GoExportName(stem) + "_" + sym.Name
	}
	for p.usedNames[name] {
		name += "_"
	}
	p.usedNames[name] = true
	return name
}

func (p *Plan) populateStruct(st *structInfo, props []*ast.Symbol, m *typeMapper) {
	fields := p.buildFields(props, m)
	st.fields = fields
	for _, f := range fields {
		st.fieldMap[f.tsName] = f
	}
}

func (p *Plan) buildFields(props []*ast.Symbol, m *typeMapper) []structField {
	savedErase := m.eraseTypeParams
	m.eraseTypeParams = true
	defer func() { m.eraseTypeParams = savedErase }()
	used := map[string]int{}
	fields := make([]structField, 0, len(props))
	for _, prop := range props {
		pt := p.c.GetTypeOfSymbol(prop)
		ft := m.goType(pt)
		if ft == "" {
			ft = Dyn
		}
		opt := prop.Flags&ast.SymbolFlagsOptional != 0
		if opt && (ft == "float64" || ft == "string" || ft == "bool") {
			ft = "rt.Opt[" + ft + "]"
		}
		if opt && strings.HasPrefix(ft, "*") && hasNullMember(pt) {
			// `x?: T | null`: absent and null mean different things (a
			// nil pointer could hold only one of them).
			ft = Dyn
		}
		gn := fieldGoName(prop.Name)
		if p.Exported {
			gn = GoExportName(gn)
		}
		base := gn
		if used[base] > 0 {
			gn = fmt.Sprintf("%s_%d", base, used[base])
			for used[gn] > 0 {
				used[base]++
				gn = fmt.Sprintf("%s_%d", base, used[base])
			}
		}
		used[base]++
		used[gn]++
		fields = append(fields, structField{
			tsName:   prop.Name,
			goName:   gn,
			typ:      ft,
			optional: opt,
		})
	}
	return fields
}

func shapeKey(fields []structField) string {
	parts := make([]string, len(fields))
	for i, f := range fields {
		opt := ""
		if f.optional {
			opt = "?"
		}
		parts[i] = f.tsName + opt + ":" + f.typ
	}
	sort.Strings(parts)
	return strings.Join(parts, ";")
}

// structConv registers and returns the name of a conversion function from *from to *to.
func (p *Plan) structConv(from, to *structInfo) string {
	key := from.name + "->" + to.name
	if fn, ok := p.convNames[key]; ok {
		return fn
	}
	fn := "conv_" + localIdent(from.name) + "_to_" + localIdent(to.name)
	p.convNames[key] = fn
	p.convPairs[key] = [2]*structInfo{from, to}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("func %s(v *%s) *%s {\n", fn, from.name, to.name))
	b.WriteString("\tif v == nil {\n\t\treturn nil\n\t}\n")
	b.WriteString(fmt.Sprintf("\tout := &%s{\n", to.name))
	for _, tf := range to.fields {
		ff, ok := from.fieldMap[tf.tsName]
		if !ok {
			continue
		}
		val := p.convertFieldExpr("v."+ff.goName, ff.typ, tf.typ)
		b.WriteString(fmt.Sprintf("\t\t%s: %s,\n", tf.goName, val))
	}
	b.WriteString("\t\tX_hi: 0xffff,\n")
	b.WriteString("\t}\n")
	// The object keeps every property: fields only the source declares go
	// to the target's X_rest, and the source's undeclared properties are
	// given back to the target (to its fields where it declares them).
	same := len(from.fields) == len(to.fields)
	for _, tf := range to.fields {
		if _, ok := from.fieldMap[tf.tsName]; !ok {
			same = false
		}
	}
	if same {
		b.WriteString("\tout.X_rest = v.X_rest\n")
	} else {
		b.WriteString("\trt.CopyRest(v.X_rest, out)\n")
		for _, ff := range from.fields {
			if _, ok := to.fieldMap[ff.tsName]; ok {
				continue
			}
			val := "v." + ff.goName
			if ff.keepsUndefined {
				b.WriteString(fmt.Sprintf("\tif %s != nil {\n\t\tout.X_rest = rt.RestPut(out.X_rest, %q, %s)\n\t}\n", val, ff.tsName, val))
				continue
			}
			if _, ok := isOptType(ff.typ); ok {
				val += ".OptValue()"
			}
			b.WriteString(fmt.Sprintf("\tout.X_rest = rt.RestPutDefined(out.X_rest, %q, %s)\n", ff.tsName, val))
		}
	}
	b.WriteString("\treturn rt.KeysFrom(out, v)\n}\n")
	p.convOrder = append(p.convOrder, key)
	p.convBodies[key] = b.String()
	return fn
}

// structConvShallow returns a field-only projection converter from *from to *to
// when every declared field of to exists on from and the target parameter only
// reads declared fields (never X_rest, X_keys, mutation, or object identity).
func (p *Plan) structConvShallow(from, to *structInfo) (string, bool) {
	if len(from.fields) <= len(to.fields) {
		return "", false
	}
	for _, tf := range to.fields {
		if _, ok := from.fieldMap[tf.tsName]; !ok {
			return "", false
		}
	}
	key := from.name + "->shallow->" + to.name
	if fn, ok := p.convNames[key]; ok {
		return fn, true
	}
	fn := "conv_" + localIdent(from.name) + "_to_" + localIdent(to.name) + "_shallow"
	p.convNames[key] = fn
	var b strings.Builder
	b.WriteString(fmt.Sprintf("func %s(v *%s) *%s {\n", fn, from.name, to.name))
	b.WriteString("\tif v == nil {\n\t\treturn nil\n\t}\n")
	b.WriteString(fmt.Sprintf("\treturn &%s{\n", to.name))
	for _, tf := range to.fields {
		ff := from.fieldMap[tf.tsName]
		val := p.convertFieldExpr("v."+ff.goName, ff.typ, tf.typ)
		b.WriteString(fmt.Sprintf("\t\t%s: %s,\n", tf.goName, val))
	}
	b.WriteString("\t\tX_hi: 0xffff,\n")
	b.WriteString("\t}\n}\n")
	p.convOrder = append(p.convOrder, key)
	p.convBodies[key] = b.String()
	return fn, true
}

// structFromDyn returns the expression converting a dynamic rt.Value to *to.
func (p *Plan) structFromDyn(to *structInfo) string {
	return "rt.AsStruct[*" + to.name + "]"
}

func (p *Plan) convertFieldExpr(src, fromType, toType string) string {
	if fromType == toType {
		return src
	}
	if hasPrefix(fromType, "*rt.Promise[") && hasPrefix(toType, "*rt.Promise[") {
		// A promise of one shape for a promise of another: converted when it
		// settles.
		from, to := fromType[len("*rt.Promise["):len(fromType)-1], toType[len("*rt.Promise["):len(toType)-1]
		if conv := p.convertFieldExpr("_x", from, to); conv != "_x" || from == Dyn || to == Dyn {
			if conv == "_x" {
				conv = "rt.As[" + to + "](_x)"
			}
			return "rt.Then(" + src + ", func(_x " + from + ") " + to + " { return " + conv + " })"
		}
	}
	if toType == "rt.Void" {
		return "func() rt.Void { _ = " + src + "; return rt.Void{} }()"
	}
	if fromType == "rt.Void" {
		return p.convertFieldExpr("rt.Value(rt.Undefined)", Dyn, toType)
	}
	if strings.HasPrefix(fromType, "*rt.Record[") && strings.HasPrefix(toType, "*rt.Record[") {
		fv, tv := fromType[len("*rt.Record["):len(fromType)-1], toType[len("*rt.Record["):len(toType)-1]
		return "rt.ConvertRecord[" + fv + ", " + tv + "](" + src + ", func(_v " + fv + ") " + tv + " { return " + p.convertFieldExpr("_v", fv, tv) + " })"
	}
	if strings.HasPrefix(fromType, "*rt.OrderedMap[") && strings.HasPrefix(toType, "*rt.OrderedMap[") {
		fa := splitTopLevel(fromType[len("*rt.OrderedMap[") : len(fromType)-1])
		ta := splitTopLevel(toType[len("*rt.OrderedMap[") : len(toType)-1])
		if len(fa) == 2 && len(ta) == 2 {
			fk, fv, tk, tv := strings.TrimSpace(fa[0]), strings.TrimSpace(fa[1]), strings.TrimSpace(ta[0]), strings.TrimSpace(ta[1])
			return "rt.ConvertMap[" + fk + ", " + fv + ", " + tk + ", " + tv + "](" + src + ", func(_k " + fk + ") " + tk + " { return " + p.convertFieldExpr("_k", fk, tk) + " }, func(_v " + fv + ") " + tv + " { return " + p.convertFieldExpr("_v", fv, tv) + " })"
		}
	}
	if strings.HasPrefix(fromType, "*rt.OrderedSet[") && strings.HasPrefix(toType, "*rt.OrderedSet[") {
		fe := fromType[len("*rt.OrderedSet[") : len(fromType)-1]
		te := toType[len("*rt.OrderedSet[") : len(toType)-1]
		return "rt.ConvertSet[" + fe + ", " + te + "](" + src + ")"
	}
	if toType == Dyn {
		if _, ok := isOptType(fromType); ok {
			return src + ".OptValue()"
		}
		return src
	}
	if inner, ok := isOptType(toType); ok {
		if fromType == inner {
			return "rt.Some(" + src + ")"
		}
		if fromType == Dyn {
			return "rt.OptFrom[" + inner + "](" + src + ")"
		}
	}
	if inner, ok := isOptType(fromType); ok && toType == inner {
		return src + ".V"
	}
	if fromSt, toSt := p.structOf(fromType), p.structOf(toType); fromSt != nil && toSt != nil {
		return p.structConv(fromSt, toSt) + "(" + src + ")"
	}
	if strings.HasPrefix(fromType, "*rt.Array[") && strings.HasPrefix(toType, "*rt.Array[") {
		fromEl := fromType[len("*rt.Array[") : len(fromType)-1]
		toEl := toType[len("*rt.Array[") : len(toType)-1]
		if toEl == Dyn {
			return "rt.ToValueArray(" + src + ")"
		}
		return "rt.Map(" + src + ", func(_e " + fromEl + ", _ float64) " + toEl + " { return " + p.convertFieldExpr("_e", fromEl, toEl) + " })"
	}
	if strings.HasPrefix(fromType, "func(") && strings.HasPrefix(toType, "func(") {
		fromP, fromR, ok1 := parseGoFuncSig(fromType)
		toP, toR, ok2 := parseGoFuncSig(toType)
		toVariadic := len(toP) > 0 && strings.HasPrefix(toP[len(toP)-1], "...")
		fromVariadic := len(fromP) > 0 && strings.HasPrefix(fromP[len(fromP)-1], "...")
		if ok1 && ok2 && (toVariadic || fromVariadic) {
			// Adapt across a variadic (rest parameter) boundary through the
			// arguments as a slice.
			var decls []string
			var all []string
			for i, tp := range toP {
				pn := fmt.Sprintf("_p%d", i)
				decls = append(decls, pn+" "+tp)
				if strings.HasPrefix(tp, "...") {
					all = append(all, "rt.ToValues("+pn+")...")
				} else {
					all = append(all, "rt.Value("+pn+")")
				}
			}
			argsExpr := "_args"
			pre := "_args := append([]rt.Value{}, " + strings.Join(all, ", ") + "); "
			if len(all) == 1 && strings.HasSuffix(all[0], "...") {
				pre = "_args := " + strings.TrimSuffix(all[0], "...") + "; "
			} else if len(all) == 0 {
				pre = "var _args []rt.Value; "
			}
			var callArgs []string
			for i, fp := range fromP {
				if strings.HasPrefix(fp, "...") {
					el := fp[3:]
					callArgs = append(callArgs, fmt.Sprintf("rt.RestOf(%s, %d, func(_v rt.Value) %s { return %s })...", argsExpr, i, el, p.convertFieldExpr("_v", Dyn, el)))
					break
				}
				callArgs = append(callArgs, p.convertFieldExpr(fmt.Sprintf("rt.ArgAt(%s, %d)", argsExpr, i), Dyn, fp))
			}
			call := "_fn(" + strings.Join(callArgs, ", ") + ")"
			var body string
			if toR == "" {
				body = call
			} else if fromR == "" {
				body = call + "; return " + zeroOf(toR)
			} else {
				body = "return " + p.convertFieldExpr(call, fromR, toR)
			}
			return "func(_fn " + fromType + ") " + toType + " { if _fn == nil { return nil }; return func(" + strings.Join(decls, ", ") + ")" + retSuffix(toR) + " { " + pre + body + " } }(" + src + ")"
		}
		if ok1 && ok2 && len(fromP) <= len(toP) {
			var decls, callArgs []string
			for i, tp := range toP {
				pn := fmt.Sprintf("_p%d", i)
				decls = append(decls, pn+" "+tp)
				if i < len(fromP) {
					callArgs = append(callArgs, p.convertFieldExpr(pn, tp, fromP[i]))
				}
			}
			call := "_fn(" + strings.Join(callArgs, ", ") + ")"
			var body string
			if toR == "" {
				body = call
			} else if fromR == "" {
				body = call + "; return " + zeroOf(toR)
			} else {
				body = "return " + p.convertFieldExpr(call, fromR, toR)
			}
			return "func(_fn " + fromType + ") " + toType + " { if _fn == nil { return nil }; return func(" + strings.Join(decls, ", ") + ")" + retSuffix(toR) + " { " + body + " } }(" + src + ")"
		}
	}
	if fromType != Dyn && toType != Dyn && fromType != toType && fromType != "" && toType != "" &&
		(p.unionOf(fromType) != nil || p.unionOf(toType) != nil || p.structOf(fromType) != nil || p.structOf(toType) != nil) {
		// Between a union and a struct (or two unions): through the dynamic
		// value, which carries the concrete variant.
		if u := p.unionOf(toType); u != nil {
			if st := p.structOf(fromType); st != nil {
				for _, v := range u.variants {
					if v == st {
						return src
					}
				}
			}
		}
		return p.convertFieldExpr("rt.Value("+src+")", Dyn, toType)
	}
	if fromType == Dyn {
		if toSt := p.structOf(toType); toSt != nil {
			return p.structFromDyn(toSt) + "(" + src + ")"
		}
		if u := p.unionOf(toType); u != nil {
			return p.unionFromDyn(u) + "(" + src + ")"
		}
		switch toType {
		case "float64":
			return "rt.ToNumber(" + src + ")"
		case "string":
			return "rt.ToString(" + src + ")"
		case "bool":
			return "rt.Truthy(" + src + ")"
		}
		if strings.HasPrefix(toType, "*rt.Array[") {
			el := toType[len("*rt.Array[") : len(toType)-1]
			return "rt.AsArray(" + src + ", " + dynConvFunc(p.convertFieldExpr("_v", Dyn, el), el) + ")"
		}
		if strings.HasPrefix(toType, "*rt.Record[") {
			vt := toType[len("*rt.Record[") : len(toType)-1]
			return "rt.RecordFromDyn(" + src + ", " + dynConvFunc(p.convertFieldExpr("_v", Dyn, vt), vt) + ")"
		}
		if nilable(toType) {
			return "rt.As[" + toType + "](" + src + ")"
		}
		return src + ".(" + toType + ")"
	}
	if fromType != "" && toType != "" && fromType != toType {
		dynSrc := "rt.Value(" + src + ")"
		if _, isOpt := isOptType(fromType); isOpt {
			dynSrc = src + ".OptValue()"
		}
		return p.convertFieldExpr(dynSrc, Dyn, toType)
	}
	return src
}

// structFieldRank orders generated struct fields so pointer-containing fields
// come first (shrinking Go GC ptrdata), followed by 8-byte scalars, then small
// scalars (eliminating alignment padding).
func structFieldRank(typ string) int {
	switch typ {
	case "float64", "rt.Opt[float64]", "int64", "uint64":
		return 1
	case "bool", "rt.Opt[bool]", "rt.Void":
		return 2
	default:
		return 0
	}
}

// EmitTypesFile returns the generated Go source for shared data structs,
// discriminated unions, structural conversion helpers, and (for library
// workspace packages) the exported Init() function, or "" if none exist.
func (p *Plan) EmitTypesFile() string {
	if len(p.structOrder) == 0 && len(p.unionOrder) == 0 && len(p.convOrder) == 0 && len(p.dynClassOrder) == 0 && len(p.litKeys) == 0 && !p.Exported {
		return ""
	}
	var body strings.Builder
	b := &body
	if p.Exported {
		b.WriteString("// Init initializes every module in this package once.\nfunc Init() {\n")
		for _, m := range p.Modules {
			b.WriteString("\t" + m.InitFunc + "()\n")
		}
		b.WriteString("}\n\n")
	}

	for _, name := range p.unionOrder {
		u := p.unions[name]
		b.WriteString(fmt.Sprintf("type %s interface {\n\tis%s()\n\t%s() string\n}\n\n", u.name, u.name, u.tagMethod))
		// Always register each union's dynamic converter so rt.structSetField /
		// rt.AsStruct can convert union-typed struct fields at run time.
		p.unionFromDyn(u)
	}

	for _, name := range p.structOrder {
		st := p.structs[name]
		st.fields = st.orderedFields()
		// Lay out Go struct fields pointer-first, then 8-byte scalars, then
		// small scalars, followed by X_hi uint16: minimizes GC ptrdata and
		// alignment padding while FieldOrder.GoIdx preserves JS key order.
		goOrder := make([]int, len(st.fields))
		for i := range st.fields {
			goOrder[i] = i
		}
		sort.SliceStable(goOrder, func(a, b int) bool {
			return structFieldRank(st.fields[goOrder[a]].typ) < structFieldRank(st.fields[goOrder[b]].typ)
		})
		reordered := false
		goIdx := make([]uint16, len(st.fields))
		for k, jsIdx := range goOrder {
			goIdx[jsIdx] = uint16(k)
			if jsIdx != k {
				reordered = true
			}
		}
		for _, l := range st.doc {
			b.WriteString(l + "\n")
		}
		b.WriteString(fmt.Sprintf("type %s struct {\n", st.name))
		b.WriteString("\tX_keys *rt.Keys   // property order when not the field order (rt/keys.go)\n")
		b.WriteString("\tX_rest *rt.Object // properties the type does not declare (rt/rest.go)\n")
		for _, jsIdx := range goOrder {
			f := st.fields[jsIdx]
			b.WriteString(fmt.Sprintf("\t%s %s\n", f.goName, f.typ))
			// Dynamic property reads (rt.GetProp via FieldOrder) box a
			// class-typed field into rt.Value, where its methods are called dynamically.
			p.markDynClass(f.typ)
		}
		b.WriteString("\tX_hi uint16 // conservative max optional field idx set when X_keys == nil\n")
		b.WriteString("}\n\n")
		var names []string
		hasOpt := false
		lastReqIdx := -1
		optBuf := make([]byte, len(st.fields))
		for i, f := range st.fields {
			names = append(names, f.tsName)
			if f.optional && f.keepsUndefined {
				optBuf[i] = '2'
				hasOpt = true
			} else if f.optional {
				optBuf[i] = '1'
				hasOpt = true
			} else {
				optBuf[i] = '0'
				if !strings.HasPrefix(f.tsName, "\xfe") {
					lastReqIdx = i
				}
			}
		}
		// Static data: no init code. InspectFields/GetField/SetField/AsStruct
		// are handled generically by rt via XKeys() + FieldOrder.
		orderVar := "xorder_" + localIdent(st.name)
		var foParts []string
		foParts = append(foParts, "Names: "+strconv.Quote(strings.Join(names, "\x00")))
		if hasOpt {
			foParts = append(foParts, "Opts: "+strconv.Quote(string(optBuf)))
		}
		if reordered {
			idxStrs := make([]string, len(goIdx))
			for i, gi := range goIdx {
				idxStrs[i] = strconv.Itoa(int(gi))
			}
			foParts = append(foParts, "GoIdx: []uint16{"+strings.Join(idxStrs, ", ")+"}")
		}
		b.WriteString(fmt.Sprintf("var %s = rt.FieldOrder{%s}\n\n", orderVar, strings.Join(foParts, ", ")))
		b.WriteString(fmt.Sprintf("func (s *%s) XKeys() (**rt.Keys, *rt.FieldOrder) { return &s.X_keys, &%s }\n\n", st.name, orderVar))
		if len(st.keyTouchConst) > 0 || st.needReqConst {
			b.WriteString("const (\n")
			if st.needReqConst {
				b.WriteString(fmt.Sprintf("\txreq_%s = %d\n", localIdent(st.name), lastReqIdx))
			}
			for i, f := range st.fields {
				if cName, ok := st.keyTouchConst[f.tsName]; ok {
					b.WriteString(fmt.Sprintf("\t%s = %d\n", cName, i))
				}
			}
			b.WriteString(")\n\n")
		}
		if len(st.ctorOrderChecks) > 0 {
			idxOf := make(map[string]int, len(st.fields))
			for i, f := range st.fields {
				idxOf[f.tsName] = i
			}
			cNames := make([]string, 0, len(st.ctorOrderChecks))
			for cName := range st.ctorOrderChecks {
				cNames = append(cNames, cName)
			}
			sort.Strings(cNames)
			b.WriteString("const (\n")
			for _, cName := range cNames {
				inOrder := true
				last := -1
				maxIdx := 0
				for _, fn := range st.ctorOrderChecks[cName] {
					idx, ok := idxOf[fn]
					if !ok || idx < last {
						inOrder = false
					}
					if ok {
						last = idx
						if idx > maxIdx {
							maxIdx = idx
						}
					}
				}
				if maxIdx > 0xffff {
					maxIdx = 0xffff
				}
				maxName := strings.TrimSuffix(cName, "_inOrder") + "_maxIdx"
				b.WriteString(fmt.Sprintf("\t%s = %v\n", cName, inOrder))
				b.WriteString(fmt.Sprintf("\t%s uint16 = %d\n", maxName, maxIdx))
			}
			b.WriteString(")\n\n")
		}

		// Union interface markers if this struct is a variant of any union.
		emittedTags := map[string]bool{}
		for _, u := range p.structUnions[st.name] {
			b.WriteString(fmt.Sprintf("func (s *%s) is%s() {}\n", st.name, u.name))
			if !emittedTags[u.tagMethod] {
				emittedTags[u.tagMethod] = true
				tf := st.fieldMap[u.tagProp]
				b.WriteString(fmt.Sprintf("func (s *%s) %s() string { return %s }\n", st.name, u.tagMethod, p.convertFieldExpr("s."+tf.goName, tf.typ, "string")))
			}
		}
		if len(p.structUnions[st.name]) > 0 {
			b.WriteString("\n")
		}
	}

	// Emit GetField/SetField/HasMethod/CallMethod ONLY for program classes that can enter rt.Value.
	classDeclByName := map[string]*ast.Node{}
	for decl, name := range p.classes {
		classDeclByName[name] = decl
	}
	for _, clsName := range p.dynClassOrder {
		rawFields, ok := p.classFields[clsName]
		if !ok {
			continue
		}
		// Deduplicate fields by tsName, keeping the most derived (last) declaration.
		lastIdx := map[string]int{}
		for i, f := range rawFields {
			lastIdx[f.tsName] = i
		}
		var fields []structField
		fieldSeen := map[string]bool{}
		for i, f := range rawFields {
			if lastIdx[f.tsName] == i {
				fields = append(fields, f)
				fieldSeen[f.tsName] = true
			}
		}
		// Deduplicate getters/setters, keeping derived.
		dedupAccessors := func(raw []structField) []structField {
			last := map[string]int{}
			for i, a := range raw {
				last[a.tsName] = i
			}
			var out []structField
			for i, a := range raw {
				if last[a.tsName] == i && !fieldSeen[a.tsName] {
					out = append(out, a)
				}
			}
			return out
		}
		getters := dedupAccessors(p.classGetters[clsName])
		setters := dedupAccessors(p.classSetters[clsName])

		// Deduplicate methods by tsName, keeping derived.
		rawMethods := p.classMethods[clsName]
		lastM := map[string]int{}
		for i, m := range rawMethods {
			lastM[m.tsName] = i
		}
		var methods []classMethodInfo
		for i, m := range rawMethods {
			if lastM[m.tsName] == i {
				methods = append(methods, m)
			}
		}
		// Members replaced at run time (hooks.go): methods read and written
		// through the instance's overrides, and a fake-able class's getters
		// written by the plain object it is made from.
		var hookedMethods []classMethodInfo
		hookedNames := map[string]bool{}
		if decl := classDeclByName[clsName]; decl != nil && p.classHooked(decl) {
			for _, m := range methods {
				// The method's own class emitted it with a hook (hooks.go, memberHook).
				if m.owner == nil || m.keyExpr != "" {
					continue
				}
				if hooked, _ := p.hookedMember(m.owner, m.tsName); hooked {
					hookedMethods = append(hookedMethods, m)
					hookedNames[m.tsName] = true
				}
			}
			if _, fake := p.hookedMember(decl, ""); fake {
				for _, g := range getters {
					hookedNames[g.tsName] = true
				}
			}
			for _, st := range setters {
				delete(hookedNames, st.tsName)
			}
		}
		b.WriteString(fmt.Sprintf("func (s *%s) GetField(name string) (rt.Value, bool) {\n\tswitch name {\n", clsName))
		for _, f := range fields {
			val := "s." + f.goName
			if _, ok := isOptType(f.typ); ok {
				val += ".OptValue()"
			}
			b.WriteString(fmt.Sprintf("\tcase %s:\n\t\treturn %s, true\n", fieldCaseKey(f), val))
		}
		for _, g := range getters {
			val := "s." + g.goName + "()"
			if _, ok := isOptType(g.typ); ok {
				val += ".OptValue()"
			}
			b.WriteString(fmt.Sprintf("\tcase %q:\n\t\treturn %s, true\n", g.tsName, val))
		}
		for _, m := range hookedMethods {
			b.WriteString(fmt.Sprintf("\tcase %q:\n\t\tif _f, ok := s.OverrideGet(%q); ok {\n\t\t\treturn _f, true\n\t\t}\n", m.tsName, m.tsName))
			b.WriteString(fmt.Sprintf("\t\treturn rt.Value(func(args ...rt.Value) rt.Value { _r, _ := s.callImpl(%q, args...); return _r }), true\n", m.tsName))
		}
		b.WriteString("\t}\n" + baseDelegate(p, clsName, "get") + "\treturn nil, false\n}\n\n")

		b.WriteString(fmt.Sprintf("func (s *%s) SetField(name string, v rt.Value) bool {\n\tswitch name {\n", clsName))
		for _, f := range fields {
			if strings.Contains(f.goName, ".") {
				// Inherited from a base, maybe generic: the field's own type.
				b.WriteString(fmt.Sprintf("\tcase %s:\n\t\trt.AssignAs(&s.%s, v)\n\t\treturn true\n", fieldCaseKey(f), f.goName))
				continue
			}
			conv := p.convertFieldExpr("v", Dyn, f.typ)
			b.WriteString(fmt.Sprintf("\tcase %s:\n\t\ts.%s = %s\n\t\treturn true\n", fieldCaseKey(f), f.goName, conv))
		}
		for _, st := range setters {
			conv := p.convertFieldExpr("v", Dyn, st.typ)
			b.WriteString(fmt.Sprintf("\tcase %q:\n\t\ts.%s(%s)\n\t\treturn true\n", st.tsName, st.goName, conv))
		}
		var overridable []string
		for name := range hookedNames {
			overridable = append(overridable, name)
		}
		sort.Strings(overridable)
		for _, name := range overridable {
			b.WriteString(fmt.Sprintf("\tcase %q:\n\t\ts.OverrideSet(%q, v)\n\t\treturn true\n", name, name))
		}
		b.WriteString("\t}\n" + baseDelegate(p, clsName, "set") + "\treturn false\n}\n\n")

		if len(methods) > 0 {
			b.WriteString(fmt.Sprintf("func (s *%s) HasMethod(name string) bool {\n\tswitch name {\n", clsName))
			var mnames []string
			for _, m := range methods {
				mnames = append(mnames, methodCaseKey(m))
			}
			b.WriteString("\tcase " + strings.Join(mnames, ", ") + ":\n\t\treturn true\n")
			b.WriteString("\t}\n" + baseDelegate(p, clsName, "has") + "\treturn false\n}\n\n")

			writeCall := func(m classMethodInfo, suffix string) {
				b.WriteString(fmt.Sprintf("\tcase %s:\n", methodCaseKey(m)))
				var callArgs []string
				variadic := false
				for i, pt := range m.paramTypes {
					if strings.HasPrefix(pt, "...") {
						variadic = true
						el := pt[3:]
						if el == Dyn {
							b.WriteString(fmt.Sprintf("\t\tvar _rest []rt.Value\n\t\tif len(args) > %d {\n\t\t\t_rest = args[%d:]\n\t\t}\n", i, i))
							callArgs = append(callArgs, "_rest...")
						} else {
							b.WriteString(fmt.Sprintf("\t\tvar _rest []%s\n\t\tfor _i := %d; _i < len(args); _i++ {\n\t\t\t_rest = append(_rest, %s)\n\t\t}\n", el, i, p.convertFieldExpr("args[_i]", Dyn, el)))
							callArgs = append(callArgs, "_rest...")
						}
						break
					}
					argVar := fmt.Sprintf("_a%d", i)
					b.WriteString(fmt.Sprintf("\t\tvar %s %s\n", argVar, pt))
					if pt == Dyn {
						b.WriteString(fmt.Sprintf("\t\t%s = rt.Undefined\n", argVar))
					}
					b.WriteString(fmt.Sprintf("\t\tif len(args) > %d {\n\t\t\t%s = %s\n\t\t}\n", i, argVar, p.convertFieldExpr(fmt.Sprintf("args[%d]", i), Dyn, pt)))
					callArgs = append(callArgs, argVar)
				}
				_ = variadic
				call := fmt.Sprintf("s.%s%s(%s)", m.goName, suffix, strings.Join(callArgs, ", "))
				if m.retType == "" {
					b.WriteString(fmt.Sprintf("\t\t%s\n\t\treturn rt.Undefined, true\n", call))
				} else if _, ok := isOptType(m.retType); ok {
					b.WriteString(fmt.Sprintf("\t\treturn %s.OptValue(), true\n", call))
				} else {
					b.WriteString(fmt.Sprintf("\t\treturn %s, true\n", call))
				}
			}
			b.WriteString(fmt.Sprintf("func (s *%s) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {\n\tswitch name {\n", clsName))
			for _, m := range methods {
				writeCall(m, "")
			}
			b.WriteString("\t}\n" + baseDelegate(p, clsName, "call") + "\treturn nil, false\n}\n\n")
			if len(hookedMethods) > 0 {
				// The replaced methods' own bodies, for the original a spy wraps.
				b.WriteString(fmt.Sprintf("func (s *%s) callImpl(name string, args ...rt.Value) (rt.Value, bool) {\n\tswitch name {\n", clsName))
				for _, m := range hookedMethods {
					writeCall(m, "_impl")
				}
				b.WriteString("\t}\n\treturn nil, false\n}\n\n")
			}
		}
	}

	for i := 0; i < len(p.convOrder); i++ {
		key := p.convOrder[i]
		if pair, ok := p.convPairs[key]; ok && sameLayout(pair[0], pair[1]) {
			// The same object as the other type: no copy.
			b.WriteString(fmt.Sprintf("func %s(v *%s) *%s { return (*%s)(v) }\n\n", p.convNames[key], pair[0].name, pair[1].name, pair[1].name))
			continue
		}
		b.WriteString(p.convBodies[key])
		b.WriteString("\n")
	}
	// Typed Go callbacks called with JS values (through reflection) convert
	// them with the same converters.
	var regs []string
	for _, key := range p.convOrder {
		if strings.HasPrefix(key, "dyn->") {
			regs = append(regs, "\trt.RegisterAs("+p.convNames[key]+")\n")
		}
	}
	if len(regs) > 0 {
		b.WriteString("func init() {\n" + strings.Join(regs, "") + "}\n\n")
	}
	for _, l := range p.litKeys {
		b.WriteString(l)
	}
	content := body.String()
	var imports []string
	if usesQualifier(content, "rt") {
		imports = append(imports, "\t\"scriptgo/rt\"")
	}
	var aliases []string
	for alias := range p.typesImports {
		aliases = append(aliases, alias)
	}
	sort.Strings(aliases)
	haveAlias := map[string]bool{"rt": true}
	for _, alias := range aliases {
		if usesQualifier(content, alias) {
			imports = append(imports, fmt.Sprintf("\t%s %q", alias, p.typesImports[alias]))
			haveAlias[alias] = true
		}
	}
	imports = append(imports, p.usedAliasImports(content, haveAlias)...)
	pkgName := p.PackageName
	if pkgName == "" {
		pkgName = "main"
	}
	if len(imports) == 0 {
		return "// Code generated by scriptgo. DO NOT EDIT.\n\npackage " + pkgName + "\n\n" + content
	}
	return "// Code generated by scriptgo. DO NOT EDIT.\n\npackage " + pkgName + "\n\nimport (\n" + strings.Join(imports, "\n") + "\n)\n\n" + content
}

type unionInfo struct {
	name      string
	tagProp   string
	tagMethod string
	variants  map[string]*structInfo // literal tag value -> variant struct
}

// markDynClass records that a program class may be boxed into rt.Value, so
// GetField/SetField should be emitted for it (and any derived subclasses).
func (p *Plan) markDynClass(goType string) {
	cls := ""
	switch {
	case isClassPointer(goType):
		cls = goType[1:]
	case isClassInterface(goType):
		cls = strings.TrimSuffix(goType, "Like")
	default:
		return
	}
	if alias, local, ok := strings.Cut(cls, "."); ok {
		if i := strings.IndexByte(local, '['); i > 0 {
			// A generic class has its own GetField/SetField.
			return
		}
		// A class of another workspace package: its owner emits the methods.
		if p.ws != nil {
			for _, o := range p.ws.plans {
				if o.wsAlias == alias {
					o.markDynClass("*" + local)
				}
			}
		}
		return
	}
	if p.structs[cls] != nil {
		return
	}
	add := func(name string) {
		if name != "" && !p.dynClasses[name] {
			p.dynClasses[name] = true
			p.dynClassOrder = append(p.dynClassOrder, name)
		}
	}
	add(cls)
	// Also mark subclasses if cls is a base class.
	// Subclasses in name order (p.classes is a map), so the output is the
	// same on every run and Go's build cache stays valid.
	var subs []string
	for decl, name := range p.classes {
		for b := p.base[decl]; b != nil; b = p.base[b] {
			if p.classes[b] == cls {
				subs = append(subs, name)
				break
			}
		}
	}
	sort.Strings(subs)
	for _, name := range subs {
		add(name)
	}
}

// resolveDiscriminatedUnion maps a union of object types that share a common
// string-literal discriminant property (e.g. `type: "text" | "tool"`) to a Go
// sealed interface implemented by each variant struct.
func (p *Plan) resolveDiscriminatedUnion(t *checker.Type, m *typeMapper) string {
	if !t.IsUnion() {
		return ""
	}
	members := t.Types()
	if len(members) < 2 {
		return ""
	}
	// A union alias another workspace package declares is that package's
	// union; so is an unnamed union all of whose members one earlier package
	// declares (that package already uses it, e.g. as an array element).
	var owner *Plan
	if al := t.Alias(); al != nil && al.Symbol() != nil {
		owner = p.foreignOwner(t)
	} else if p.ws != nil {
		for i, b := range members {
			o := p.foreignOwner(b)
			if o == nil || (i > 0 && o != owner) {
				owner = nil
				break
			}
			owner = o
		}
	}
	if owner != nil {
		if name := p.delegate(owner, func(o *Plan) string { return o.resolveDiscriminatedUnion(t, o.mapper()) }); name != "" {
			return name
		}
	}
	// Resolve every branch to a struct first. The union's marker methods are
	// declared on its variants, so every variant must be this package's own.
	branchStructs := make([]*structInfo, len(members))
	for i, b := range members {
		stName := p.resolveStruct(b, m)
		if stName == "" || p.structs[stName] == nil {
			return ""
		}
		branchStructs[i] = p.structs[stName]
	}
	// Find a candidate tag property present with distinct string literals across all branches.
	candidates := []string{"type", "kind", "role", "tag"}
	for _, f := range branchStructs[0].fields {
		candidates = append(candidates, f.tsName)
	}
	seenCand := map[string]bool{}
	tagProp := ""
	tagVals := make([]string, len(members))
	for _, cand := range candidates {
		if seenCand[cand] {
			continue
		}
		seenCand[cand] = true
		vals := map[string]bool{}
		ok := true
		for i, b := range members {
			prop := p.c.GetPropertyOfType(b, cand)
			if prop == nil {
				ok = false
				break
			}
			pt := p.c.GetTypeOfSymbol(prop)
			if pt == nil || !pt.IsStringLiteral() {
				ok = false
				break
			}
			s, isStr := pt.AsLiteralType().Value().(string)
			if !isStr || vals[s] {
				ok = false
				break
			}
			vals[s] = true
			tagVals[i] = s
		}
		if ok {
			tagProp = cand
			break
		}
	}
	if tagProp == "" {
		return ""
	}

	// Canonical key for deduplicating identical unions.
	var vNames []string
	for _, st := range branchStructs {
		vNames = append(vNames, st.name)
	}
	sort.Strings(vNames)
	key := tagProp + "|" + strings.Join(vNames, ",")
	if name, ok := p.unionByKey[key]; ok {
		return name
	}

	var name string
	if al := t.Alias(); al != nil && al.Symbol() != nil && len(al.TypeArguments()) == 0 && !m.isLib(al.Symbol()) && p.foreignOwner(t) == nil {
		name = p.allocStructName(al.Symbol())
	} else {
		p.anonSeq++
		name = fmt.Sprintf("Union%d", p.anonSeq)
		for p.usedNames[name] {
			p.anonSeq++
			name = fmt.Sprintf("Union%d", p.anonSeq)
		}
		p.usedNames[name] = true
	}

	u := &unionInfo{
		name:      name,
		tagProp:   tagProp,
		tagMethod: "Tag_" + fieldGoName(tagProp),
		variants:  map[string]*structInfo{},
	}
	for i, st := range branchStructs {
		u.variants[tagVals[i]] = st
		// Attach union to variant struct (avoid duplicates).
		dup := false
		for _, existing := range p.structUnions[st.name] {
			if existing.name == u.name {
				dup = true
				break
			}
		}
		if !dup {
			p.structUnions[st.name] = append(p.structUnions[st.name], u)
		}
	}
	p.unionByKey[key] = name
	p.unions[name] = u
	p.unionOrder = append(p.unionOrder, name)
	return name
}

// unionFromDyn registers a converter from rt.Value to a discriminated union interface.
func (p *Plan) unionFromDyn(u *unionInfo) string {
	key := "dyn->" + u.name
	if fn, ok := p.convNames[key]; ok {
		return fn
	}
	fn := "as_" + localIdent(u.name)
	p.convNames[key] = fn
	var tags []string
	for tag := range u.variants {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	var b strings.Builder
	b.WriteString(fmt.Sprintf("func %s(v rt.Value) %s {\n", fn, u.name))
	b.WriteString("\tif rt.IsNullish(v) {\n\t\treturn nil\n\t}\n")
	b.WriteString(fmt.Sprintf("\tif x, ok := v.(%s); ok {\n\t\treturn x\n\t}\n", u.name))
	b.WriteString(fmt.Sprintf("\tswitch rt.ToString(rt.GetProp(v, %q)) {\n", u.tagProp))
	for _, tag := range tags {
		st := u.variants[tag]
		b.WriteString(fmt.Sprintf("\tcase %q:\n\t\treturn %s(v)\n", tag, p.structFromDyn(st)))
	}
	// Another tag (a message type this code does not know) keeps the object
	// as the union's catch-all variant, as JavaScript keeps any object.
	if strings.Contains(u.name, ".") {
		// A union of another package: its own converter has the catch-all.
		b.WriteString("\t}\n\treturn nil\n}\n")
		p.convOrder = append(p.convOrder, key)
		p.convBodies[key] = b.String()
		return fn
	}
	b.WriteString(fmt.Sprintf("\t}\n\treturn &%s_other{v}\n}\n\n", u.name))
	b.WriteString(fmt.Sprintf("// %s_other is a %s value with a tag no variant has.\ntype %s_other struct{ v rt.Value }\n\n", u.name, u.name, u.name))
	b.WriteString(fmt.Sprintf("func (s *%s_other) is%s() {}\n", u.name, u.name))
	b.WriteString(fmt.Sprintf("func (s *%s_other) %s() string { return rt.ToString(rt.GetProp(s.v, %q)) }\n", u.name, u.tagMethod, u.tagProp))
	b.WriteString(fmt.Sprintf("func (s *%s_other) GetField(name string) (rt.Value, bool) { return rt.GetProp(s.v, name), rt.HasProp(s.v, name) }\n", u.name))
	b.WriteString(fmt.Sprintf("func (s *%s_other) SetField(name string, v rt.Value) bool { rt.SetProp(s.v, name, v); return true }\n", u.name))
	b.WriteString(fmt.Sprintf("func (s *%s_other) InspectFields() (string, []string, []rt.Value) { return rt.InspectOf(s.v) }\n", u.name))
	p.convOrder = append(p.convOrder, key)
	p.convBodies[key] = b.String()
	return fn
}

// localIdent turns a possibly package-qualified Go type name into a fragment
// usable inside a local identifier.
func localIdent(name string) string {
	return strings.ReplaceAll(name, ".", "_")
}

// collectPredicateShapes marks the anonymous object types that a type
// predicate narrows from (`(m: { role: string }): m is SystemMessage`). Such a
// type is a structural supertype of other program types: values of those
// types flow into it and are narrowed back out, so it must stay dynamic (a
// struct copy would drop every other field).
func (p *Plan) collectPredicateShapes() {
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		if ast.IsFunctionLike(n) {
			if tn := n.Type(); tn != nil && ast.IsTypePredicateNode(tn) {
				pred := tn.AsTypePredicateNode()
				if pred.Type != nil && pred.ParameterName != nil && ast.IsIdentifier(pred.ParameterName) {
					for _, prm := range n.Parameters() {
						if ast.IsIdentifier(prm.Name()) && prm.Name().Text() == pred.ParameterName.Text() {
							if s := p.c.GetSymbolAtLocation(prm.Name()); s != nil {
								p.markShape(p.c.GetTypeOfSymbol(s))
							}
						}
					}
				}
			}
		}
		n.ForEachChild(visit)
		return false
	}
	for _, m := range p.Modules {
		m.File.AsNode().ForEachChild(visit)
	}
}

func (p *Plan) markShape(t *checker.Type) {
	if t == nil {
		return
	}
	if t.Flags()&checker.TypeFlagsUnion != 0 {
		for _, u := range t.Types() {
			p.markShape(u)
		}
		return
	}
	if s := t.Symbol(); s != nil && s.Flags&ast.SymbolFlagsTypeLiteral != 0 {
		p.predShapes[p.shapeSig(t)] = true
		p.predShapeNames[p.shapeNames(t)] = true
	}
}

// shapeNames is the property names of an object type, in order.
func (p *Plan) shapeNames(t *checker.Type) string {
	var names []string
	for _, prop := range p.c.GetPropertiesOfType(t) {
		names = append(names, prop.Name)
	}
	sort.Strings(names)
	return strings.Join(names, ";")
}

// shapeSig is a structural signature of an anonymous object type: its
// property names and declared types.
func (p *Plan) shapeSig(t *checker.Type) string {
	if sig, ok := p.shapeSigs[t]; ok {
		return sig
	}
	var parts []string
	for _, prop := range p.c.GetPropertiesOfType(t) {
		opt := ""
		if prop.Flags&ast.SymbolFlagsOptional != 0 {
			opt = "?"
		}
		parts = append(parts, prop.Name+opt+":"+p.c.TypeToString(p.c.GetTypeOfSymbol(prop)))
	}
	sort.Strings(parts)
	sig := strings.Join(parts, ";")
	p.shapeSigs[t] = sig
	return sig
}

// isPredShape reports whether t is an anonymous object type that a type
// predicate anywhere in the workspace narrows from.
func (p *Plan) isPredShape(t *checker.Type) bool {
	s := t.Symbol()
	if s == nil || s.Flags&ast.SymbolFlagsTypeLiteral == 0 {
		return false
	}
	plans := []*Plan{p}
	if p.ws != nil {
		plans = p.ws.plans
	}
	var sig, names string
	for _, q := range plans {
		if len(q.predShapes) == 0 {
			continue
		}
		if names == "" {
			names = p.shapeNames(t)
		}
		if !q.predShapeNames[names] {
			continue
		}
		if sig == "" {
			sig = p.shapeSig(t)
		}
		if q.predShapes[sig] {
			return true
		}
	}
	return false
}

func declKey(d *ast.Node) string {
	f := ast.GetSourceFileOfNode(d)
	if f == nil {
		return ""
	}
	return f.FileName() + ":" + strconv.Itoa(d.Pos())
}

// collectAccessorTargets finds the object literals with get/set accessors
// and marks every workspace interface or type alias they are assignable to
// (and that shares a property with them). A struct copy of such an object
// would evaluate its getters once and drop writes through its setters, so
// those types stay dynamic objects.
func (p *Plan) collectAccessorTargets() {
	var lits []*ast.Node
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		if ast.IsObjectLiteralExpression(n) && hasAccessors(n) {
			lits = append(lits, n)
		}
		n.ForEachChild(visit)
		return false
	}
	for _, m := range p.Modules {
		m.File.AsNode().ForEachChild(visit)
	}
	if len(lits) == 0 {
		return
	}
	var decls []*ast.Node
	for _, sf := range p.program.GetSourceFiles() {
		if sf.IsDeclarationFile || strings.Contains(sf.FileName(), "/node_modules/") {
			continue
		}
		for _, st := range sf.Statements.Nodes {
			if ast.IsInterfaceDeclaration(st) || ast.IsTypeAliasDeclaration(st) {
				decls = append(decls, st)
			}
		}
	}
	for _, lit := range lits {
		lt := p.c.GetTypeAtLocation(lit)
		if lt == nil {
			continue
		}
		// The literal's own (anonymous) type, e.g. an inferred return
		// type: its symbol's declaration is the literal.
		p.accessorTargets[declKey(lit)] = true
		var accNames []string
		for _, m := range lit.AsObjectLiteralExpression().Properties.Nodes {
			if (ast.IsGetAccessorDeclaration(m) || ast.IsSetAccessorDeclaration(m)) && m.Name() != nil && !ast.IsComputedPropertyName(m.Name()) {
				accNames = append(accNames, m.Name().Text())
			}
		}
		for _, d := range decls {
			if len(d.TypeParameters()) > 0 {
				continue
			}
			s := p.c.GetSymbolAtLocation(d.Name())
			if s == nil {
				continue
			}
			dt := p.c.GetDeclaredTypeOfSymbol(s)
			if dt == nil || dt.Flags()&checker.TypeFlagsObject == 0 {
				continue
			}
			shares := false
			for _, name := range accNames {
				if p.c.GetPropertyOfType(dt, name) != nil {
					shares = true
					break
				}
			}
			if shares && p.c.IsTypeAssignableTo(lt, dt) {
				p.accessorTargets[declKey(d)] = true
			}
		}
	}
	// An interface extending an accessor target gets its values from such a
	// literal too (spread into, or its descriptors copied onto, an object
	// with the extra members), whose getters must stay live.
	for changed := true; changed; {
		changed = false
		for _, d := range decls {
			if !ast.IsInterfaceDeclaration(d) || p.accessorTargets[declKey(d)] {
				continue
			}
			hcs := d.AsInterfaceDeclaration().HeritageClauses
			if hcs == nil {
				continue
			}
			for _, hc := range hcs.Nodes {
				for _, tn := range hc.AsHeritageClause().Types.Nodes {
					bs := p.c.GetSymbolAtLocation(tn.Expression())
					if bs != nil && bs.Flags&ast.SymbolFlagsAlias != 0 {
						bs = p.c.GetAliasedSymbol(bs)
					}
					if bs == nil || len(bs.Declarations) == 0 || !p.accessorTargets[declKey(bs.Declarations[0])] {
						continue
					}
					p.accessorTargets[declKey(d)] = true
					changed = true
				}
			}
		}
	}
}

// isAccessorTarget reports whether t is a named type an accessor object
// literal is assignable to (see collectAccessorTargets).
func (p *Plan) isAccessorTarget(t *checker.Type) bool {
	s := t.Symbol()
	if a := t.Alias(); a != nil && a.Symbol() != nil {
		s = a.Symbol()
	}
	if s == nil || len(s.Declarations) == 0 {
		return false
	}
	plans := []*Plan{p}
	if p.ws != nil {
		plans = p.ws.plans
	}
	key := ""
	for _, q := range plans {
		if len(q.accessorTargets) == 0 {
			continue
		}
		if key == "" {
			key = declKey(s.Declarations[0])
		}
		if q.accessorTargets[key] {
			return true
		}
	}
	return false
}

// baseDelegate is the fallback of a class's dynamic accessors to the base it
// embeds (a class of another workspace package or a bound Node class), whose
// members the class's own switch does not list.
func baseDelegate(p *Plan, clsName string, kind string) string {
	bb, ok := p.boundBases[clsName]
	if !ok {
		for decl, name := range p.classes {
			if name == clsName {
				for anc := p.base[decl]; anc != nil; anc = p.base[anc] {
					if abb, aok := p.boundBases[p.nameOf(anc)]; aok {
						bb, ok = abb, true
						break
					}
				}
				break
			}
		}
	}
	if !ok || bb.field == "" {
		return ""
	}
	f := "s." + bb.field
	switch kind {
	case "get":
		return "\tif b, ok := any(" + f + ").(rt.Fields); ok && " + f + " != nil {\n\t\treturn b.GetField(name)\n\t}\n"
	case "set":
		return "\tif b, ok := any(" + f + ").(rt.Fields); ok && " + f + " != nil {\n\t\treturn b.SetField(name, v)\n\t}\n"
	case "has":
		return "\tif b, ok := any(" + f + ").(rt.Methods); ok && " + f + " != nil {\n\t\treturn b.HasMethod(name)\n\t}\n"
	case "call":
		return "\tif b, ok := any(" + f + ").(rt.Methods); ok && " + f + " != nil {\n\t\treturn b.CallMethod(name, args...)\n\t}\n"
	}
	return ""
}

// methodCaseKey is the switch case of a method in HasMethod/CallMethod: its
// name, or the run-time string form of its symbol key.
func methodCaseKey(m classMethodInfo) string {
	if m.keyExpr != "" {
		return "rt.ToString(" + m.keyExpr + ")"
	}
	return fmt.Sprintf("%q", m.tsName)
}

// fieldCaseKey is the switch case of a class field in GetField/SetField.
func fieldCaseKey(f structField) string {
	if f.keyExpr != "" {
		return "rt.ToString(" + f.keyExpr + ")"
	}
	return fmt.Sprintf("%q", f.tsName)
}

// nullNotUndefined reports a union with null and without undefined.
func nullNotUndefined(t *checker.Type) bool {
	if t == nil || !t.IsUnion() {
		return false
	}
	null := false
	for _, m := range t.Types() {
		if m.Flags()&(checker.TypeFlagsUndefined|checker.TypeFlagsVoid) != 0 {
			return false
		}
		null = null || m.Flags()&checker.TypeFlagsNull != 0
	}
	return null
}

func hasNullMember(t *checker.Type) bool {
	if t == nil || !t.IsUnion() {
		return false
	}
	for _, m := range t.Types() {
		if m.Flags()&checker.TypeFlagsNull != 0 {
			return true
		}
	}
	return false
}

// interfaceFamilies is Config.InterfaceFamilies for this run.
var interfaceFamilies bool

// methodStructs is Config.MethodStructs for this run.
var methodStructs bool

// familyRoot follows the extends clauses of program interface s to the
// ancestor whose struct the whole family shares (the first base that is a
// program interface, repeatedly), or s itself.
func (p *Plan) familyRoot(s *ast.Symbol) *ast.Symbol {
	if r, ok := p.familyRoots[s]; ok {
		return r
	}
	p.familyRoots[s] = s // a cycle (invalid TS) stops here
	root := s
	d := p.declarationOf(s)
	if d != nil && ast.IsInterfaceDeclaration(d) {
		if hc := d.AsInterfaceDeclaration().HeritageClauses; hc != nil {
		find:
			for _, clause := range hc.Nodes {
				for _, ht := range clause.AsHeritageClause().Types.Nodes {
					base := p.c.GetSymbolAtLocation(ht.Expression())
					if base != nil && base.Flags&ast.SymbolFlagsAlias != 0 {
						base = p.c.GetAliasedSymbol(base)
					}
					bd := p.declarationOf(base)
					if bd == nil || !ast.IsInterfaceDeclaration(bd) || p.byFile[ast.GetSourceFileOfNode(bd)] == nil {
						continue
					}
					root = p.familyRoot(base)
					break find
				}
			}
		}
	}
	root = p.joinedFamilyRoot(root)
	p.familyRoots[s] = root
	return root
}

// interfaceBases are the program interfaces program interface s extends
// (over all its declarations).
func (p *Plan) interfaceBases(s *ast.Symbol) []*ast.Symbol {
	var out []*ast.Symbol
	for _, d := range s.Declarations {
		if !ast.IsInterfaceDeclaration(d) || p.byFile[ast.GetSourceFileOfNode(d)] == nil {
			continue
		}
		hc := d.AsInterfaceDeclaration().HeritageClauses
		if hc == nil {
			continue
		}
		for _, clause := range hc.Nodes {
			for _, ht := range clause.AsHeritageClause().Types.Nodes {
				base := p.c.GetSymbolAtLocation(ht.Expression())
				if base != nil && base.Flags&ast.SymbolFlagsAlias != 0 {
					base = p.c.GetAliasedSymbol(base)
				}
				bd := p.declarationOf(base)
				if bd == nil || !ast.IsInterfaceDeclaration(bd) || p.byFile[ast.GetSourceFileOfNode(bd)] == nil {
					continue
				}
				out = append(out, base)
			}
		}
	}
	return out
}

// joinedFamilyRoot maps the root of a first-base chain to the root of its
// whole family: an interface extending two program interfaces with
// different roots (SourceFile extends Declaration and PragmaContext) joins
// their families, so a value of one can be cast to the other and stay the
// same object. The family's struct is its earliest-declared root's.
func (p *Plan) joinedFamilyRoot(root *ast.Symbol) *ast.Symbol {
	if p.familyJoin == nil {
		p.familyJoin = map[*ast.Symbol]*ast.Symbol{}
		parent := map[*ast.Symbol]*ast.Symbol{}
		var find func(x *ast.Symbol) *ast.Symbol
		find = func(x *ast.Symbol) *ast.Symbol {
			for parent[x] != nil && parent[x] != x {
				x = parent[x]
			}
			return x
		}
		earlier := func(a, b *ast.Symbol) bool {
			da, db := p.declarationOf(a), p.declarationOf(b)
			fa, fb := ast.GetSourceFileOfNode(da).FileName(), ast.GetSourceFileOfNode(db).FileName()
			if fa != fb {
				return fa < fb
			}
			return da.Pos() < db.Pos()
		}
		union := func(a, b *ast.Symbol) {
			ra, rb := find(a), find(b)
			if ra == rb {
				return
			}
			if earlier(rb, ra) {
				ra, rb = rb, ra
			}
			parent[rb] = ra
		}
		chainRoot := func(s *ast.Symbol) *ast.Symbol {
			// The first-base chain, as familyRoot follows it.
			seen := map[*ast.Symbol]bool{}
			for !seen[s] {
				seen[s] = true
				bases := p.interfaceBases(s)
				if len(bases) == 0 {
					break
				}
				s = bases[0]
			}
			return s
		}
		var visit func(n *ast.Node)
		visit = func(n *ast.Node) {
			if ast.IsInterfaceDeclaration(n) {
				if sym := p.c.GetSymbolAtLocation(n.Name()); sym != nil {
					if bases := p.interfaceBases(sym); len(bases) > 1 {
						r0 := chainRoot(bases[0])
						for _, b := range bases[1:] {
							union(r0, chainRoot(b))
						}
					}
				}
				return
			}
			if ast.IsModuleDeclaration(n) || ast.IsModuleBlock(n) || ast.IsSourceFile(n) {
				n.ForEachChild(func(c *ast.Node) bool { visit(c); return false })
			}
		}
		for _, m := range p.Modules {
			visit(m.File.AsNode())
		}
		for x := range parent {
			p.familyJoin[x] = find(x)
		}
	}
	if r, ok := p.familyJoin[root]; ok {
		return r
	}
	return root
}

// spreadCopyStruct is the struct of the object literal { ...x, k: v } that
// copies a value x of a named struct, overriding only members x's type
// declares: x's struct, so the copy keeps every property x has (also
// undeclared ones, in X_rest) and converts back to x's type as itself.
func (p *Plan) spreadCopyStruct(t *checker.Type, m *typeMapper) string {
	sym := t.Symbol()
	if sym == nil || len(sym.Declarations) != 1 || !ast.IsObjectLiteralExpression(sym.Declarations[0]) {
		return ""
	}
	propsList := sym.Declarations[0].AsObjectLiteralExpression().Properties.Nodes
	if len(propsList) == 0 || !ast.IsSpreadAssignment(propsList[0]) {
		return ""
	}
	srcT := p.c.GetNonNullableType(p.c.GetTypeAtLocation(propsList[0].Expression()))
	src := m.goType(srcT)
	if !strings.HasPrefix(src, "*") || p.structOf(src) == nil {
		return ""
	}
	for _, q := range propsList[1:] {
		if !(ast.IsPropertyAssignment(q) || ast.IsShorthandPropertyAssignment(q)) || q.Name() == nil || ast.IsComputedPropertyName(q.Name()) {
			return ""
		}
		if p.c.GetPropertyOfType(srcT, propertyNameText(q.Name())) == nil {
			return ""
		}
	}
	if !p.c.IsTypeAssignableTo(t, srcT) {
		return ""
	}
	return src[1:]
}

// paramSuperStruct is the struct of the one program interface that a
// parameter's all-optional object type literal is a narrower view of: the
// literal's members are members of the interface with the same types, and
// the interface's other members are optional. Such a parameter is an options
// or out object (errorOutput?: { errors?: Diagnostic[] }) that callers pass
// their interface value to: one struct keeps it one object, so what the
// callee writes into it reaches the caller, and no conversion copies it.
func (p *Plan) paramSuperStruct(t *checker.Type, props []*ast.Symbol, m *typeMapper) string {
	sym := t.Symbol()
	if sym == nil || len(sym.Declarations) != 1 || !ast.IsTypeLiteralNode(sym.Declarations[0]) {
		return ""
	}
	if par := sym.Declarations[0].Parent; par == nil || par.Kind != ast.KindParameter {
		return ""
	}
	for _, prop := range props {
		if prop.Flags&ast.SymbolFlagsOptional == 0 {
			return ""
		}
	}
	if !p.interfacesListed {
		p.interfacesListed = true
		for _, mod := range p.Modules {
			var visit func(n *ast.Node) bool
			visit = func(n *ast.Node) bool {
				if ast.IsInterfaceDeclaration(n) && len(n.TypeParameters()) == 0 && n.Symbol() != nil {
					if d := p.declarationOf(n.Symbol()); d == n {
						p.programInterfaces = append(p.programInterfaces, n.Symbol())
					}
				}
				n.ForEachChild(visit)
				return false
			}
			mod.File.AsNode().ForEachChild(visit)
		}
	}
	// Only an interface the parameter's file names is a candidate: callers
	// there pass it, where an unrelated interface elsewhere that happens to
	// fit is no evidence.
	refs := p.typeRefsOf(ast.GetSourceFileOfNode(sym.Declarations[0]))
	found := ""
	for _, is := range p.programInterfaces {
		if !refs[is.Name] {
			continue
		}
		it := p.c.GetDeclaredTypeOfSymbol(is)
		if it == nil || !p.coversOptionalView(it, props) {
			continue
		}
		name := p.resolveStruct(it, m)
		if name == "" {
			continue
		}
		if found != "" && found != name {
			return "" // more than one candidate: no choice is the right one
		}
		found = name
	}
	return found
}

// coversOptionalView reports whether interface type it declares every one
// of props with the same type, and only optional members besides.
func (p *Plan) coversOptionalView(it *checker.Type, props []*ast.Symbol) bool {
	iprops := p.c.GetPropertiesOfType(it)
	if len(iprops) < len(props) {
		return false
	}
	want := map[string]*ast.Symbol{}
	for _, q := range props {
		want[q.Name] = q
	}
	matched := 0
	for _, ip := range iprops {
		q, ok := want[ip.Name]
		if !ok {
			if ip.Flags&ast.SymbolFlagsOptional == 0 {
				return false
			}
			continue
		}
		a, b := p.c.GetTypeOfSymbol(q), p.c.GetTypeOfSymbol(ip)
		if !p.c.IsTypeAssignableTo(a, b) || !p.c.IsTypeAssignableTo(b, a) {
			return false
		}
		matched++
	}
	return matched == len(props)
}

// typeRefsOf is the set of type names file f declares as interfaces or
// writes in type references.
func (p *Plan) typeRefsOf(f *ast.SourceFile) map[string]bool {
	if p.fileTypeRefs == nil {
		p.fileTypeRefs = map[*ast.SourceFile]map[string]bool{}
	}
	if r, ok := p.fileTypeRefs[f]; ok {
		return r
	}
	r := map[string]bool{}
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		switch {
		case ast.IsInterfaceDeclaration(n):
			r[n.Name().Text()] = true
		case ast.IsTypeReferenceNode(n):
			tn := n.AsTypeReferenceNode().TypeName
			if ast.IsQualifiedName(tn) {
				tn = tn.AsQualifiedName().Right
			}
			r[tn.Text()] = true
		}
		n.ForEachChild(visit)
		return false
	}
	if f != nil {
		f.AsNode().ForEachChild(visit)
	}
	p.fileTypeRefs[f] = r
	return r
}

// addFamilyFields gives a family's shared struct a field for each property
// the family's widely extended interfaces declare (Node's kind and parent
// under a TextRange root): reading them is a field access instead of a
// lookup in the undeclared-property bag. A property is hoisted when it is
// declared by an interface at least two family members extend directly, its
// name is not a brand (_x), and every family member that has it gives it the
// same Go type. Not every object of the family has it, so it is optional.
func (p *Plan) getFamilyMembers(root *ast.Symbol) []*ast.Symbol {
	if p.familyMembers == nil {
		p.familyMembers = map[*ast.Symbol][]*ast.Symbol{}
		seen := map[*ast.Symbol]bool{}
		for _, mod := range p.Modules {
			var visit func(n *ast.Node) bool
			visit = func(n *ast.Node) bool {
				if ast.IsInterfaceDeclaration(n) && n.Symbol() != nil {
					if s := n.Symbol(); !seen[s] && p.declarationOf(s) == n {
						seen[s] = true
						r := p.familyRoot(s)
						p.familyMembers[r] = append(p.familyMembers[r], s)
					}
				}
				n.ForEachChild(visit)
				return false
			}
			mod.File.AsNode().ForEachChild(visit)
		}
	}
	return p.familyMembers[root]
}

// ctorUndefined reports whether some constructor function of the program
// assigns undefined to this.<name> (`this.parent = undefined!`). Such a
// property is present but undefined on every object the constructor builds,
// which a nil pointer or func field cannot tell from absent.
func (p *Plan) ctorUndefined(name string) bool {
	if p.ctorUndefWrites == nil {
		p.ctorUndefWrites = map[string]bool{}
		for _, mod := range p.Modules {
			var visit func(n *ast.Node) bool
			visit = func(n *ast.Node) bool {
				if ast.IsBinaryExpression(n) {
					be := n.AsBinaryExpression()
					if be.OperatorToken.Kind == ast.KindEqualsToken && ast.IsPropertyAccessExpression(be.Left) &&
						be.Left.Expression().Kind == ast.KindThisKeyword && isUndefinedExpr(be.Right) && inPlainFunction(n) {
						p.ctorUndefWrites[be.Left.Name().Text()] = true
					}
				}
				n.ForEachChild(visit)
				return false
			}
			mod.File.AsNode().ForEachChild(visit)
		}
	}
	return p.ctorUndefWrites[name]
}

// isUndefinedExpr is the identifier undefined under parentheses, `!`, `as`
// and `<T>` assertions.
func isUndefinedExpr(n *ast.Node) bool {
	for n != nil && (ast.IsParenthesizedExpression(n) || ast.IsAsExpression(n) ||
		n.Kind == ast.KindNonNullExpression || n.Kind == ast.KindTypeAssertionExpression) {
		n = n.Expression()
	}
	return n != nil && isUndefinedLiteral(n)
}

func (p *Plan) addFamilyFields(root *ast.Symbol, st *structInfo, m *typeMapper) {
	members := p.getFamilyMembers(root)
	if len(members) < 3 {
		return
	}
	extenders := map[*ast.Symbol]int{}
	for _, s := range members {
		bases := map[*ast.Symbol]bool{}
		for _, b := range p.interfaceBases(s) {
			bases[b] = true
		}
		for b := range bases {
			extenders[b]++
		}
	}
	var names []string
	cand := map[string]bool{}
	for _, s := range members {
		if extenders[s] < 2 {
			continue
		}
		for _, d := range s.Declarations {
			if !ast.IsInterfaceDeclaration(d) {
				continue
			}
			for _, mem := range d.Members() {
				if !ast.IsPropertySignatureDeclaration(mem) || mem.Name() == nil || !ast.IsIdentifier(mem.Name()) {
					continue
				}
				name := mem.Name().Text()
				if strings.HasPrefix(name, "_") || st.fieldMap[name].goName != "" || cand[name] {
					continue
				}
				cand[name] = true
				names = append(names, name)
			}
		}
	}
	if len(names) == 0 {
		return
	}
	savedErase := m.eraseTypeParams
	m.eraseTypeParams = true
	defer func() { m.eraseTypeParams = savedErase }()
	used := map[string]bool{}
	for _, f := range st.fields {
		used[f.goName] = true
	}
	for _, name := range names {
		typ := ""
		nullable := false
		ok := true
		for _, s := range members {
			dt := p.c.GetDeclaredTypeOfSymbol(s)
			if dt == nil {
				continue
			}
			prop := p.c.GetPropertyOfType(dt, name)
			if prop == nil {
				continue
			}
			if prop.Flags&ast.SymbolFlagsMethod != 0 || m.isLib(prop) ||
				(prop.ValueDeclaration != nil && prop.ValueDeclaration.Kind == ast.KindMethodSignature) {
				ok = false
				break
			}
			pt := p.c.GetTypeOfSymbol(prop)
			ft := m.goType(pt)
			if ft == "" {
				ft = Dyn
			}
			nullable = nullable || hasNullMember(pt)
			if inner, isOpt := isOptType(ft); isOpt {
				ft = inner
			}
			if typ == "" {
				typ = ft
			} else if typ != ft {
				// Members disagree on the Go type: a dynamic field.
				typ = Dyn
			}
		}
		if !ok || typ == "" {
			continue
		}
		switch {
		case typ == "float64" || typ == "string" || typ == "bool":
			typ = "rt.Opt[" + typ + "]"
		case strings.HasPrefix(typ, "*") && nullable:
			typ = Dyn
		case (strings.HasPrefix(typ, "*") || strings.HasPrefix(typ, "func(")) && p.ctorUndefined(name):
			// Present but undefined needs a dynamic (keepsUndefined) field.
			typ = Dyn
		case typ == Dyn || strings.HasPrefix(typ, "*") || strings.HasPrefix(typ, "func("):
		default:
			continue
		}
		gn := fieldGoName(name)
		if p.Exported {
			gn = GoExportName(gn)
		}
		if used[gn] {
			continue
		}
		used[gn] = true
		f := structField{tsName: name, goName: gn, typ: typ, optional: true, keepsUndefined: typ == Dyn}
		st.fields = append(st.fields, f)
		st.fieldMap[name] = f
	}
}

// isPlainObjectRefinement reports whether t is a non-class, non-lib anonymous
// object type literal (or union of them) that only narrows/refines properties
// when intersected with an interface family member.
func (p *Plan) isPlainObjectRefinement(t *checker.Type, m *typeMapper) bool {
	if t == nil {
		return false
	}
	if t.IsUnion() {
		for _, b := range t.Types() {
			if !p.isPlainObjectRefinement(b, m) {
				return false
			}
		}
		return len(t.Types()) > 0
	}
	if t.Flags()&checker.TypeFlagsObject == 0 {
		return false
	}
	if len(p.c.GetSignaturesOfType(t, checker.SignatureKindCall)) > 0 ||
		len(p.c.GetSignaturesOfType(t, checker.SignatureKindConstruct)) > 0 ||
		len(p.c.GetIndexInfosOfType(t)) > 0 {
		return false
	}
	if s := t.Symbol(); s != nil {
		if s.Flags&ast.SymbolFlagsClass != 0 || m.isLib(s) {
			return false
		}
		if d := p.declarationOf(s); d != nil && ast.IsInterfaceDeclaration(d) {
			return false
		}
	}
	return true
}

// familyMemberStruct returns the shared family struct name when t is a program
// interface (or an intersection of interfaces of one family, optionally with
// plain object property refinements), else "".
func (p *Plan) familyMemberStruct(t *checker.Type, m *typeMapper) string {
	if t == nil {
		return ""
	}
	if t.IsIntersection() {
		fam := ""
		for _, c := range t.Types() {
			if c.Flags()&checker.TypeFlagsNullable != 0 {
				continue
			}
			if st := p.familyMemberStruct(c, m); st != "" {
				if fam != "" && fam != st {
					return ""
				}
				fam = st
				continue
			}
			if p.isPlainObjectRefinement(c, m) {
				continue
			}
			return ""
		}
		return fam
	}
	s := t.Symbol()
	if s == nil || t.Flags()&checker.TypeFlagsObject == 0 {
		return ""
	}
	d := p.declarationOf(s)
	if d == nil || !ast.IsInterfaceDeclaration(d) || p.byFile[ast.GetSourceFileOfNode(d)] == nil {
		return ""
	}
	return p.resolveStruct(t, m)
}

// familyUnionStruct is the struct every non-nullish member of union t maps
// to, when they are interfaces of one family; "" otherwise.
func (p *Plan) familyUnionStruct(t *checker.Type, m *typeMapper) string {
	name := ""
	n := 0
	for _, b := range t.Types() {
		if b.Flags()&checker.TypeFlagsNullable != 0 {
			continue
		}
		st := p.familyMemberStruct(b, m)
		if st == "" || (name != "" && st != name) {
			return ""
		}
		name = st
		n++
	}
	if n < 2 {
		return ""
	}
	return name
}

// modifierView is T when t instantiates a type alias that only changes the
// readonly modifier of its type parameter's properties
// (type Mutable<T> = { -readonly [K in keyof T]: T[K] }), else nil.
func (p *Plan) modifierView(t *checker.Type) *checker.Type {
	al := t.Alias()
	if al == nil || al.Symbol() == nil || len(al.TypeArguments()) != 1 || t.Flags()&checker.TypeFlagsObject == 0 {
		return nil
	}
	d := p.declarationOf(al.Symbol())
	if d == nil || !ast.IsTypeAliasDeclaration(d) || len(d.TypeParameters()) != 1 || d.Type() == nil || d.Type().Kind != ast.KindMappedType {
		return nil
	}
	tp := d.TypeParameters()[0].Name().Text()
	mt := d.Type().AsMappedTypeNode()
	if mt.NameType != nil || mt.QuestionToken != nil || (mt.Members != nil && len(mt.Members.Nodes) > 0) || mt.Type == nil || mt.TypeParameter == nil {
		return nil
	}
	k := mt.TypeParameter.Name().Text()
	if k == tp {
		return nil
	}
	isRef := func(n *ast.Node, name string) bool {
		return n != nil && ast.IsTypeReferenceNode(n) && (n.AsTypeReferenceNode().TypeArguments == nil || len(n.AsTypeReferenceNode().TypeArguments.Nodes) == 0) &&
			ast.IsIdentifier(n.AsTypeReferenceNode().TypeName) && n.AsTypeReferenceNode().TypeName.Text() == name
	}
	c := mt.TypeParameter.AsTypeParameterDeclaration().Constraint
	if c == nil || c.Kind != ast.KindTypeOperator || c.AsTypeOperatorNode().Operator != ast.KindKeyOfKeyword || !isRef(c.AsTypeOperatorNode().Type, tp) {
		return nil
	}
	if mt.Type.Kind != ast.KindIndexedAccessType {
		return nil
	}
	ia := mt.Type.AsIndexedAccessTypeNode()
	if !isRef(ia.ObjectType, tp) || !isRef(ia.IndexType, k) {
		return nil
	}
	return al.TypeArguments()[0]
}
