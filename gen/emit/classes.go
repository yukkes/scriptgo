package emit

import (
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
)

type field struct {
	name, tsName, tsParamName, typ string
	init                           *ast.Node
	param                          bool
	computedKey                    string // Go expression for symbol/string key, when computed
}

type boundBaseRef struct {
	goType string
	field  string
}

type classMethodInfo struct {
	tsName     string
	goName     string
	paramTypes []string
	retType    string
}

func (e *Emitter) computedMemberKey(nameNode *ast.Node) (goIdent, keyExpr string, ok bool) {
	if !ast.IsComputedPropertyName(nameNode) {
		return "", "", false
	}
	ex := nameNode.AsComputedPropertyName().Expression
	if ast.IsIdentifier(ex) {
		return "sym_" + ex.Text(), e.identifier(ex).c, true
	}
	if ast.IsStringLiteral(ex) {
		return e.plan.memberGoName(ex.Text()), strconv.Quote(ex.Text()), true
	}
	if ast.IsPropertyAccessExpression(ex) {
		if id, lib := e.libIdentifier(ex.Expression()); lib && id == "Symbol" {
			switch ex.Name().Text() {
			case "asyncIterator":
				return "AsyncIterator", "rt.SymbolIterator", true
			case "iterator":
				return "Iterator", "rt.SymbolIterator", true
			}
		}
	}
	return "", "", false
}

// baseTypeArgs returns the Go type argument list (e.g. "[T]" or "[A, B]")
// passed to a generic base class in an extends clause, or "" if non-generic.
func (e *Emitter) baseTypeArgs(n *ast.Node) string {
	base := e.plan.base[n]
	if base == nil || len(base.TypeParameters()) == 0 {
		return ""
	}
	cd := n.AsClassDeclaration()
	if cd.HeritageClauses != nil {
		for _, hc := range cd.HeritageClauses.Nodes {
			if hc.AsHeritageClause().Token != ast.KindExtendsKeyword {
				continue
			}
			for _, t := range hc.AsHeritageClause().Types.Nodes {
				eta := t.AsExpressionWithTypeArguments()
				if eta.TypeArguments != nil && len(eta.TypeArguments.Nodes) > 0 {
					var args []string
					for _, ta := range eta.TypeArguments.Nodes {
						gt := e.m.goType(e.c.GetTypeFromTypeNode(ta))
						if gt == "" {
							gt = Dyn
						}
						args = append(args, gt)
					}
					for len(args) < len(base.TypeParameters()) {
						args = append(args, Dyn)
					}
					return "[" + strings.Join(args, ", ") + "]"
				}
			}
		}
	}
	var args []string
	for range base.TypeParameters() {
		args = append(args, Dyn)
	}
	return "[" + strings.Join(args, ", ") + "]"
}

func privateGoName(text string) string {
	return "priv_" + strings.TrimPrefix(text, "#")
}

// staticFields lists static property declarations of a class.
func (e *Emitter) staticFields(n *ast.Node) []field {
	var out []field
	for _, member := range n.Members() {
		if !ast.IsPropertyDeclaration(member) || !ast.HasSyntacticModifier(member, ast.ModifierFlagsStatic) {
			continue
		}
		if ast.IsIdentifier(member.Name()) {
			out = append(out, field{
				name:   e.plan.memberGoName(member.Name().Text()),
				tsName: member.Name().Text(),
				typ:    e.paramType(member),
				init:   member.Initializer(),
			})
		} else if ast.IsPrivateIdentifier(member.Name()) {
			out = append(out, field{
				name:   privateGoName(member.Name().Text()),
				tsName: member.Name().Text(),
				typ:    e.paramType(member),
				init:   member.Initializer(),
			})
		} else {
			e.fail(member, "computed static field")
		}
	}
	return out
}

