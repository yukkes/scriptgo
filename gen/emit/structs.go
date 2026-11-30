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
	tsName   string
	goName   string
	typ      string
	optional bool
}

type structInfo struct {
	name     string
	fields   []structField
	fieldMap map[string]structField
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
	return p.structs[t[1:]]
}

// resolveStruct maps a plain TypeScript object/interface type to a generated
// Go struct name, or "" if the type should not be a struct.
func (p *Plan) resolveStruct(t *checker.Type, m *typeMapper) string {
	if t == nil || t.Flags()&checker.TypeFlagsObject == 0 {
		return ""
	}
	if len(p.c.GetSignaturesOfType(t, checker.SignatureKindCall)) > 0 ||
		len(p.c.GetSignaturesOfType(t, checker.SignatureKindConstruct)) > 0 ||
		len(p.c.GetIndexInfosOfType(t)) > 0 {
		return ""
	}
	if s := t.Symbol(); s != nil {
		if s.Flags&ast.SymbolFlagsClass != 0 || m.isLib(s) || p.implemented[s] || p.npmDeclared(s) {
			return ""
		}
	}
	if al := t.Alias(); al != nil && p.npmDeclared(al.Symbol()) {
		return ""
	}
	props := p.c.GetPropertiesOfType(t)
	if len(props) == 0 {
		return ""
	}
	for _, prop := range props {
		if strings.HasPrefix(prop.Name, "__@") {
			return ""
		}
		if prop.Flags&ast.SymbolFlagsMethod != 0 {
			return ""
		}
		if m.isLib(prop) {
			return ""
		}
		// Reject callable properties if the property declaration itself is a method signature.
		if prop.ValueDeclaration != nil && prop.ValueDeclaration.Kind == ast.KindMethodSignature {
			return ""
		}
	}

	// Check if this is a non-generic named interface or type alias in the program.
	var namedSym *ast.Symbol
	if al := t.Alias(); al != nil && al.Symbol() != nil && len(al.TypeArguments()) == 0 && !m.isLib(al.Symbol()) {
		if d := p.declarationOf(al.Symbol()); d != nil && ast.IsTypeAliasDeclaration(d) && len(d.TypeParameters()) == 0 && p.byFile[ast.GetSourceFileOfNode(d)] != nil {
			namedSym = al.Symbol()
		}
	} else if s := t.Symbol(); s != nil && !m.isLib(s) {
		if d := p.declarationOf(s); d != nil && ast.IsInterfaceDeclaration(d) && len(d.TypeParameters()) == 0 && p.byFile[ast.GetSourceFileOfNode(d)] != nil {
			namedSym = s
		}
	}

	p.isOpenShape(t) // ensures openSyms is computed
	if namedSym != nil && p.openSyms[namedSym] {
		return ""
	}
	if al := t.Alias(); al != nil && p.openSyms[al.Symbol()] {
		return ""
	}
	if s := t.Symbol(); s != nil && p.openSyms[s] {
		return ""
	}
	if namedSym != nil {
		if name, ok := p.structBySym[namedSym]; ok {
			return name
		}
		name := p.allocStructName(namedSym)
		st := &structInfo{name: name, fieldMap: map[string]structField{}}
		p.structBySym[namedSym] = name
		p.structs[name] = st
		p.structOrder = append(p.structOrder, name)
		p.populateStruct(st, props, m)
		return name
	}

	if p.isOpenShape(t) {
		return ""
	}
	// Guard against recursive anonymous object types.
	if p.resolving[t] {
		return ""
	}
	p.resolving[t] = true
	defer delete(p.resolving, t)

	fields := p.buildFields(props, m)
	key := shapeKey(fields)
	if name, ok := p.structByShape[key]; ok {
		return name
	}
	p.anonSeq++
	name := fmt.Sprintf("Obj%d", p.anonSeq)
	for p.usedNames[name] {
		p.anonSeq++
		name = fmt.Sprintf("Obj%d", p.anonSeq)
	}
	p.usedNames[name] = true
	st := &structInfo{name: name, fields: fields, fieldMap: map[string]structField{}}
	for _, f := range fields {
		st.fieldMap[f.tsName] = f
	}
	p.structByShape[key] = name
	p.structs[name] = st
	p.structOrder = append(p.structOrder, name)
	return name
}

