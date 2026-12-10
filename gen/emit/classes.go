package emit

import (
	"fmt"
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
	keyExpr    string // Go expression of a computed (symbol) key, if any
	goName     string
	paramTypes []string
	retType    string
	owner      *ast.Node // the class declaring it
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
			case "dispose":
				return "SymbolDispose", "rt.SymbolDispose", true
			case "asyncDispose":
				return "SymbolAsyncDispose", "rt.SymbolAsyncDispose", true
			}
		}
	}
	return "", "", false
}

// baseTypeArgs returns the Go type argument list (e.g. "[T]" or "[A, B]")
// passed to a generic base class in an extends clause, or "" if non-generic.
func (e *Emitter) baseTypeArgs(n *ast.Node) string {
	base := e.plan.base[n]
	if base == nil || len(e.plan.classTypeParams(base)) == 0 {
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
					for len(args) < len(e.plan.classTypeParams(base)) {
						args = append(args, Dyn)
					}
					return "[" + strings.Join(args, ", ") + "]"
				}
			}
		}
	}
	var args []string
	for range e.plan.classTypeParams(base) {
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
		if member.Kind == ast.KindClassStaticBlockDeclaration {
			e.fail(member, "class static block")
			continue
		}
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
		case "EvalError":
			return &boundClassInfo{goType: "*rt.Error", newFunc: "rt.NewEvalError"}, "Error"
		case "ReferenceError":
			return &boundClassInfo{goType: "*rt.Error", newFunc: "rt.NewReferenceError"}, "Error"
		case "URIError":
			return &boundClassInfo{goType: "*rt.Error", newFunc: "rt.NewURIError"}, "Error"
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
			if ast.HasSyntacticModifier(member, ast.ModifierFlagsAmbient) && member.Initializer() == nil && !ast.IsIdentifier(member.Name()) {
				// `declare readonly [BRAND]?: T`: a type-only member.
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

// checkUnsupportedClassFeatures fails explicitly on class features that the
// emitter does not yet translate instead of silently dropping them.
func (e *Emitter) checkUnsupportedClassFeatures(n *ast.Node) {
	if ast.HasDecorators(n) {
		e.fail(n, "decorator")
	}
	for _, member := range n.Members() {
		if member.Kind == ast.KindClassStaticBlockDeclaration {
			e.fail(member, "class static block")
		}
		if ast.HasDecorators(member) {
			e.fail(member, "decorator")
		}
		if ast.IsPropertyDeclaration(member) && ast.HasSyntacticModifier(member, ast.ModifierFlagsAccessor) {
			e.fail(member, "auto-accessor property")
		}
		if ast.IsMethodDeclaration(member) || ast.IsConstructorDeclaration(member) || ast.IsSetAccessorDeclaration(member) {
			for _, p := range member.Parameters() {
				if ast.HasDecorators(p) {
					e.fail(p, "decorator")
				}
			}
		}
	}
}

func (e *Emitter) classDeclaration(n *ast.Node) {
	if e.plan.nameOf(n) == "" {
		e.fail(n, "anonymous class")
	}
	e.checkUnsupportedClassFeatures(n)
	e.leadingComments(n)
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
	var tp, tpUse string
	if e.plan.classKeepsGenerics(n) {
		defer e.pushTypeParams(n)()
		tp, tpUse = e.typeParams(n)
	} else if len(n.TypeParameters()) > 0 {
		savedErase := e.m.eraseTypeParams
		e.m.eraseTypeParams = true
		defer func() { e.m.eraseTypeParams = savedErase }()
	}
	fields, ctor := e.fields(n)
	sfields := e.staticFields(n)
	baseTA := e.baseTypeArgs(n)

	late := e.hasLateStatics(n)
	for _, sf := range sfields {
		if sf.init != nil && late {
			// Initialized where the class is in the module's code
			// (staticInits), which may read what runs before it.
			e.line("var %s_%s %s", name, sf.name, sf.typ)
		} else if sf.init != nil {
			e.line("var %s_%s %s = %s", name, sf.name, sf.typ, e.coerce(e.expr(sf.init), sf.typ, sf.init))
		} else {
			e.line("var %s_%s %s", name, sf.name, sf.typ)
		}
	}
	if len(sfields) > 0 {
		e.line("")
	}

	if hier {
		// When extending a class from another workspace package that itself
		// uses a Like interface (e.g. ContainerLike), embed it so inherited
		// methods (render, addChild, ...) are available through this interface.
		var boundBaseLike string
		var boundBaseOwner *Plan
		var boundBaseDecl *ast.Node
		if base == nil && boundBase != nil && boundBase.spec != nil && strings.HasPrefix(boundBase.spec.Alias, "ws_") {
			if x := e.plan.extendsExpression(n); x != nil {
				if owner := e.plan.planByAlias(boundBase.spec.Alias); owner != nil {
					if sym := e.c.GetSymbolAtLocation(x); sym != nil {
						if bdecl := owner.declarationOf(sym); bdecl != nil && owner.inHierarchy(bdecl) {
							boundBaseLike = owner.wsAlias + "." + owner.nameOf(bdecl) + "Like"
							boundBaseOwner = owner
							boundBaseDecl = bdecl
						}
					}
				}
			}
		}
		// The interface every value of the class is held through.
		e.line("type %sLike%s interface {", name, tp)
		if base != nil {
			e.line("\t%sLike%s", e.plan.nameOf(base), baseTA)
		} else if boundBaseLike != "" {
			e.line("\t%s", boundBaseLike)
		}
		e.line("\tAs_%s() *%s%s", name, name, tpUse)
		for _, m := range n.Members() {
			if method, sig, ok := e.instanceMethod(n, m); ok {
				if base != nil && e.hasBaseMethod(base, method) {
					continue
				}
				if boundBaseDecl != nil && hasWorkspaceBaseMethod(boundBaseOwner, boundBaseDecl, method) {
					continue
				}
				e.line("\t%s(%s)%s", method, strings.Join(sig.types, ", "), retSuffix(sig.ret))
			}
		}
		e.line("}")
		e.line("")
	}
	e.line("type %s%s struct {", name, tp)
	switch {
	case base != nil:
		e.line("\t%s%s", e.plan.nameOf(base), baseTA)
	case boundBase != nil:
		e.line("\t%s", boundBase.goType)
	}
	if hier && base == nil {
		// The most derived object: methods called on this dispatch through it.
		e.line("\tself %sLike%s", name, tpUse)
	}
	if base == nil && e.plan.hierarchyHooked(n) {
		// Members the program replaces at run time (hooks.go).
		e.line("\trt.ScriptgoOverrides")
	}
	// A field a program base class already declares with the same Go type
	// (an abstract field given its value here) is that base field: declaring
	// it again would leave the base's methods reading their own copy.
	inherited := map[string]string{}
	for b := base; b != nil; b = e.plan.base[b] {
		own, _ := e.fields(b)
		for _, f := range own {
			if _, ok := inherited[f.name]; !ok {
				inherited[f.name] = f.typ
			}
		}
	}
	for _, f := range fields {
		if t, ok := inherited[f.name]; ok && t == f.typ {
			continue
		}
		e.line("\t%s %s", f.name, f.typ)
	}
	e.line("}")
	e.line("")
	if hier {
		e.line("func (this *%s%s) As_%s() *%s%s { return this }", name, tpUse, name, name, tpUse)
		if base == nil {
			e.line("func (this *%s%s) SetSelf(s %sLike%s) { this.self = s }", name, tpUse, name, tpUse)
		}
		e.line("")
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
	implicitErrorCtor := false
	if runs != nil {
		sig = e.signature(runs)
	} else if ctor == nil && boundBase != nil && boundBase.goType == "*rt.Error" {
		implicitErrorCtor = true
		sig.params = "args_rest ...rt.Value"
		sig.names = []string{"args"}
		sig.types = []string{"...rt.Value"}
	}
	// No constructor in the class or its program bases, over an adapter or
	// another package's class: the implicit constructor passes its arguments
	// on to that base's constructor.
	implicitBoundCtor := false
	if runs == nil && ctor == nil && boundBase != nil && !implicitErrorCtor {
		implicitBoundCtor = true
		var bctor *ast.Node
		if x := e.plan.extendsExpression(n); x != nil {
			if bdecl := e.plan.declarationOf(e.c.GetSymbolAtLocation(x)); bdecl != nil && e.plan.declaredInWorkspace(bdecl) && ast.IsClassDeclaration(bdecl) {
				bctor = e.constructorOf(bdecl)
				if bctor == nil {
					implicitBoundCtor = false
				}
			}
		}
		if bctor != nil {
			sig = e.signature(bctor)
		} else if implicitBoundCtor {
			sig.params = "args_rest ...rt.Value"
			sig.names = []string{"args"}
			sig.types = []string{"...rt.Value"}
		}
	}
	e.line("func New%s%s(%s) *%s%s {", name, tp, sig.params, name, tpUse)
	e.indent++
	e.line("this := &%s%s{}", name, tpUse)
	if hier {
		e.line("this.self = this")
	}
	e.line("this.init_%s(%s)", name, callArgs(sig))
	e.line("return this")
	e.indent--
	e.line("}")
	e.line("")

	e.line("func (this *%s%s) init_%s(%s) {", name, tpUse, name, sig.params)
	e.indent++
	if ctor != nil {
		for _, l := range sig.prologue {
			e.line("%s", l)
		}
		for _, d := range sig.defaults {
			e.line("var %s %s", d.name, d.typ)
			if hasPrefix(d.typ, "*rt.Array[") || hasPrefix(d.typ, "*rt.Record[") {
				// A nil array or record is undefined (`split?.content`), which
				// takes the default as an omitted argument does.
				e.line("if %s_opt.Ok && %s_opt.V != nil {", d.name, d.name)
			} else {
				e.line("if %s_opt.Ok {", d.name)
			}
			e.indent++
			if _, alreadyOpt := isOptType(d.typ); alreadyOpt {
				e.line("%s = %s_opt", d.name, d.name)
			} else {
				e.line("%s = %s_opt.V", d.name, d.name)
			}
			e.indent--
			e.line("} else {")
			e.indent++
			e.line("%s = %s", d.name, e.coerce(e.expr(d.init), d.typ, d.init))
			e.indent--
			e.line("}")
		}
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
	// Wire cross-package polymorphic dispatch (e.g. CustomEditor -> Editor.self).
	bindBoundBaseSelf := func() {
		if base == nil && boundBase != nil && boundBase.goType == "*rt.Error" {
			if hier {
				e.line("this.%s.SetOuter(this.self)", boundBaseField)
			} else {
				e.line("this.%s.SetOuter(this)", boundBaseField)
			}
		}
		if base != nil || boundBase == nil || boundBase.spec == nil || !strings.HasPrefix(boundBase.spec.Alias, "ws_") {
			return
		}
		x := e.plan.extendsExpression(n)
		if x == nil {
			return
		}
		owner := e.plan.planByAlias(boundBase.spec.Alias)
		if owner == nil {
			return
		}
		sym := e.c.GetSymbolAtLocation(x)
		if sym == nil {
			return
		}
		bdecl := owner.declarationOf(sym)
		if bdecl == nil || !owner.inHierarchy(bdecl) || len(owner.classTypeParams(bdecl)) > 0 {
			return
		}
		selfExpr := "this"
		if hier {
			selfExpr = "this.self"
		}
		e.line("this.%s.SetSelf(%s)", boundBaseField, selfExpr)
	}
	switch {
	case ctor == nil && base != nil:
		// The implicit constructor passes its arguments on to the base.
		e.line("this.%s.init_%s(%s)", e.plan.nameOf(base), e.plan.nameOf(base), callArgs(sig))
		initFields()
	case ctor == nil && boundBase != nil:
		if implicitErrorCtor {
			e.line("var _msg string")
			e.line("if len(args_rest) > 0 && !rt.IsNullish(args_rest[0]) { _msg = rt.ToString(args_rest[0]) }")
			e.line("if len(args_rest) > 1 { this.%s = %s(_msg, args_rest[1:]...) } else { this.%s = %s(_msg) }", boundBaseField, boundBase.newFunc, boundBaseField, boundBase.newFunc)
			e.line("this.%s.Name = %q", boundBaseField, name)
		} else if implicitBoundCtor {
			e.line("this.%s = %s(%s)", boundBaseField, boundBase.newFunc, callArgs(sig))
		} else if boundBase.goType == "*rt.Error" {
			e.line("this.%s = %s(\"\")", boundBaseField, boundBase.newFunc)
		} else {
			e.line("this.%s = %s()", boundBaseField, boundBase.newFunc)
		}
		bindBoundBaseSelf()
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
				if boundBase != nil {
					if boundBase.goType == "*rt.Error" && len(call.Arguments()) == 0 {
						e.line("this.%s = %s(\"\")", boundBaseField, boundBase.newFunc)
					} else {
						e.line("this.%s = %s(%s)", boundBaseField, boundBase.newFunc,
							e.boundArguments(call.Arguments(), e.c.GetResolvedSignature(call), call))
					}
					bindBoundBaseSelf()
				} else {
					e.line("this.%s.init_%s(%s)", e.plan.nameOf(base), e.plan.nameOf(base),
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
		e.leadingComments(member)
		if ast.HasSyntacticModifier(member, ast.ModifierFlagsStatic) {
			if tp == "" && e.plan.hooks().statics[member] {
				fnName := name + "_" + method
				e.line("var %s_spy rt.Value", fnName)
				e.line("")
				e.line("func %s(%s)%s {", fnName, msig.params, retSuffix(msig.ret))
				e.emitHookBody(fnName+"_spy, "+fnName+"_spy != nil", fnName+"_impl", member.Name().Text(), msig, false, false)
				e.line("func %s_impl(%s)%s {", fnName, msig.params, retSuffix(msig.ret))
			} else {
				// (a static member cannot use the class's type parameters)
				e.line("func %s_%s(%s)%s {", name, method, msig.params, retSuffix(msig.ret))
			}
		} else if hooked, fake := e.memberHook(n, member); hooked {
			e.emitHookedMember(name, tpUse, method, member, msig, isGet, fake)
			e.line("func (this *%s%s) %s_impl(%s)%s {", name, tpUse, method, msig.params, retSuffix(msig.ret))
		} else {
			e.line("func (this *%s%s) %s(%s)%s {", name, tpUse, method, msig.params, retSuffix(msig.ret))
		}
		e.emitFuncBody(member, member.Body(), msig)
		e.line("}")
		e.line("")
		// [Symbol.iterator]/[Symbol.asyncIterator] return a generator of the
		// class's element type; IterDyn lets dynamic code (for..of over an
		// rt.Value, yield*, spreading) iterate it without knowing that type.
		if (method == "AsyncIterator" || method == "Iterator") && !ast.HasSyntacticModifier(member, ast.ModifierFlagsStatic) &&
			msig.params == "" && (strings.HasPrefix(msig.ret, "*rt.AsyncGenerator[") || strings.HasPrefix(msig.ret, "*rt.Generator[")) {
			e.line("func (this *%s%s) %sDyn() rt.DynIter { return this.%s() }", name, tpUse, method, method)
			e.line("")
		}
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
			cfields = append(cfields, structField{tsName: f.tsName, goName: sel, typ: f.typ, keyExpr: f.computedKey})
		}
	}
	collectFields(n, "")
	if tp == "" {
		e.plan.classFields[name] = cfields
		e.recordClassMethods(n, name)
		if e.plan.classHooked(n) {
			// Replacements arrive through SetField (rt.SetProp, vi.spyOn).
			e.plan.markDynClass("*" + name)
		}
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
	if tp != "" {
		// A generic class is not in the plan's dynamic-class tables: its
		// fields are readable dynamically (rt.GetProp) from here.
		var genericHooked []string
		if e.plan.classHooked(n) {
			seenH := map[string]bool{}
			for _, m := range n.Members() {
				if (ast.IsMethodDeclaration(m) || ast.IsGetAccessorDeclaration(m)) && m.Body() != nil && !ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) && m.Name() != nil && ast.IsIdentifier(m.Name()) {
					tsName := m.Name().Text()
					if hooked, _ := e.memberHook(n, m); hooked && !seenH[tsName] {
						seenH[tsName] = true
						genericHooked = append(genericHooked, tsName)
					}
				}
			}
		}
		e.line("func (this *%s%s) GetField(name string) (rt.Value, bool) {", name, tpUse)
		e.line("	switch name {")
		for _, f := range cfields {
			if f.keyExpr != "" {
				continue
			}
			e.line("	case %q:", f.tsName)
			e.line("		return this.%s, true", f.goName)
		}
		for _, tsName := range genericHooked {
			e.line("	case %q:", tsName)
			e.line("		if _f, ok := this.OverrideGet(%q); ok {", tsName)
			e.line("			return _f, true")
			e.line("		}")
		}
		e.line("	}")
		if boundBaseField != "" {
			f := "this." + boundBaseField
			e.line("\tif b, ok := any(%s).(rt.Fields); ok && %s != nil {", f, f)
			e.line("\t\treturn b.GetField(name)")
			e.line("\t}")
		}
		e.line("	return nil, false")
		e.line("}")
		e.line("")
		e.line("func (this *%s%s) SetField(name string, v rt.Value) bool {", name, tpUse)
		e.line("\tswitch name {")
		for _, f := range cfields {
			if f.keyExpr != "" || strings.Contains(f.goName, ".") {
				continue
			}
			e.line("\tcase %q:", f.tsName)
			e.line("\t\tthis.%s = rt.As[%s](v)", f.goName, f.typ)
			e.line("\t\treturn true")
		}
		for _, tsName := range genericHooked {
			e.line("\tcase %q:", tsName)
			e.line("\t\tthis.OverrideSet(%q, v)", tsName)
			e.line("\t\treturn true")
		}
		e.line("\t}")
		if boundBaseField != "" {
			f := "this." + boundBaseField
			e.line("\tif b, ok := any(%s).(rt.Fields); ok && %s != nil {", f, f)
			e.line("\t\treturn b.SetField(name, v)")
			e.line("\t}")
		}
		e.line("\treturn false")
		e.line("}")
		e.line("")
		e.genericDynamicMethods(n, name, tpUse, boundBaseField)
	}
	e.protoTable(n, name)
	e.staticSpyObject(n, name)
}

// staticSpyObject writes <Name>_StaticObject for a class whose static methods
// are spied on (vi.spyOn(C, "create")): an object with accessors backed by each
// spied static method's _spy variable.
func (e *Emitter) staticSpyObject(n *ast.Node, name string) {
	spied := e.plan.spiedStaticMethods(n)
	if len(spied) == 0 {
		return
	}
	displayName := name
	if n.Name() != nil {
		displayName = n.Name().Text()
	}
	var chain strings.Builder
	chain.WriteString("rt.NewObject(\"name\", " + strconv.Quote(displayName) + ")")
	for _, m := range spied {
		tsName := m.Name().Text()
		fnName := name + "_" + e.methodName(m)
		v := fnName + "_spy"
		chain.WriteString(fmt.Sprintf(".DefineAccessor(%q, func() rt.Value { if %s != nil { return %s }; return rt.Value(%s_impl) }, func(v rt.Value) { %s = v })",
			tsName, v, v, fnName, v))
	}
	e.line("func %s_StaticObject() *rt.Object {", name)
	e.line("\treturn %s", chain.String())
	e.line("}")
	e.line("")
}

// protoTable writes Proto_<name>, the class's prototype as a value, for a
// class whose methods the program takes from the prototype: each such
// method once more with a dynamic this, so it runs on whatever object it is
// called with (a test's stand-in for an instance, as in JavaScript).
func (e *Emitter) protoTable(n *ast.Node, name string) {
	methods := e.plan.protoMethods(n)
	if len(methods) == 0 {
		return
	}
	self := e.fresh("self")
	e.line("var xproto_%s *rt.Proto", name)
	e.line("")
	e.line("// Proto_%s is %s.prototype: its methods run on the object they are called with.", name, n.Name().Text())
	e.line("func Proto_%s() *rt.Proto {", name)
	e.indent++
	e.line("if xproto_%s == nil {", name)
	e.indent++
	e.line("xproto_%s = rt.NewProto(%q, map[string]rt.ThisFunc{", name, n.Name().Text())
	e.indent++
	prev, had := e.objThis[n]
	e.objThis[n] = self
	for _, m := range methods {
		fn := e.functionLiteral(m, nil)
		e.line("%q: func(%s rt.Value, args ...rt.Value) rt.Value { return rt.CallDynamic(%s, args...) },", m.Name().Text(), self, fn.c)
	}
	if had {
		e.objThis[n] = prev
	} else {
		delete(e.objThis, n)
	}
	e.indent--
	e.line("})")
	e.indent--
	e.line("}")
	e.line("return xproto_%s", name)
	e.indent--
	e.line("}")
	e.line("")
}

// genericDynamicMethods writes HasMethod and CallMethod for a generic class
// (not in the plan's dynamic-class tables): a value of it held as rt.Value
// has its methods called dynamically.
func (e *Emitter) genericDynamicMethods(n *ast.Node, name, tpUse, boundBaseField string) {
	type method struct {
		ts, goName string
		sig        signature
	}
	var methods []method
	seen := map[string]bool{}
	for c := n; c != nil; c = e.plan.base[c] {
		for _, m := range c.Members() {
			if !ast.IsMethodDeclaration(m) || m.Body() == nil || ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) ||
				!ast.IsIdentifier(m.Name()) || seen[m.Name().Text()] {
				continue
			}
			if c != n && len(e.plan.classTypeParams(c)) > 0 {
				continue // a generic base's type parameters are not ours
			}
			seen[m.Name().Text()] = true
			methods = append(methods, method{m.Name().Text(), e.methodName(m), e.methodSignature(c, m)})
		}
	}
	hasBound := boundBaseField != ""
	if len(methods) == 0 && !hasBound {
		return
	}
	var names []string
	for _, m := range methods {
		names = append(names, strconv.Quote(m.ts))
	}
	e.line("func (this *%s%s) HasMethod(name string) bool {", name, tpUse)
	if len(names) > 0 {
		e.line("\tswitch name {")
		e.line("\tcase %s:", strings.Join(names, ", "))
		e.line("\t\treturn true")
		e.line("\t}")
	}
	if hasBound {
		f := "this." + boundBaseField
		e.line("\tif b, ok := any(%s).(rt.Methods); ok && %s != nil {", f, f)
		e.line("\t\treturn b.HasMethod(name)")
		e.line("\t}")
	}
	e.line("\treturn false")
	e.line("}")
	e.line("")
	e.line("func (this *%s%s) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {", name, tpUse)
	if len(methods) > 0 {
		e.line("\targ := func(i int) rt.Value {")
		e.line("\t\tif i < len(args) {")
		e.line("\t\t\treturn args[i]")
		e.line("\t\t}")
		e.line("\t\treturn rt.Undefined")
		e.line("\t}")
		e.line("\t_ = arg")
		e.line("\tswitch name {")
		for _, m := range methods {
			var callArgs []string
			ok := true
			for i, t := range m.sig.types {
				if strings.HasPrefix(t, "...") {
					el := t[3:]
					rest := fmt.Sprintf("args[min(%d, len(args)):]", i)
					if el != Dyn {
						conv := e.coerce(expr{c: "_v", t: Dyn}, el, n)
						rest = fmt.Sprintf("func() []%s { var _r []%s; for _, _v := range %s { _r = append(_r, %s) }; return _r }()", el, el, rest, conv)
					}
					callArgs = append(callArgs, rest+"...")
					continue
				}
				callArgs = append(callArgs, e.coerce(expr{c: fmt.Sprintf("arg(%d)", i), t: Dyn}, t, n))
			}
			_ = ok
			call := "this." + m.goName + "(" + strings.Join(callArgs, ", ") + ")"
			e.line("\tcase %q:", m.ts)
			switch {
			case m.sig.ret == "":
				e.line("\t\t%s", call)
				e.line("\t\treturn rt.Undefined, true")
			default:
				e.line("\t\treturn %s, true", e.coerce(expr{c: call, t: m.sig.ret}, Dyn, n))
			}
		}
		e.line("\t}")
	}
	if hasBound {
		f := "this." + boundBaseField
		e.line("\tif b, ok := any(%s).(rt.Methods); ok && %s != nil {", f, f)
		e.line("\t\treturn b.CallMethod(name, args...)")
		e.line("\t}")
	}
	e.line("\treturn nil, false")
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
			if ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) || m.Body() == nil || m.Name() == nil {
				continue
			}
			if !ast.IsIdentifier(m.Name()) {
				// A method keyed by a symbol variable ([LAYOUT_NODE]() {...})
				// is found at run time by the symbol's string form.
				if ast.IsMethodDeclaration(m) && ast.IsComputedPropertyName(m.Name()) && ast.IsIdentifier(m.Name().AsComputedPropertyName().Expression) {
					if goIdent, keyExpr, ok := e.computedMemberKey(m.Name()); ok {
						msig := e.methodSignature(c, m)
						methods = append(methods, classMethodInfo{
							tsName:     "[" + m.Name().AsComputedPropertyName().Expression.Text() + "]",
							keyExpr:    keyExpr,
							goName:     goIdent,
							paramTypes: msig.types,
							retType:    msig.ret,
						})
					}
				}
				continue
			}
			tsName := m.Name().Text()
			switch {
			case ast.IsMethodDeclaration(m):
				msig := e.methodSignature(c, m)
				methods = append(methods, classMethodInfo{
					tsName:     tsName,
					goName:     e.methodName(m),
					paramTypes: msig.types,
					retType:    msig.ret,
					owner:      c,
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
	if !ok {
		return e.alignOverride(cls, member, sig)
	}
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
			return "Get_" + base
		case ast.IsSetAccessorDeclaration(m):
			return "Set_" + base
		}
		return base
	}
	switch {
	case ast.IsGetAccessorDeclaration(m):
		return "Get_" + m.Name().Text()
	case ast.IsSetAccessorDeclaration(m):
		return "Set_" + m.Name().Text()
	}
	if m.Parent != nil && ast.IsClassDeclaration(m.Parent) && e.plan.overridesExportedBaseMethod(m.Parent, m.Name().Text()) {
		return GoExportName(m.Name().Text())
	}
	return e.plan.memberGoName(m.Name().Text())
}

func (p *Plan) overridesExportedBaseMethod(cls *ast.Node, name string) bool {
	if p.Exported || cls == nil || p.ws == nil {
		return false
	}
	for c := cls; c != nil; c = p.base[c] {
		if x := p.extendsExpression(c); x != nil && p.base[c] == nil && ast.IsIdentifier(x) {
			if sym := p.c.GetSymbolAtLocation(x); sym != nil {
				if ref, ok := p.boundSyms[sym]; ok && !ref.isNamespace && strings.HasPrefix(ref.spec.Alias, "ws_") {
					if owner := p.planByAlias(ref.spec.Alias); owner != nil && owner.Exported {
						if bdecl := owner.declarationOf(sym); bdecl != nil {
							return hasWorkspaceBaseMethod(owner, bdecl, GoExportName(name))
						}
					}
				}
			}
		}
	}
	return false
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

// asMethod is the method that turns a class interface value into a pointer
// to decl's struct (declared by decl's own package).
func (e *Emitter) asMethod(decl *ast.Node) string {
	name := e.plan.nameOf(decl)
	if name == "" && e.plan.ws != nil {
		if owner := e.plan.ws.byFile[ast.GetSourceFileOfNode(decl)]; owner != nil {
			name = owner.nameOf(decl)
		}
	}
	return ".As_" + name + "()"
}

// alignOverride gives an overriding method the Go signature of the method it
// overrides, so the class still implements its base's interface: a parameter
// whose type differs (a narrower TS type, as in `end(result?: Message)`
// overriding `end(result?: R)`) arrives as the base type and is converted in
// the prologue, and returns are converted to the base's return type.
func (e *Emitter) alignOverride(cls, member *ast.Node, sig signature) signature {
	base := e.plan.base[cls]
	if base == nil {
		return sig
	}
	goName := e.methodName(member)
	var baseMember *ast.Node
	direct := base
	for b := base; b != nil && baseMember == nil; b = e.plan.base[b] {
		for _, m := range b.Members() {
			if mn, _, ok := e.instanceMethod(b, m); ok && mn == goName && ast.IsMethodDeclaration(m) {
				baseMember, base = m, b
				break
			}
		}
	}
	if baseMember == nil {
		return sig
	}
	if base != direct && len(e.plan.classTypeParams(base)) > 0 {
		// Type arguments would have to be composed along the chain.
		return sig
	}
	restore := e.pushTypeParams(base)
	baseSig := e.methodSignature(base, baseMember)
	restore()
	if len(baseSig.types) != len(sig.types) || len(sig.defaults) > 0 || len(baseSig.defaults) > 0 {
		return sig
	}
	subst := func(t string) string { return t }
	if base == direct {
		subst = e.typeParamSubst(cls, base)
	}
	changed := false
	var parts, prologue []string
	for i, t := range sig.types {
		bt := subst(baseSig.types[i])
		name := sig.names[i]
		if bt == t || strings.HasPrefix(t, "...") || strings.HasPrefix(bt, "...") {
			parts = append(parts, name+" "+t)
			continue
		}
		changed = true
		parts = append(parts, name+"_b "+bt)
		prologue = append(prologue, "var "+name+" "+t+" = "+e.plan.convertFieldExpr(name+"_b", bt, t))
		sig.types[i] = bt
	}
	if br := subst(baseSig.ret); br != sig.ret {
		changed = true
		sig.ret = br
	}
	if !changed {
		return sig
	}
	sig.params = strings.Join(parts, ", ")
	sig.prologue = append(prologue, sig.prologue...)
	return sig
}

// typeParamSubst maps Go types written with base's type parameters to the
// type arguments cls passes to its direct base.
func (e *Emitter) typeParamSubst(cls, base *ast.Node) func(string) string {
	tps := e.plan.classTypeParams(base)
	ta := strings.TrimSuffix(strings.TrimPrefix(e.baseTypeArgs(cls), "["), "]")
	if len(tps) == 0 || ta == "" {
		return func(t string) string { return t }
	}
	args := splitTopLevel(ta)
	m := map[string]string{}
	for i, tp := range tps {
		if i < len(args) {
			m[GoName(tp.Name().Text())] = strings.TrimSpace(args[i])
		}
	}
	return func(t string) string {
		return identRe.ReplaceAllStringFunc(t, func(id string) string {
			if r, ok := m[id]; ok {
				return r
			}
			return id
		})
	}
}

// splitTopLevel splits a comma-separated Go type list at depth zero.
func splitTopLevel(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// memberHook reports whether an instance method or getter checks for a
// replacement before running its body (hooks.go), and whether its class
// is fake-able.
func (e *Emitter) memberHook(cls, member *ast.Node) (hooked, fake bool) {
	if ast.IsSetAccessorDeclaration(member) || member.Name() == nil || !ast.IsIdentifier(member.Name()) {
		return false, false
	}
	hooked, fake = e.plan.hookedMember(cls, member.Name().Text())
	if ast.IsGetAccessorDeclaration(member) && !fake {
		return false, false
	}
	return hooked, fake
}

// emitHookedMember writes method as a check for a replacement of the
// member, then a call of its body, method_impl, which the caller emits next.
func (e *Emitter) emitHookedMember(cls, tpUse, method string, member *ast.Node, msig signature, isGet, fake bool) {
	tsName := member.Name().Text()
	e.line("func (this *%s%s) %s(%s)%s {", cls, tpUse, method, msig.params, retSuffix(msig.ret))
	e.emitHookBody(fmt.Sprintf("this.OverrideGet(%q)", tsName), "this."+method+"_impl", tsName, msig, isGet, fake)
}

// emitHookBody writes the body of a hooked method or function: the
// replacement lookup gives it (as `_f, ok :=`), the fake-instance check,
// then impl, its own body.
func (e *Emitter) emitHookBody(lookup, impl, tsName string, msig signature, isGet, fake bool) {
	var dynArgs, implArgs []string
	rest := ""
	for _, prm := range splitParams(msig.params) {
		name, typ, _ := strings.Cut(prm, " ")
		if strings.HasPrefix(typ, "...") {
			el := typ[3:]
			if el == Dyn {
				rest = name
			} else {
				e.line("\t_dyn_%s := make([]rt.Value, len(%s))", name, name)
				e.line("\tfor _i, _v := range %s { _dyn_%s[_i] = %s }", name, name, e.coerce(expr{c: "_v", t: el}, Dyn, nil))
				rest = "_dyn_" + name
			}
			implArgs = append(implArgs, name+"...")
			continue
		}
		dynArgs = append(dynArgs, e.coerce(expr{c: name, t: typ}, Dyn, nil))
		implArgs = append(implArgs, name)
	}
	e.line("\tif _f, ok := %s; ok {", lookup)
	var res string
	switch {
	case isGet:
		res = "_f"
	case rest != "":
		res = "rt.CallDynamic(_f, append([]rt.Value{" + strings.Join(dynArgs, ", ") + "}, " + rest + "...)...)"
	default:
		res = "rt.CallDynamic(_f" + commaList(strings.Join(dynArgs, ", ")) + ")"
	}
	if msig.ret == "" {
		e.line("\t\t_ = %s", res)
		e.line("\t\treturn")
	} else {
		e.line("\t\treturn %s", e.coerce(expr{c: res, t: Dyn}, msig.ret, nil))
	}
	e.line("\t}")
	if fake {
		e.line("\tif this.IsFake() {")
		if isGet {
			if msig.ret == "" {
				e.line("\t\treturn")
			} else {
				e.line("\t\treturn %s", e.coerce(expr{c: "rt.Undefined", t: Dyn}, msig.ret, nil))
			}
		} else {
			e.line("\t\trt.MissingMethod(%q)", tsName)
		}
		e.line("\t}")
	}
	call := impl + "(" + strings.Join(implArgs, ", ") + ")"
	if msig.ret == "" {
		e.line("\t%s", call)
	} else {
		e.line("\treturn %s", call)
	}
	e.line("}")
	e.line("")
}

// splitParams splits a Go parameter list ("a string, b func(x, y int)") at
// its top-level commas.
func splitParams(params string) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range params {
		switch r {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(params[start:i]))
				start = i + 1
			}
		}
	}
	if p := strings.TrimSpace(params[start:]); p != "" {
		out = append(out, p)
	}
	return out
}

// ancestorsGeneric reports whether every program base class of cls is
// generic: the first non-generic class of a hierarchy embeds rt.ScriptgoOverrides.
func (e *Emitter) ancestorsGeneric(cls *ast.Node) bool {
	for b := e.plan.base[cls]; b != nil; b = e.plan.base[b] {
		if tps := e.plan.classTypeParams(b); len(tps) == 0 {
			return false
		}
	}
	return true
}

// hasWorkspaceBaseMethod reports whether a class (or any of its bases in the
// same workspace package) already lists goName in its Like interface.
func hasWorkspaceBaseMethod(owner *Plan, cls *ast.Node, goName string) bool {
	for c := cls; c != nil; c = owner.base[c] {
		for _, m := range c.Members() {
			if ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) || m.Name() == nil || !ast.IsIdentifier(m.Name()) {
				continue
			}
			switch {
			case ast.IsMethodDeclaration(m):
				if m.Body() == nil && !ast.HasSyntacticModifier(m, ast.ModifierFlagsAbstract) {
					continue
				}
				if owner.memberGoName(m.Name().Text()) == goName {
					return true
				}
			case ast.IsGetAccessorDeclaration(m):
				if "Get_"+m.Name().Text() == goName {
					return true
				}
			case ast.IsSetAccessorDeclaration(m):
				if "Set_"+m.Name().Text() == goName {
					return true
				}
			}
		}
	}
	return false
}

// localClassDeclaration emits a function-scoped class declaration as a
// closure-backed *rt.DynamicClass whose instances are dynamic objects (*rt.Object
// or *rt.EventTargetObject when extending EventTarget).
func (e *Emitter) localClassDeclaration(n *ast.Node) {
	if n.Name() == nil {
		e.fail(n, "anonymous class declaration")
	}
	goName := GoName(n.Name().Text())
	e.line("var %s rt.Value", goName)
	e.line("%s = %s", goName, e.localClassExpr(n, goName))
	if e.unused(n.Name()) {
		e.line("_ = %s", goName)
	}
}

// emptyImplementedStruct returns the Go struct name `*S` (without `*`) when
// class expression n has no runtime members and implements a single interface
// that resolves to a generated Go struct.
func (e *Emitter) emptyImplementedStruct(n *ast.Node, heritage *ast.NodeList) string {
	if heritage == nil {
		return ""
	}
	for _, m := range n.Members() {
		if ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) {
			return ""
		}
		if ast.HasSyntacticModifier(m, ast.ModifierFlagsAmbient|ast.ModifierFlagsAbstract) {
			continue
		}
		if m.Kind == ast.KindSemicolonClassElement {
			continue
		}
		return ""
	}
	var implNode *ast.Node
	for _, hc := range heritage.Nodes {
		if hc.AsHeritageClause().Token != ast.KindImplementsKeyword {
			continue
		}
		for _, tn := range hc.AsHeritageClause().Types.Nodes {
			if implNode != nil {
				return ""
			}
			implNode = tn
		}
	}
	if implNode == nil {
		return ""
	}
	sym := e.c.GetSymbolAtLocation(implNode.Expression())
	if sym == nil {
		return ""
	}
	if sym.Flags&ast.SymbolFlagsAlias != 0 {
		if t := e.c.GetAliasedSymbol(sym); t != nil {
			sym = t
		}
	}
	dt := e.c.GetDeclaredTypeOfSymbol(sym)
	if dt == nil {
		return ""
	}
	stName := e.plan.resolveStruct(dt, e.m)
	if stName == "" || e.plan.structOf("*"+stName) == nil {
		return ""
	}
	return stName
}

func (e *Emitter) localClassExpr(n *ast.Node, classVar string) string {
	e.checkUnsupportedClassFeatures(n)
	selfVar := e.fresh("self")
	argsVar := e.fresh("args")

	// Detect base class in extends clause.
	var baseExpr *ast.Node
	extendsEventTarget := false
	var heritage *ast.NodeList
	if ast.IsClassDeclaration(n) {
		heritage = n.AsClassDeclaration().HeritageClauses
	} else if ast.IsClassExpression(n) {
		heritage = n.AsClassExpression().HeritageClauses
	}
	if heritage != nil {
		for _, hc := range heritage.Nodes {
			if hc.AsHeritageClause().Token != ast.KindExtendsKeyword {
				continue
			}
			for _, t := range hc.AsHeritageClause().Types.Nodes {
				ex := t.AsExpressionWithTypeArguments().Expression
				if id, lib := e.libIdentifier(ex); lib && id == "EventTarget" {
					extendsEventTarget = true
				} else {
					baseExpr = ex
				}
			}
		}
	}

	var ctor *ast.Node
	for _, m := range n.Members() {
		if ast.IsConstructorDeclaration(m) && m.Body() != nil {
			ctor = m
			break
		}
	}

	// Fast path: an empty `class implements I { declare ... }` with no extends,
	// no constructor, and no runtime members constructs `&S{}` directly when `I`
	// maps to a generated Go struct `*S`, avoiding a throwaway `*rt.Object` and
	// `reflect.New` in `rt.AsStruct` on every `new C()`.
	if baseExpr == nil && !extendsEventTarget && ctor == nil && classVar == "" {
		if stName := e.emptyImplementedStruct(n, heritage); stName != "" {
			return fmt.Sprintf("&rt.CtorFunc{New: func() rt.Value { return &%s{} }, CallFn: func(_this rt.Value, _args ...rt.Value) rt.Value { return &%s{} }}", stName, stName)
		}
	}

	prevThis, hadThis := e.objThis[n]
	e.objThis[n] = selfVar

	savedLines, savedIndent := e.lines, e.indent
	e.lines, e.indent = nil, 0

	// Check whether the constructor calls super(...).
	hasSuperCall := false
	if ctor != nil {
		for _, s := range ctor.Body().Statements() {
			if isSuperCall(s) {
				hasSuperCall = true
				break
			}
		}
	}

	// 1) Allocate instance object (EventTarget or plain Object or dynamic base).
	if extendsEventTarget {
		e.line("var %s rt.Value = rt.NewEventTargetObject()", selfVar)
	} else if baseExpr != nil && !hasSuperCall {
		e.line("var %s rt.Value = rt.CallDynamic(%s)", selfVar, e.coerce(e.expr(baseExpr), Dyn, baseExpr))
	} else {
		e.line("var %s rt.Value = rt.NewObject()", selfVar)
	}

	// 2) Attach instance methods and accessors first so field initializers and
	// constructor can invoke them via `this.m(...)`.
	for _, m := range n.Members() {
		if ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) {
			continue
		}
		if ast.IsMethodDeclaration(m) && m.Body() != nil && m.Name() != nil {
			key := localMemberKey(e, m.Name())
			if key == "" {
				continue
			}
			fn := e.functionLiteral(m, nil)
			e.line("rt.SetProp(%s, %s, %s)", selfVar, key, fn.c)
		} else if (ast.IsGetAccessorDeclaration(m) || ast.IsSetAccessorDeclaration(m)) && m.Body() != nil && m.Name() != nil {
			if ast.IsIdentifier(m.Name()) || ast.IsStringLiteral(m.Name()) {
				e.line("%s.(*rt.Object)%s", selfVar, e.accessorDef(m))
			}
		}
	}

	// 3) Initialize instance property declarations in source order.
	for _, m := range n.Members() {
		if !ast.IsPropertyDeclaration(m) || ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) || m.Name() == nil {
			continue
		}
		if ast.HasSyntacticModifier(m, ast.ModifierFlagsAmbient|ast.ModifierFlagsAbstract) {
			// declare x: T; and abstract x: T; define no property.
			continue
		}
		key := localMemberKey(e, m.Name())
		if key == "" {
			continue
		}
		if m.Initializer() != nil {
			e.line("rt.SetProp(%s, %s, %s)", selfVar, key, e.coerce(e.expr(m.Initializer()), Dyn, m.Initializer()))
		} else {
			e.line("rt.SetProp(%s, %s, rt.Undefined)", selfVar, key)
		}
	}

	// 4) Run constructor body (if declared), unpacking _args through rt.CallDynamic.
	if ctor != nil {
		sig := e.signature(ctor)
		savedBody, savedBodyIndent := e.lines, e.indent
		savedRet, savedTry, savedIters := e.returnType, e.tryStack, e.openIters
		e.lines, e.indent = nil, 1
		e.returnType = append(e.returnType, "")
		e.tryStack, e.openIters = nil, nil
		for _, p := range sig.prologue {
			e.line("%s", p)
		}
		for _, d := range sig.defaults {
			e.line("var %s %s", d.name, d.typ)
			if hasPrefix(d.typ, "*rt.Array[") || hasPrefix(d.typ, "*rt.Record[") {
				e.line("if %s_opt.Ok && %s_opt.V != nil {", d.name, d.name)
			} else {
				e.line("if %s_opt.Ok {", d.name)
			}
			e.indent++
			if _, alreadyOpt := isOptType(d.typ); alreadyOpt {
				e.line("%s = %s_opt", d.name, d.name)
			} else {
				e.line("%s = %s_opt.V", d.name, d.name)
			}
			e.indent--
			e.line("} else {")
			e.indent++
			e.line("%s = %s", d.name, e.coerce(e.expr(d.init), d.typ, d.init))
			e.indent--
			e.line("}")
		}
		for _, p := range ctor.Parameters() {
			if ast.IsParameterPropertyDeclaration(p, ctor) && ast.IsIdentifier(p.Name()) {
				e.line("rt.SetProp(%s, %s, %s)", selfVar, strconv.Quote(p.Name().Text()), GoName(p.Name().Text()))
			}
		}
		stmts := ctor.Body().Statements()
		if pop := e.predeclareClosures(stmts); pop != nil {
			defer pop()
		}
		for _, s := range stmts {
			if isSuperCall(s) {
				call := ast.SkipParentheses(s.Expression())
				var sargs []*ast.Node
				if call.Arguments() != nil {
					sargs = call.Arguments()
				}
				if baseExpr != nil {
					e.line("%s = rt.CallDynamic(%s%s)", selfVar, e.coerce(e.expr(baseExpr), Dyn, baseExpr), commaList(e.variadicArgs(sargs, Dyn, call)))
				} else {
					for _, sa := range sargs {
						e.line("_ = %s", e.coerce(e.expr(sa), Dyn, sa))
					}
				}
				continue
			}
			e.statement(s)
		}
		ctorLines := e.lines
		e.lines, e.indent = savedBody, savedBodyIndent
		e.returnType, e.tryStack, e.openIters = savedRet, savedTry, savedIters
		e.line("rt.CallDynamic(func(%s) {", sig.params)
		e.lines = append(e.lines, ctorLines...)
		e.line("}, %s...)", argsVar)
	} else {
		e.line("_ = %s", argsVar)
	}
	e.line("return %s", selfVar)

	ctorBody := strings.Join(e.lines, "\n")
	e.lines, e.indent = savedLines, savedIndent

	// 5) Attach static fields and methods onto the DynamicClass object.
	clsVar := e.fresh("cls")
	if classVar != "" {
		e.objThis[n] = classVar
	} else {
		e.objThis[n] = clsVar
	}
	var staticLines []string
	savedLines, savedIndent = e.lines, e.indent
	e.lines, e.indent = nil, 0
	for _, m := range n.Members() {
		if !ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) || m.Name() == nil {
			continue
		}
		key := localMemberKey(e, m.Name())
		if key == "" {
			continue
		}
		switch {
		case ast.IsPropertyDeclaration(m):
			if m.Initializer() != nil {
				e.line("rt.SetProp(%s, %s, %s)", clsVar, key, e.coerce(e.expr(m.Initializer()), Dyn, m.Initializer()))
			} else {
				e.line("rt.SetProp(%s, %s, rt.Undefined)", clsVar, key)
			}
		case ast.IsMethodDeclaration(m) && m.Body() != nil:
			fn := e.functionLiteral(m, nil)
			e.line("rt.SetProp(%s, %s, %s)", clsVar, key, fn.c)
		}
	}
	staticLines = e.lines
	e.lines, e.indent = savedLines, savedIndent

	if hadThis {
		e.objThis[n] = prevThis
	} else {
		delete(e.objThis, n)
	}

	if len(staticLines) == 0 {
		return "rt.NewDynamicClass(func(" + argsVar + " ...rt.Value) rt.Value {\n" + ctorBody + "\n})"
	}
	return "func() rt.Value {\n" +
		clsVar + " := rt.NewDynamicClass(func(" + argsVar + " ...rt.Value) rt.Value {\n" + ctorBody + "\n})\n" +
		strings.Join(staticLines, "\n") + "\n" +
		"return " + clsVar + "\n}()"
}