// boundBaseClass resolves `class X extends BoundClass` (e.g. EventEmitter, Error).
func (e *Emitter) boundBaseClass(n *ast.Node) (*boundClassInfo, string) {
	ext := e.plan.extendsExpression(n)
	if ext == nil || e.plan.base[n] != nil {
		return nil, ""
	}
	if id, lib := e.libIdentifier(ext); lib {
		switch id {
		case "Error":
			return &boundClassInfo{goType: "*rt.Error", newFunc: "rt.NewError"}, "Error"
		case "TypeError":
			return &boundClassInfo{goType: "*rt.Error", newFunc: "rt.NewTypeError"}, "Error"
		case "RangeError":
			return &boundClassInfo{goType: "*rt.Error", newFunc: "rt.NewRangeError"}, "Error"
		case "SyntaxError":
			return &boundClassInfo{goType: "*rt.Error", newFunc: "rt.NewSyntaxError"}, "Error"
		}
	}
	var bi *boundClassInfo
	if ast.IsIdentifier(ext) {
		sym := e.c.GetSymbolAtLocation(ext)
		if ref, ok := e.plan.boundSyms[sym]; ok && !ref.isNamespace {
			goName := GoExportName(ref.exportName)
			goType := "*" + ref.spec.Alias + "." + goName
			if custom, ok := ref.spec.Types[ref.exportName]; ok {
				if strings.Contains(custom, ".") {
					goType = custom
				} else if strings.HasPrefix(custom, "*") {
					goType = "*" + ref.spec.Alias + "." + custom[1:]
				} else {
					goType = ref.spec.Alias + "." + custom
				}
			}
			bi = &boundClassInfo{spec: ref.spec, goType: goType, newFunc: ref.spec.Alias + ".New" + goName}
		} else if sym != nil {
			bi = e.plan.lookupBoundType(sym)
		}
	}
	if bi == nil {
		if t := e.c.GetTypeAtLocation(ext); t != nil && t.Symbol() != nil {
			bi = e.plan.lookupBoundType(t.Symbol())
		}
	}
	if bi == nil {
		return nil, ""
	}
	bare := strings.TrimPrefix(bi.goType, "*")
	if dot := strings.LastIndexByte(bare, '.'); dot >= 0 {
		return bi, bare[dot+1:]
	}
	return bi, bare
}

// fields lists a class's own fields in the order JavaScript defines them:
// the constructor's parameter properties first, then the property
// declarations, as TypeScript emits them with class-field semantics.
func (e *Emitter) fields(n *ast.Node) (fields []field, ctor *ast.Node) {
	var params []field
	for _, member := range n.Members() {
		switch {
		case ast.IsPropertyDeclaration(member):
			if ast.HasSyntacticModifier(member, ast.ModifierFlagsStatic) {
				continue
			}
			if ast.IsIdentifier(member.Name()) {
				fields = append(fields, field{name: e.plan.memberGoName(member.Name().Text()), tsName: member.Name().Text(), typ: e.paramType(member), init: member.Initializer()})
			} else if ast.IsPrivateIdentifier(member.Name()) {
				fields = append(fields, field{name: privateGoName(member.Name().Text()), tsName: member.Name().Text(), typ: e.paramType(member), init: member.Initializer()})
			} else if goIdent, keyExpr, ok := e.computedMemberKey(member.Name()); ok {
				fields = append(fields, field{name: goIdent, tsName: goIdent, typ: e.paramType(member), init: member.Initializer(), computedKey: keyExpr})
			} else {
				e.fail(member, "computed or private field name")
			}
		case ast.IsConstructorDeclaration(member):
			if member.Body() == nil {
				continue
			}
			ctor = member
			for _, p := range member.Parameters() {
				if ast.IsParameterPropertyDeclaration(p, member) && ast.IsIdentifier(p.Name()) {
					params = append(params, field{name: e.plan.memberGoName(p.Name().Text()), tsName: p.Name().Text(), tsParamName: p.Name().Text(), typ: e.paramType(p), param: true})
				}
			}
		}
	}
	return append(params, fields...), ctor
}

// allFields lists the fields of a class and its bases, base fields first:
// the order console.log prints them in.
func (e *Emitter) allFields(n *ast.Node) []field {
	var out []field
	if base := e.plan.base[n]; base != nil {
		out = e.allFields(base)
	}
	own, _ := e.fields(n)
	return append(out, own...)
}