func (p *Plan) allocStructName(sym *ast.Symbol) string {
	d := p.declarationOf(sym)
	base := GoName(sym.Name)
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
		// Other workspace packages may need to name this type.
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
	fn := "conv_" + strings.ReplaceAll(from.name, ".", "_") + "_to_" + strings.ReplaceAll(to.name, ".", "_")
	p.convNames[key] = fn
	var b strings.Builder
	b.WriteString(fmt.Sprintf("func %s(v *%s) *%s {\n", fn, from.name, to.name))
	b.WriteString("\tif v == nil {\n\t\treturn nil\n\t}\n")
	b.WriteString(fmt.Sprintf("\treturn &%s{\n", to.name))
	for _, tf := range to.fields {
		ff, ok := from.fieldMap[tf.tsName]
		if !ok {
			continue
		}
		val := p.convertFieldExpr("v."+ff.goName, ff.typ, tf.typ)
		b.WriteString(fmt.Sprintf("\t\t%s: %s,\n", tf.goName, val))
	}
	b.WriteString("\t}\n}\n")
	p.convOrder = append(p.convOrder, key)
	p.convBodies[key] = b.String()
	return fn
}

// structFromDyn registers and returns the name of a dynamic-to-struct converter.
func (p *Plan) structFromDyn(to *structInfo) string {
	key := "dyn->" + to.name
	if fn, ok := p.convNames[key]; ok {
		return fn
	}
	fn := "as_" + strings.ReplaceAll(to.name, ".", "_")
	p.convNames[key] = fn
	var b strings.Builder
	b.WriteString(fmt.Sprintf("func %s(v rt.Value) *%s {\n", fn, to.name))
	b.WriteString("\tif rt.IsNullish(v) {\n\t\treturn nil\n\t}\n")
	b.WriteString(fmt.Sprintf("\tif s, ok := v.(*%s); ok {\n\t\treturn s\n\t}\n", to.name))
	b.WriteString(fmt.Sprintf("\treturn &%s{\n", to.name))
	for _, tf := range to.fields {
		raw := "rt.GetProp(v, " + strconv.Quote(tf.tsName) + ")"
		val := p.convertFieldExpr(raw, Dyn, tf.typ)
		b.WriteString(fmt.Sprintf("\t\t%s: %s,\n", tf.goName, val))
	}
	b.WriteString("\t}\n}\n")
	p.convOrder = append(p.convOrder, key)
	p.convBodies[key] = b.String()
	return fn
}