func localMemberKey(e *Emitter, nameNode *ast.Node) string {
	switch {
	case ast.IsIdentifier(nameNode), ast.IsStringLiteral(nameNode), ast.IsPrivateIdentifier(nameNode), nameNode.Kind == ast.KindNumericLiteral:
		return strconv.Quote(nameNode.Text())
	case ast.IsComputedPropertyName(nameNode):
		return e.propertyKey(nameNode.AsComputedPropertyName().Expression)
	}
	return ""
}

// hasLateStatics reports whether class n has static fields initialized in
// the module's code (staticInits).
func (e *Emitter) hasLateStatics(n *ast.Node) bool {
	for _, m := range n.Members() {
		if ast.IsPropertyDeclaration(m) && ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) && m.Initializer() != nil && !e.callerSafe(m.Initializer()) {
			return true
		}
	}
	return false
}

// staticInits assigns the static fields of top-level class n whose
// initializers run in module order, in declaration order.
func (e *Emitter) staticInits(n *ast.Node) {
	name := e.plan.nameOf(n)
	if len(n.TypeParameters()) > 0 {
		savedErase := e.m.eraseTypeParams
		e.m.eraseTypeParams = true
		defer func() { e.m.eraseTypeParams = savedErase }()
	}
	// (all of them, so they initialize in declaration order)
	for _, sf := range e.staticFields(n) {
		if sf.init != nil {
			e.line("%s_%s = %s", name, sf.name, e.coerce(e.expr(sf.init), sf.typ, sf.init))
		}
	}
}