// constructorOf finds the constructor that runs for `new` of a class: its
// own, or the nearest base's when it declares none.
func (e *Emitter) constructorOf(n *ast.Node) *ast.Node {
	for c := n; c != nil; c = e.plan.base[c] {
		if _, ctor := e.fields(c); ctor != nil {
			return ctor
		}
	}
	return nil
}

func (e *Emitter) classDeclaration(n *ast.Node) {
	if e.plan.nameOf(n) == "" {
		e.fail(n, "anonymous class")
	}
	boundBase, boundBaseField := e.boundBaseClass(n)
	if e.plan.extendsExpression(n) != nil && e.plan.base[n] == nil && boundBase == nil {
		e.fail(n, "class extending a library class")
	}
	if boundBase != nil {
		if boundBase.spec != nil {
			e.useAlias(boundBase.spec.Alias, boundBase.spec.Package)
		}
		e.plan.boundBases[e.plan.nameOf(n)] = boundBaseRef{goType: boundBase.goType, field: boundBaseField}
	}
	name := e.plan.nameOf(n)
	hier := e.plan.inHierarchy(n)
	base := e.plan.base[n]
	// A base class from another workspace package that is itself held through
	// an interface (pkg.BaseLike): the subclass embeds it, initializes it in
	// place and points its self at the subclass, so the base's own calls reach
	// overrides here.
	wsBaseLike, wsBaseName := e.workspaceHierBase(boundBase)
	defer e.pushTypeParams(n)()
	fields, ctor := e.fields(n)
	sfields := e.staticFields(n)
	tp, tpUse := e.typeParams(n)
	baseTA := e.baseTypeArgs(n)

	for _, sf := range sfields {
		if sf.init != nil {
			e.line("var %s_%s %s = %s", name, sf.name, sf.typ, e.coerce(e.expr(sf.init), sf.typ, sf.init))
		} else {
			e.line("var %s_%s %s", name, sf.name, sf.typ)
		}
	}
	if len(sfields) > 0 {
		e.line("")
	}

	if hier {
		// The interface every value of the class is held through.
		e.line("type %sLike%s interface {", name, tp)
		if base != nil {
			e.line("\t%sLike%s", e.plan.nameOf(base), baseTA)
		}
		if wsBaseLike != "" {
			e.line("\t%s", wsBaseLike)
		}
		e.line("\tAs%s() *%s%s", name, name, tpUse)
		for _, m := range n.Members() {
			if method, sig, ok := e.instanceMethod(n, m); ok {
				if base != nil && e.hasBaseMethod(base, method) {
					continue
				}
				e.line("\t%s(%s)%s", method, strings.Join(sig.types, ", "), retSuffix(sig.ret))
			}
		}
		e.line("}")
		e.line("")
	}
	e.line("type %s%s struct {", name, tp)
	if base != nil {
		e.line("\t%s%s", e.plan.nameOf(base), baseTA)
	} else {
		if boundBase != nil {
			e.line("\t%s", boundBase.goType)
		}
		if hier {
			// The most derived object: methods called on this dispatch through it.
			e.line("\tself %sLike%s", name, tpUse)
		}
	}
	for _, f := range fields {
		e.line("\t%s %s", f.name, f.typ)
	}
	e.line("}")
	e.line("")
	if hier {
		e.line("func (this *%s%s) As%s() *%s%s { return this }", name, tpUse, name, name, tpUse)
		e.line("")
		if base == nil {
			// Subclasses in other packages set the most derived object.
			e.line("func (this *%s%s) SetSelf_(s %sLike%s) { this.self = s }", name, tpUse, name, tpUse)
			e.line("")
		}
	}
	if tp != "" {
		e.line("type is_%s interface { is_%s() }", name, name)
		e.line("func (this *%s%s) is_%s() {}", name, tpUse, name)
		e.line("")
	}

	// Construction: New allocates and runs the init function, which runs the
	// base's init at super(...) and then this class's field initializers.
	runs := e.constructorOf(n)
	sig := signature{}
	implicitBoundCtor := false
	if runs != nil {
		sig = e.signature(runs)
	} else if ctor == nil && boundBase != nil {
		implicitBoundCtor = true
		sig.params = "args_rest ...rt.Value"
		sig.names = []string{"args"}
		sig.types = []string{"...rt.Value"}
	}
	e.line("func New%s%s(%s) *%s%s {", name, tp, sig.params, name, tpUse)
	e.indent++
	e.line("this := &%s%s{}", name, tpUse)
	if hier {
		e.line("this.self = this")
	}
	if wsBaseLike != "" {
		e.line("this.%s = &%s{}", boundBaseField, strings.TrimPrefix(boundBase.goType, "*"))
		e.line("this.%s.SetSelf_(this)", boundBaseField)
	}
	e.line("this.Init_%s(%s)", name, callArgs(sig))
	e.line("return this")
	e.indent--
	e.line("}")
	e.line("")

	e.line("func (this *%s%s) Init_%s(%s) {", name, tpUse, name, sig.params)
	e.indent++
	for _, l := range sig.prologue {
		e.line("%s", l)
	}
	for _, d := range sig.defaults {
		e.line("var %s %s", d.name, d.typ)
		e.line("if %s_opt.Ok {", d.name)
		e.indent++
		e.line("%s = %s_opt.V", d.name, d.name)
		e.indent--
		e.line("} else {")
		e.indent++
		e.line("%s = %s", d.name, e.coerce(e.expr(d.init), d.typ, d.init))
		e.indent--
		e.line("}")
	}
	initFields := func() {
		for _, f := range fields {
			if f.init != nil {
				e.line("this.%s = %s", f.name, e.coerce(e.expr(f.init), f.typ, f.init))
			} else if f.param {
				e.line("this.%s = %s", f.name, GoName(f.tsParamName))
			}
		}
	}
	switch {
	case ctor == nil && base != nil:
		// The implicit constructor passes its arguments on to the base.
		e.line("this.%s.Init_%s(%s)", e.plan.nameOf(base), e.plan.nameOf(base), callArgs(sig))
		initFields()
	case ctor == nil && boundBase != nil:
		if implicitBoundCtor && boundBase.goType == "*rt.Error" {
			e.line("var _msg string")
			e.line("if len(args_rest) > 0 && !rt.IsNullish(args_rest[0]) { _msg = rt.ToString(args_rest[0]) }")
			e.line("if len(args_rest) > 1 { this.%s = %s(_msg, args_rest[1:]...) } else { this.%s = %s(_msg) }", boundBaseField, boundBase.newFunc, boundBaseField, boundBase.newFunc)
			e.line("this.%s.Name = %q", boundBaseField, name)
		} else if wsBaseLike != "" {
			e.line("this.%s.Init_%s()", boundBaseField, wsBaseName)
		} else if implicitBoundCtor {
			e.line("this.%s = %s(args_rest...)", boundBaseField, boundBase.newFunc)
		} else if boundBase.goType == "*rt.Error" {
			e.line("this.%s = %s(\"\")", boundBaseField, boundBase.newFunc)
		} else {
			e.line("this.%s = %s()", boundBaseField, boundBase.newFunc)
		}
		initFields()
	case ctor == nil:
		initFields()
	default:
		e.returnType = append(e.returnType, "")
		if base == nil && boundBase == nil {
			initFields()
		}
		for _, s := range ctor.Body().Statements() {
			if ast.IsReturnStatement(s) {
				e.fail(s, "return in constructor")
			}
			if isSuperCall(s) {
				call := s.Expression()
				if wsBaseLike != "" {
					e.line("this.%s.Init_%s(%s)", boundBaseField, wsBaseName,
						e.arguments(call.Arguments(), e.c.GetResolvedSignature(call), call))
				} else if boundBase != nil {
					if boundBase.goType == "*rt.Error" && len(call.Arguments()) == 0 {
						e.line("this.%s = %s(\"\")", boundBaseField, boundBase.newFunc)
					} else {
						e.line("this.%s = %s(%s)", boundBaseField, boundBase.newFunc,
							e.boundArguments(call.Arguments(), e.c.GetResolvedSignature(call), call))
					}
				} else {
					e.line("this.%s.Init_%s(%s)", e.plan.nameOf(base), e.plan.nameOf(base),
						e.arguments(call.Arguments(), e.c.GetResolvedSignature(call), call))
				}
				initFields()
				continue
			}
			e.statement(s)
		}
		e.returnType = e.returnType[:len(e.returnType)-1]
	}
	e.indent--
	e.line("}")
	e.line("")

	for _, member := range n.Members() {
		isGet, isSet := ast.IsGetAccessorDeclaration(member), ast.IsSetAccessorDeclaration(member)
		if !ast.IsMethodDeclaration(member) && !isGet && !isSet {
			continue
		}
		if member.Body() == nil {
			continue
		}
		method := ""
		if ast.IsIdentifier(member.Name()) || ast.IsPrivateIdentifier(member.Name()) {
			method = e.methodName(member)
		} else if goIdent, _, ok := e.computedMemberKey(member.Name()); ok {
			method = goIdent
		} else {
			e.fail(member, "computed method name")
		}
		msig := e.methodSignature(n, member)
		if ast.HasSyntacticModifier(member, ast.ModifierFlagsStatic) {
			e.line("func %s_%s%s(%s)%s {", name, method, tp, msig.params, retSuffix(msig.ret))
		} else {
			e.line("func (this *%s%s) %s(%s)%s {", name, tpUse, method, msig.params, retSuffix(msig.ret))
		}
		e.emitFuncBody(member, member.Body(), msig)
		e.line("}")
		e.line("")
	}

	// console.log prints an instance as `Name { field: value }`, base fields
	// first. Also record the class's fields so GetField/SetField can be emitted
	// if the class ever enters rt.Value.
	var names, values []string
	var cfields []structField
	var collectFields func(c *ast.Node, prefix string)
	collectFields = func(c *ast.Node, prefix string) {
		if b := e.plan.base[c]; b != nil {
			collectFields(b, prefix+e.plan.nameOf(b)+".")
		}
		own, _ := e.fields(c)
		for _, f := range own {
			sel := prefix + f.name
			names = append(names, `"`+f.tsName+`"`)
			values = append(values, "this."+sel)
			cfields = append(cfields, structField{tsName: f.tsName, goName: sel, typ: f.typ})
		}
	}
	collectFields(n, "")
	if tp == "" {
		e.plan.classFields[name] = cfields
		e.recordClassMethods(n, name)
		if n.AsClassDeclaration().HeritageClauses != nil {
			for _, hc := range n.AsClassDeclaration().HeritageClauses.Nodes {
				if hc.AsHeritageClause().Token == ast.KindImplementsKeyword {
					e.plan.markDynClass("*" + name)
					break
				}
			}
		}
	}
	displayName := "default"
	if n.Name() != nil {
		displayName = n.Name().Text()
	}
	e.line("func (this *%s%s) InspectFields() (string, []string, []rt.Value) {", name, tpUse)
	e.line("\treturn %q, []string{%s}, []rt.Value{%s}", displayName, strings.Join(names, ", "), strings.Join(values, ", "))
	e.line("}")
	e.line("")
}