func (p *Plan) convertFieldExpr(src, fromType, toType string) string {
	if fromType == toType {
		return src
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
	if p.unions[fromType] != nil {
		if toSt := p.structOf(toType); toSt != nil {
			return "func(_u rt.Value) " + toType + " { if _x, ok := _u.(" + toType + "); ok { return _x }; return " + p.structFromDyn(toSt) + "(_u) }(" + src + ")"
		}
		if toU := p.unions[toType]; toU != nil {
			return p.unionFromDyn(toU) + "(" + src + ")"
		}
	}
	if strings.HasPrefix(fromType, "*rt.Record[") {
		if toSt := p.structOf(toType); toSt != nil {
			return p.structFromDyn(toSt) + "(" + src + ")"
		}
	}
	if strings.HasPrefix(toType, "*rt.Record[") && (p.structOf(fromType) != nil || fromType == Dyn) {
		valT := toType[len("*rt.Record[") : len(toType)-1]
		return "rt.RecordFromDyn[" + valT + "](" + src + ", func(_v rt.Value) " + valT + " { return " + p.convertFieldExpr("_v", Dyn, valT) + " })"
	}
	if strings.HasPrefix(fromType, "*rt.Promise[") && strings.HasPrefix(toType, "*rt.Promise[") {
		fromEl := fromType[len("*rt.Promise[") : len(fromType)-1]
		toEl := toType[len("*rt.Promise[") : len(toType)-1]
		return "rt.PromiseMap[" + fromEl + ", " + toEl + "](" + src + ", func(_v " + fromEl + ") " + toEl + " { return " + p.convertFieldExpr("_v", fromEl, toEl) + " })"
	}
	if strings.HasPrefix(fromType, "*rt.Array[") && strings.HasPrefix(toType, "*rt.Array[") {
		fromEl := fromType[len("*rt.Array[") : len(fromType)-1]
		toEl := toType[len("*rt.Array[") : len(toType)-1]
		if toEl == Dyn {
			return "rt.ArrayAsValues(" + src + ")"
		}
		return "rt.MapKeepNil[" + fromEl + ", " + toEl + "](" + src + ", func(_e " + fromEl + ", _ float64) " + toEl + " { return " + p.convertFieldExpr("_e", fromEl, toEl) + " })"
	}
	if strings.HasPrefix(fromType, "func(") && strings.HasPrefix(toType, "func(") {
		fromP, fromR, ok1 := parseGoFuncSig(fromType)
		toP, toR, ok2 := parseGoFuncSig(toType)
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
	if k1, v1, ok := mapTypeArgs(fromType); ok {
		if k2, v2, ok := mapTypeArgs(toType); ok {
			return "rt.ConvertMap[" + k1 + ", " + v1 + ", " + k2 + ", " + v2 + "](" + src + ", func(_k " + k1 + ") " + k2 + " { return " + p.convertFieldExpr("_k", k1, k2) + " }, func(_v " + v1 + ") " + v2 + " { return " + p.convertFieldExpr("_v", v1, v2) + " })"
		}
	}
	if strings.HasPrefix(fromType, "*rt.Record[") && strings.HasPrefix(toType, "*rt.Record[") {
		v1 := fromType[len("*rt.Record[") : len(fromType)-1]
		v2 := toType[len("*rt.Record[") : len(toType)-1]
		return "rt.ConvertRecord[" + v1 + ", " + v2 + "](" + src + ", func(_v " + v1 + ") " + v2 + " { return " + p.convertFieldExpr("_v", v1, v2) + " })"
	}
	if fromType == Dyn {
		if toSt := p.structOf(toType); toSt != nil {
			return p.structFromDyn(toSt) + "(" + src + ")"
		}
		if u := p.unions[toType]; u != nil {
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
			return "rt.AsArray[" + el + "](" + src + ", func(_v rt.Value) " + el + " { return " + p.convertFieldExpr("_v", Dyn, el) + " })"
		}
		if nilable(toType) {
			return "rt.As[" + toType + "](" + src + ")"
		}
		return src + ".(" + toType + ")"
	}
	if fromType != "" && toType != "" && fromType != toType && !strings.HasPrefix(fromType, "func(") {
		// Unrelated shapes for the same TS value: go through a dynamic value.
		dyn := "rt.Value(" + src + ")"
		if _, ok := isOptType(fromType); ok {
			dyn = src + ".OptValue()"
		}
		if toSt := p.structOf(toType); toSt != nil {
			return "func(_u rt.Value) " + toType + " { if _x, ok := _u.(" + toType + "); ok { return _x }; return " + p.structFromDyn(toSt) + "(_u) }(" + dyn + ")"
		}
		return p.convertFieldExpr(dyn, Dyn, toType)
	}
	return src
}

// mapTypeArgs splits *rt.OrderedMap[K, V] into K and V.
func mapTypeArgs(t string) (string, string, bool) {
	if !strings.HasPrefix(t, "*rt.OrderedMap[") || !strings.HasSuffix(t, "]") {
		return "", "", false
	}
	inner := t[len("*rt.OrderedMap[") : len(t)-1]
	depth := 0
	for i, c := range inner {
		switch c {
		case '[', '(':
			depth++
		case ']', ')':
			depth--
		case ',':
			if depth == 0 {
				return strings.TrimSpace(inner[:i]), strings.TrimSpace(inner[i+1:]), true
			}
		}
	}
	return "", "", false
}

// EmitTypesFile returns the generated Go source for shared data structs,
// discriminated unions, structural conversion helpers, and (for library
// workspace packages) the exported Init() function, or "" if none exist.
func (p *Plan) EmitTypesFile() string {
	if len(p.structOrder) == 0 && len(p.unionOrder) == 0 && len(p.convOrder) == 0 && len(p.dynClassOrder) == 0 && !p.Exported {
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
		// Per-module initializers: an importer evaluates only what it imports.
		for _, m := range p.Modules {
			if !m.IsJSON {
				b.WriteString("func I" + m.InitFunc[1:] + "() { " + m.InitFunc + "() }\n")
			}
		}
		b.WriteString("\n")
	}

	for _, name := range p.unionOrder {
		u := p.unions[name]
		b.WriteString(fmt.Sprintf("type %s interface {\n\tis%s()\n\t%s() string\n}\n\n", u.name, u.name, u.tagMethod))
	}

	for _, name := range p.structOrder {
		st := p.structs[name]
		b.WriteString(fmt.Sprintf("type %s struct {\n", st.name))
		for _, f := range st.fields {
			b.WriteString(fmt.Sprintf("\t%s %s\n", f.goName, f.typ))
		}
		b.WriteString("}\n\n")

		// Union interface markers if this struct is a variant of any union.
		emittedTags := map[string]bool{}
		for _, u := range p.structUnions[st.name] {
			b.WriteString(fmt.Sprintf("func (s *%s) is%s() {}\n", st.name, u.name))
			if !emittedTags[u.tagMethod] {
				emittedTags[u.tagMethod] = true
				tf := st.fieldMap[u.tagProp]
				b.WriteString(fmt.Sprintf("func (s *%s) %s() string { return s.%s }\n", st.name, u.tagMethod, tf.goName))
			}
		}
		if len(p.structUnions[st.name]) > 0 {
			b.WriteString("\n")
		}

		// InspectFields for console.log.
		b.WriteString(fmt.Sprintf("func (s *%s) InspectFields() (string, []string, []rt.Value) {\n", st.name))
		b.WriteString("\tvar ks []string\n\tvar vs []rt.Value\n")
		for _, f := range st.fields {
			if f.optional {
				if _, ok := isOptType(f.typ); ok {
					b.WriteString(fmt.Sprintf("\tif s.%s.Ok {\n\t\tks = append(ks, %q)\n\t\tvs = append(vs, s.%s.V)\n\t}\n", f.goName, f.tsName, f.goName))
					continue
				}
				if nilable(f.typ) {
					b.WriteString(fmt.Sprintf("\tif s.%s != nil {\n\t\tks = append(ks, %q)\n\t\tvs = append(vs, s.%s)\n\t}\n", f.goName, f.tsName, f.goName))
					continue
				}
				if f.typ == Dyn {
					b.WriteString(fmt.Sprintf("\tif !rt.IsUndefined(s.%s) {\n\t\tks = append(ks, %q)\n\t\tvs = append(vs, s.%s)\n\t}\n", f.goName, f.tsName, f.goName))
					continue
				}
			}
			val := "s." + f.goName
			if _, ok := isOptType(f.typ); ok {
				val += ".OptValue()"
			}
			b.WriteString(fmt.Sprintf("\tks = append(ks, %q)\n\tvs = append(vs, %s)\n", f.tsName, val))
		}
		b.WriteString("\treturn \"\", ks, vs\n}\n\n")

		// GetField and SetField for dynamic interoperability.
		b.WriteString(fmt.Sprintf("func (s *%s) GetField(name string) (rt.Value, bool) {\n\tswitch name {\n", st.name))
		for _, f := range st.fields {
			val := "s." + f.goName
			if _, ok := isOptType(f.typ); ok {
				val += ".OptValue()"
			}
			b.WriteString(fmt.Sprintf("\tcase %q:\n\t\treturn %s, true\n", f.tsName, val))
		}
		b.WriteString("\t}\n\treturn nil, false\n}\n\n")

		b.WriteString(fmt.Sprintf("func (s *%s) SetField(name string, v rt.Value) bool {\n\tswitch name {\n", st.name))
		for _, f := range st.fields {
			conv := p.convertFieldExpr("v", Dyn, f.typ)
			b.WriteString(fmt.Sprintf("\tcase %q:\n\t\ts.%s = %s\n\t\treturn true\n", f.tsName, f.goName, conv))
		}
		b.WriteString("\t}\n\treturn false\n}\n\n")
	}

	// Emit GetField/SetField/HasMethod/CallMethod ONLY for program classes that can enter rt.Value.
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

		b.WriteString(fmt.Sprintf("func (s *%s) GetField(name string) (rt.Value, bool) {\n\tswitch name {\n", clsName))
		for _, f := range fields {
			val := "s." + f.goName
			if _, ok := isOptType(f.typ); ok {
				val += ".OptValue()"
			}
			b.WriteString(fmt.Sprintf("\tcase %q:\n\t\treturn %s, true\n", f.tsName, val))
		}
		for _, g := range getters {
			val := "s." + g.goName + "()"
			if _, ok := isOptType(g.typ); ok {
				val += ".OptValue()"
			}
			b.WriteString(fmt.Sprintf("\tcase %q:\n\t\treturn %s, true\n", g.tsName, val))
		}
		b.WriteString("\t}\n\treturn nil, false\n}\n\n")

		b.WriteString(fmt.Sprintf("func (s *%s) SetField(name string, v rt.Value) bool {\n\tswitch name {\n", clsName))
		for _, f := range fields {
			conv := p.convertFieldExpr("v", Dyn, f.typ)
			b.WriteString(fmt.Sprintf("\tcase %q:\n\t\ts.%s = %s\n\t\treturn true\n", f.tsName, f.goName, conv))
		}
		for _, st := range setters {
			conv := p.convertFieldExpr("v", Dyn, st.typ)
			b.WriteString(fmt.Sprintf("\tcase %q:\n\t\ts.%s(%s)\n\t\treturn true\n", st.tsName, st.goName, conv))
		}
		b.WriteString("\t}\n\treturn false\n}\n\n")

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
		if len(methods) > 0 {
			b.WriteString(fmt.Sprintf("func (s *%s) HasMethod(name string) bool {\n\tswitch name {\n", clsName))
			var mnames []string
			for _, m := range methods {
				mnames = append(mnames, fmt.Sprintf("%q", m.tsName))
			}
			b.WriteString("\tcase " + strings.Join(mnames, ", ") + ":\n\t\treturn true\n")
			b.WriteString("\t}\n\treturn false\n}\n\n")

			b.WriteString(fmt.Sprintf("func (s *%s) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {\n\tswitch name {\n", clsName))
			for _, m := range methods {
				b.WriteString(fmt.Sprintf("\tcase %q:\n", m.tsName))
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
				call := fmt.Sprintf("s.%s(%s)", m.goName, strings.Join(callArgs, ", "))
				if m.retType == "" {
					b.WriteString(fmt.Sprintf("\t\t%s\n\t\treturn rt.Undefined, true\n", call))
				} else if _, ok := isOptType(m.retType); ok {
					b.WriteString(fmt.Sprintf("\t\treturn %s.OptValue(), true\n", call))
				} else {
					b.WriteString(fmt.Sprintf("\t\treturn %s, true\n", call))
				}
			}
			b.WriteString("\t}\n\treturn nil, false\n}\n\n")
		}
	}

	for i := 0; i < len(p.convOrder); i++ {
		key := p.convOrder[i]
		b.WriteString(p.convBodies[key])
		b.WriteString("\n")
	}
	content := body.String()
	imports := []string{"\t\"scriptgo/rt\""}
	var aliases []string
	for alias := range p.typesImports {
		aliases = append(aliases, alias)
	}
	sort.Strings(aliases)
	for _, alias := range aliases {
		if strings.Contains(content, alias+".") {
			imports = append(imports, fmt.Sprintf("\t%s %q", alias, p.typesImports[alias]))
		}
	}
	pkgName := p.PackageName
	if pkgName == "" {
		pkgName = "main"
	}
	return "// Code generated by scriptgo. DO NOT EDIT.\n\npackage " + pkgName + "\n\nimport (\n" + strings.Join(imports, "\n") + "\n)\n\nvar _ rt.Value\n\n" + content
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
	for decl, name := range p.classes {
		for b := p.base[decl]; b != nil; b = p.base[b] {
			if p.classes[b] == cls {
				add(name)
				break
			}
		}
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
	// Resolve every branch to a struct first (preferring already-bound workspace structs).
	branchStructs := make([]*structInfo, len(members))
	for i, b := range members {
		var st *structInfo
		if s := b.Symbol(); s != nil {
			if bi := p.lookupBoundType(s); bi != nil {
				if found := p.structOf(bi.goType); found != nil {
					if m.onBoundUse != nil {
						m.onBoundUse(bi.spec)
					}
					st = found
				}
			}
		}
		if st == nil {
			stName := p.resolveStruct(b, m)
			if stName == "" {
				return ""
			}
			st = p.structs[stName]
		}
		branchStructs[i] = st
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
	if bi, ok := p.wsUnionsByKey[key]; ok {
		if m.onBoundUse != nil {
			m.onBoundUse(bi.spec)
		}
		return bi.goType
	}
	// Do not define a new local discriminated union over foreign package structs
	// (Go forbids defining methods on types from another package).
	for _, st := range branchStructs {
		if strings.Contains(st.name, ".") {
			return ""
		}
	}

	var name string
	if al := t.Alias(); al != nil && al.Symbol() != nil && len(al.TypeArguments()) == 0 && !m.isLib(al.Symbol()) {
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
	if al := t.Alias(); al != nil && al.Symbol() != nil && len(al.TypeArguments()) == 0 && !m.isLib(al.Symbol()) {
		p.unionBySym[al.Symbol()] = name
	}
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
	fn := "as_" + strings.ReplaceAll(u.name, ".", "_")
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
	b.WriteString("\t}\n\treturn nil\n}\n")
	p.convOrder = append(p.convOrder, key)
	p.convBodies[key] = b.String()
	return fn
}

// npmDeclared reports whether every declaration of s lives in a third-party npm
// package (outside @types). Such object types are owned by a bound Go adapter,
// which exchanges them as dynamic values rather than scriptgo-shaped structs.
func (p *Plan) npmDeclared(s *ast.Symbol) bool {
	if s == nil || len(s.Declarations) == 0 {
		return false
	}
	for _, d := range s.Declarations {
		f := ast.GetSourceFileOfNode(d)
		if f == nil {
			return false
		}
		name := f.FileName()
		if !strings.Contains(name, "/node_modules/") || strings.Contains(name, "/node_modules/@types/") {
			return false
		}
	}
	return true
}

// isOpenShape reports whether t is an anonymous object type that a type
// guard narrows (see Plan.openShapes).
func (p *Plan) isOpenShape(t *checker.Type) bool {
	if !p.openShapesDone {
		p.openShapesDone = true
		p.openShapes = map[string]bool{}
		p.openSyms = map[*ast.Symbol]bool{}
		for _, m := range p.Modules {
			var visit func(n *ast.Node) bool
			visit = func(n *ast.Node) bool {
				if ast.IsObjectLiteralExpression(n) && hasAccessorMember(n) {
					if ct := p.c.GetContextualType(n, checker.ContextFlagsNone); ct != nil {
						p.markOpenType(ct)
					}
				}
				if ast.IsFunctionLike(n) && n.Type() != nil && n.Type().Kind == ast.KindTypePredicate {
					pred := n.Type().AsTypePredicateNode()
					if pred.ParameterName != nil && ast.IsIdentifier(pred.ParameterName) {
						for _, param := range n.Parameters() {
							if ast.IsIdentifier(param.Name()) && param.Name().Text() == pred.ParameterName.Text() {
								pt := p.c.GetTypeAtLocation(param.Name())
								if key := p.literalShapeKey(pt); key != "" {
									p.openShapes[key] = true
								}
							}
						}
					}
				}
				n.ForEachChild(visit)
				return false
			}
			m.File.AsNode().ForEachChild(visit)
		}
	}
	if len(p.openShapes) == 0 {
		return false
	}
	key := p.literalShapeKey(t)
	return key != "" && p.openShapes[key]
}

// literalShapeKey identifies an anonymous object type (a type literal) by its
// properties, or "" for other types. Separate `{ role: string }` literals are
// distinct checker types with the same key.
func (p *Plan) literalShapeKey(t *checker.Type) string {
	s := t.Symbol()
	if t.Flags()&checker.TypeFlagsObject == 0 || s == nil || s.Flags&ast.SymbolFlagsTypeLiteral == 0 {
		return ""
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
	return strings.Join(parts, ";")
}

func hasAccessorMember(ol *ast.Node) bool {
	for _, m := range ol.AsObjectLiteralExpression().Properties.Nodes {
		if ast.IsGetAccessorDeclaration(m) || ast.IsSetAccessorDeclaration(m) {
			return true
		}
	}
	return false
}

// markOpenType records the named types an accessor-backed object stands
// for: its alias or interface, and the interfaces that alias is built from
// (Omit<AgentState, ...> & {...} marks AgentState too).
func (p *Plan) markOpenType(t *checker.Type) {
	var syms []*ast.Symbol
	if al := t.Alias(); al != nil && al.Symbol() != nil {
		syms = append(syms, al.Symbol())
	}
	if s := t.Symbol(); s != nil && s.Flags&(ast.SymbolFlagsInterface|ast.SymbolFlagsTypeAlias) != 0 {
		syms = append(syms, s)
	}
	for _, s := range syms {
		if p.openSyms[s] {
			continue
		}
		p.openSyms[s] = true
		for _, d := range s.Declarations {
			if ast.IsTypeAliasDeclaration(d) {
				p.markTopRefs(d.Type())
			}
		}
	}
}

func (p *Plan) markTopRefs(tn *ast.Node) {
	if tn == nil {
		return
	}
	switch {
	case tn.Kind == ast.KindParenthesizedType:
		p.markTopRefs(tn.AsParenthesizedTypeNode().Type)
	case tn.Kind == ast.KindIntersectionType:
		for _, x := range tn.AsIntersectionTypeNode().Types.Nodes {
			p.markTopRefs(x)
		}
	case tn.Kind == ast.KindTypeReference:
		ref := tn.AsTypeReferenceNode()
		s := p.c.GetSymbolAtLocation(ref.TypeName)
		if s == nil {
			return
		}
		if s.Flags&ast.SymbolFlagsAlias != 0 {
			if t := p.c.GetAliasedSymbol(s); t != nil {
				s = t
			}
		}
		switch s.Name {
		case "Omit", "Pick", "Partial", "Readonly", "Required":
			if ref.TypeArguments != nil && len(ref.TypeArguments.Nodes) > 0 {
				p.markTopRefs(ref.TypeArguments.Nodes[0])
			}
			return
		}
		if !p.openSyms[s] && s.Flags&(ast.SymbolFlagsInterface|ast.SymbolFlagsTypeAlias) != 0 {
			p.openSyms[s] = true
			for _, d := range s.Declarations {
				if ast.IsTypeAliasDeclaration(d) {
					p.markTopRefs(d.Type())
				}
			}
		}
	}
}