func (e *Emitter) recordClassMethods(n *ast.Node, clsName string) {
	var chain []*ast.Node
	for c := n; c != nil; c = e.plan.base[c] {
		chain = append(chain, c)
	}
	// Walk root-to-derived so derived overrides win.
	var methods []classMethodInfo
	var getters, setters []structField
	for i := len(chain) - 1; i >= 0; i-- {
		c := chain[i]
		for _, m := range c.Members() {
			if ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) || m.Body() == nil || m.Name() == nil || !ast.IsIdentifier(m.Name()) {
				continue
			}
			tsName := m.Name().Text()
			switch {
			case ast.IsMethodDeclaration(m):
				// Generic methods are emitted with erased type parameters,
				// which is also how a dynamic call reaches them.
				savedErase := e.m.eraseTypeParams
				if len(m.TypeParameters()) > 0 {
					e.m.eraseTypeParams = true
				}
				msig := e.methodSignature(c, m)
				e.m.eraseTypeParams = savedErase
				methods = append(methods, classMethodInfo{
					tsName:     tsName,
					goName:     e.methodName(m),
					paramTypes: msig.types,
					retType:    msig.ret,
				})
			case ast.IsGetAccessorDeclaration(m):
				msig := e.methodSignature(c, m)
				getters = append(getters, structField{tsName: tsName, goName: e.methodName(m), typ: msig.ret})
			case ast.IsSetAccessorDeclaration(m):
				msig := e.methodSignature(c, m)
				if len(msig.types) == 1 {
					setters = append(setters, structField{tsName: tsName, goName: e.methodName(m), typ: msig.types[0]})
				}
			}
		}
	}
	e.plan.classMethods[clsName] = methods
	e.plan.classGetters[clsName] = getters
	e.plan.classSetters[clsName] = setters
}

// hasBaseMethod reports whether any ancestor class declares an instance method named goMethod.
func (e *Emitter) hasBaseMethod(base *ast.Node, goMethod string) bool {
	for b := base; b != nil; b = e.plan.base[b] {
		for _, m := range b.Members() {
			if mn, _, ok := e.instanceMethod(b, m); ok && mn == goMethod {
				return true
			}
		}
	}
	return false
}

// methodSignature builds a class method signature, using trailing `...rt.Value`
// for methods whose parameter counts differ across overrides in a class hierarchy.
func (e *Emitter) methodSignature(cls, member *ast.Node) signature {
	sig := e.signature(member)
	if !ast.IsMethodDeclaration(member) || ast.HasSyntacticModifier(member, ast.ModifierFlagsStatic) || member.Name() == nil || !ast.IsIdentifier(member.Name()) {
		return sig
	}
	baseCount, ok := e.plan.varOverrideArity(cls, member.Name().Text())
	if ok {
		var newNames, newTypes, parts, extraPrologue []string
		for i := 0; i < baseCount && i < len(sig.names); i++ {
			newNames = append(newNames, sig.names[i])
			newTypes = append(newTypes, sig.types[i])
			parts = append(parts, sig.names[i]+" "+sig.types[i])
		}
		newNames = append(newNames, "_extra")
		newTypes = append(newTypes, "...rt.Value")
		parts = append(parts, "_extra ...rt.Value")
		for i := baseCount; i < len(sig.names); i++ {
			idx := i - baseCount
			pn := sig.names[i]
			pt := sig.types[i]
			extraPrologue = append(extraPrologue, "var "+pn+" "+pt)
			extraPrologue = append(extraPrologue, "if len(_extra) > "+strconv.Itoa(idx)+" && !rt.IsNullish(_extra["+strconv.Itoa(idx)+"]) { "+pn+" = "+e.plan.convertFieldExpr("_extra["+strconv.Itoa(idx)+"]", Dyn, pt)+" }")
		}
		sig.names = newNames
		sig.types = newTypes
		sig.params = strings.Join(parts, ", ")
		sig.prologue = append(extraPrologue, sig.prologue...)
	}
	// If this derived method overrides a base method whose Go parameter type is
	// broader (e.g. base generic optional `result?: R` -> `rt.Value`, while
	// derived narrows to `*AssistantMessage`), match the base parameter type
	// and convert in the prologue so Go interface implementation succeeds.
	if base := e.plan.base[cls]; base != nil {
		goMethod := e.methodName(member)
		var baseSig signature
		foundBase := false
		for b := base; b != nil && !foundBase; b = e.plan.base[b] {
			pop := e.pushTypeParams(b)
			for _, bm := range b.Members() {
				if mn, bs, ok := e.instanceMethod(b, bm); ok && mn == goMethod {
					baseSig = bs
					foundBase = true
					break
				}
			}
			pop()
		}
		if foundBase {
			changed := false
			var parts, convPrologue []string
			newNames := append([]string(nil), sig.names...)
			newTypes := append([]string(nil), sig.types...)
			for i := 0; i < len(newNames); i++ {
				if i < len(baseSig.types) && baseSig.types[i] == Dyn && newTypes[i] != Dyn && !strings.HasPrefix(newTypes[i], "...") {
					origName := newNames[i]
					origType := newTypes[i]
					rawName := origName + "_raw"
					newNames[i] = rawName
					newTypes[i] = Dyn
					convPrologue = append(convPrologue, "var "+origName+" "+origType+" = "+e.plan.convertFieldExpr(rawName, Dyn, origType))
					changed = true
				}
				if strings.HasPrefix(newTypes[i], "...") {
					parts = append(parts, newNames[i]+" "+newTypes[i])
				} else {
					parts = append(parts, newNames[i]+" "+newTypes[i])
				}
			}
			if changed {
				sig.names = newNames
				sig.types = newTypes
				sig.params = strings.Join(parts, ", ")
				sig.prologue = append(convPrologue, sig.prologue...)
			}
		}
	}
	return sig
}

// instanceMethod reports a member that is an instance method (including abstract
// methods) or accessor, with its Go method name and signature.
func (e *Emitter) instanceMethod(cls, m *ast.Node) (string, signature, bool) {
	isGet, isSet := ast.IsGetAccessorDeclaration(m), ast.IsSetAccessorDeclaration(m)
	isAbstract := ast.IsMethodDeclaration(m) && ast.HasSyntacticModifier(m, ast.ModifierFlagsAbstract)
	if (!ast.IsMethodDeclaration(m) && !isGet && !isSet) || (m.Body() == nil && !isAbstract) || ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) {
		return "", signature{}, false
	}
	if ast.IsIdentifier(m.Name()) || ast.IsPrivateIdentifier(m.Name()) {
		return e.methodName(m), e.methodSignature(cls, m), true
	}
	if goIdent, _, ok := e.computedMemberKey(m.Name()); ok {
		return goIdent, e.methodSignature(cls, m), true
	}
	e.fail(m, "computed method name")
	return "", signature{}, false
}

func (e *Emitter) methodName(m *ast.Node) string {
	if ast.IsPrivateIdentifier(m.Name()) {
		base := privateGoName(m.Name().Text())
		switch {
		case ast.IsGetAccessorDeclaration(m):
			return "get_" + base
		case ast.IsSetAccessorDeclaration(m):
			return "set_" + base
		}
		return base
	}
	switch {
	case ast.IsGetAccessorDeclaration(m):
		return "Get_" + m.Name().Text()
	case ast.IsSetAccessorDeclaration(m):
		return "Set_" + m.Name().Text()
	}
	return e.plan.memberGoName(m.Name().Text())
}

func callArgs(sig signature) string {
	args := make([]string, len(sig.names))
	for i, name := range sig.names {
		args[i] = name
		if strings.HasPrefix(sig.types[i], "...") {
			args[i] = name + "_rest..."
		}
	}
	return strings.Join(args, ", ")
}

func isSuperCall(s *ast.Node) bool {
	if !ast.IsExpressionStatement(s) {
		return false
	}
	x := s.Expression()
	return ast.IsCallExpression(x) && x.Expression().Kind == ast.KindSuperKeyword
}

// declaringClass is the class declaration that declares a member symbol.
func (e *Emitter) declaringClass(s *ast.Symbol) *ast.Node {
	d := e.plan.declarationOf(s)
	for d != nil && !ast.IsClassDeclaration(d) {
		d = d.Parent
	}
	return d
}

// workspaceHierBase returns the interface type (pkg.BaseLike) and Go name of a
// base class emitted by another workspace package in a class hierarchy, or
// "" when bi is not such a class.
func (e *Emitter) workspaceHierBase(bi *boundClassInfo) (string, string) {
	if bi == nil || bi.spec == nil || !bi.spec.workspace || !strings.HasPrefix(bi.goType, "*") {
		return "", ""
	}
	qual := strings.TrimPrefix(bi.goType, "*")
	like := qual + "Like"
	for _, info := range e.plan.boundTypes {
		if info.goType == like {
			return like, qual[strings.LastIndexByte(qual, '.')+1:]
		}
	}
	return "", ""
}
