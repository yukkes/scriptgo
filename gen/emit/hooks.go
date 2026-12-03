package emit

import (
	"fmt"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
)

// hookSet is where the program replaces class members at run time, which a
// Go method cannot follow on its own:
//
//   - vi.spyOn(instance, "name") and an assignment to a method through a
//     double cast ((client as unknown as Private).send = fn): every class
//     method of that name checks for a replacement (rt.ScriptgoOverrides);
//   - a value cast to a class it is not an instance of (session as unknown
//     as AgentSession, an object literal as Model): the class and the
//     classes its fields hold are "fake-able", every method and getter
//     answering from the plain object's own members.
//
// Classes get the hooks only where the program has such code, so a program
// without it (Pi itself, as opposed to its tests) compiles as before.
type hookSet struct {
	methodNames map[string]bool
	classes     map[*ast.Node]bool
	// funcs are module functions spied on through a namespace import
	// (vi.spyOn(syntaxHighlight, "highlight")): the function checks a
	// package variable, which the namespace object's member reads and
	// writes.
	funcs map[*ast.Node]bool
	// statics are static class methods spied on through the class object
	// (vi.spyOn(ModelRuntime, "create")): the static method checks a
	// package variable, which the class's static object reads and writes.
	statics map[*ast.Node]bool
	// globals are members of built-in globals spied on ("Math.random",
	// from vi.spyOn(Math, "random")): their calls check rt.GlobalOverride.
	globals map[string]bool
	// bound are members of a bound package's module object spied on
	// (vi.spyOn(lockfile, "lock") with lockfile its default or namespace
	// import), keyed "<Go package>.<member>": their calls read the member
	// from the module object, which the spy replaces.
	bound map[string]bool
	// proto are the methods the program takes from a class's prototype
	// (Reflect.get(C.prototype, "m"), C.prototype.m, C.prototype as unknown
	// as { m(...) }), by class; "*" is every method (a prototype the code
	// keeps as a value). Such a method also gets a body that runs on any
	// object (rt.ThisFunc), which C.prototype (Proto_C) hands out.
	proto map[*ast.Node]map[string]bool
}

// spiedBound reports whether member of the bound package pkg is spied on.
func (p *Plan) spiedBound(pkg, member string) bool {
	return p.hooks().bound[pkg+"."+member]
}

// spyableGlobals are the built-in members rt.GlobalObject gives (keep in
// step with rt/globalspy.go).
var spyableGlobals = map[string]bool{
	"Math.random": true, "Math.floor": true, "Math.ceil": true, "Math.abs": true, "Math.sqrt": true,
	"Math.trunc": true, "Math.round": true, "Math.sign": true, "Math.max": true, "Math.min": true, "Math.pow": true,
	"JSON.parse": true, "JSON.stringify": true, "Date.now": true,
	"AbortSignal.timeout": true, "AbortSignal.any": true, "AbortSignal.abort": true,
	"globalThis.setTimeout": true, "globalThis.clearTimeout": true, "globalThis.setInterval": true,
	"globalThis.clearInterval": true, "globalThis.setImmediate": true, "globalThis.clearImmediate": true,
	// process members: their calls go through the process object, which a
	// spy replaces members of.
	"process.exit": true, "process.kill": true, "process.on": true, "process.once": true, "process.off": true,
	"process.removeListener": true, "process.cwd": true, "process.emit": true, "process.nextTick": true,
}

// spiedGlobal reports whether the built-in member global.member is spied on.
func (p *Plan) spiedGlobal(global, member string) bool {
	return p.hooks().globals[global+"."+member]
}

// spiedGlobalObject reports whether some member of the built-in global is
// spied on: the global as a value is then rt.GlobalObject.
func (p *Plan) spiedGlobalObject(global string) bool {
	for k := range p.hooks().globals {
		if strings.HasPrefix(k, global+".") {
			return true
		}
	}
	return false
}

// hooks computes the hook set once for the whole program (every workspace
// package shares it: a test in one package replaces members of classes in
// another).
func (p *Plan) hooks() *hookSet {
	if p.ws != nil && p.ws.hooks != nil {
		return p.ws.hooks
	}
	if p.ws == nil && p.hookCache != nil {
		return p.hookCache
	}
	h := &hookSet{methodNames: map[string]bool{}, classes: map[*ast.Node]bool{}, funcs: map[*ast.Node]bool{}, statics: map[*ast.Node]bool{}, globals: map[string]bool{}, bound: map[string]bool{}, proto: map[*ast.Node]map[string]bool{}}
	plans := []*Plan{p}
	if p.ws != nil {
		plans = p.ws.plans
	}
	for _, pl := range plans {
		for _, m := range pl.Modules {
			if m.IsJSON {
				continue
			}
			pl.scanHooks(m.File.AsNode(), h)
		}
	}
	// A fake-able class's bases hold its inherited members, and the classes
	// its fields hold are made from the plain object's nested objects.
	work := make([]*ast.Node, 0, len(h.classes))
	for c := range h.classes {
		work = append(work, c)
	}
	for len(work) > 0 {
		c := work[len(work)-1]
		work = work[:len(work)-1]
		var next []*ast.Node
		if ext := p.extendsExpression(c); ext != nil {
			next = append(next, p.classDeclsOfType(p.c.GetTypeAtLocation(ext))...)
		}
		for _, m := range c.Members() {
			if ast.IsPropertyDeclaration(m) && !ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) {
				if s := m.Symbol(); s != nil {
					next = append(next, p.classDeclsOfType(p.c.GetTypeOfSymbol(s))...)
				}
			}
		}
		for _, d := range next {
			if !h.classes[d] {
				h.classes[d] = true
				work = append(work, d)
			}
		}
	}
	if p.ws != nil {
		p.ws.hooks = h
	} else {
		p.hookCache = h
	}
	return h
}

// classDeclsOfType is the program classes t (or a member of the union t)
// is an instance of.
func (p *Plan) classDeclsOfType(t *checker.Type) []*ast.Node {
	if t == nil {
		return nil
	}
	types := []*checker.Type{t}
	if t.Flags()&checker.TypeFlagsUnion != 0 {
		types = t.Types()
	}
	var out []*ast.Node
	for _, u := range types {
		s := u.Symbol()
		if s == nil {
			continue
		}
		for _, d := range s.Declarations {
			if ast.IsClassDeclaration(d) && !ast.GetSourceFileOfNode(d).IsDeclarationFile {
				out = append(out, d)
			}
		}
	}
	return out
}

// isDoubleCast reports `x as unknown as T` (or as any), or an object
// literal cast: a value that is not of the type it is given.
func isLooseCast(n *ast.Node) bool {
	n = ast.SkipParentheses(n)
	if !ast.IsAsExpression(n) {
		return false
	}
	inner := ast.SkipParentheses(n.Expression())
	if ast.IsObjectLiteralExpression(inner) {
		// {} as T is a placeholder (a Proxy target), not a stand-in.
		return len(inner.AsObjectLiteralExpression().Properties.Nodes) > 0
	}
	if ast.IsAsExpression(inner) {
		k := inner.Type().Kind
		return k == ast.KindUnknownKeyword || k == ast.KindAnyKeyword
	}
	return false
}

func (p *Plan) scanHooks(root *ast.Node, h *hookSet) {
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		switch {
		case ast.IsPropertyAccessExpression(n) && n.Name().Text() == "prototype" && ast.IsIdentifier(skipCasts(n.Expression())):
			p.scanProto(n, h)
		case ast.IsCallExpression(n):
			callee := n.Expression()
			args := n.Arguments()
			// vi.spyOn(Math, "random"), (t.)mock.method(Math, "random", fn):
			// a member of a built-in global, bound module, or class static method.
			matchedStaticOrGlobal := false
			if ast.IsPropertyAccessExpression(callee) && len(args) >= 2 && ast.IsStringLiteral(args[1]) && ast.IsIdentifier(args[0]) &&
				(callee.Name().Text() == "spyOn" || callee.Name().Text() == "method") {
				if key := args[0].Text() + "." + args[1].Text(); spyableGlobals[key] && p.isLibSymbol(p.c.GetSymbolAtLocation(args[0])) {
					h.globals[key] = true
					matchedStaticOrGlobal = true
				} else if g := args[0].Text(); (g == "globalThis" || g == "global") && spyableGlobals["globalThis."+args[1].Text()] {
					if s := p.c.GetSymbolAtLocation(args[0]); s == nil || len(s.Declarations) == 0 || p.isLibSymbol(s) {
						h.globals["globalThis."+args[1].Text()] = true
						matchedStaticOrGlobal = true
					}
				}
				if ref, ok := p.boundSyms[p.c.GetSymbolAtLocation(args[0])]; ok && (ref.isDefault || ref.isNamespace) {
					h.bound[ref.spec.Package+"."+args[1].Text()] = true
					matchedStaticOrGlobal = true
				}
				if sm := p.classStaticMethod(args[0], args[1].Text()); sm != nil {
					h.statics[sm] = true
					matchedStaticOrGlobal = true
				}
			}
			isViSpyOn := ast.IsPropertyAccessExpression(callee) && callee.Name().Text() == "spyOn" &&
				ast.IsIdentifier(callee.Expression()) && callee.Expression().Text() == "vi"
			isMockMethod := ast.IsPropertyAccessExpression(callee) && callee.Name().Text() == "method" &&
				((ast.IsIdentifier(callee.Expression()) && callee.Expression().Text() == "mock") ||
					(ast.IsPropertyAccessExpression(callee.Expression()) && callee.Expression().Name().Text() == "mock"))
			if (isViSpyOn || isMockMethod) && len(args) >= 2 && ast.IsStringLiteral(args[1]) {
				if fd := p.namespaceFunc(args[0], args[1].Text()); fd != nil {
					h.funcs[fd] = true
				} else if sm := p.classStaticMethod(args[0], args[1].Text()); sm != nil {
					h.statics[sm] = true
				} else if !matchedStaticOrGlobal && (isMockMethod || len(args) == 2 || !ast.IsStringLiteral(args[2])) {
					h.methodNames[args[1].Text()] = true
				}
			}
		case ast.IsBinaryExpression(n) && n.AsBinaryExpression().OperatorToken.Kind == ast.KindEqualsToken:
			left := n.AsBinaryExpression().Left
			if ast.IsPropertyAccessExpression(left) && (p.isLooseCastValue(left.Expression()) || p.classMethodDecl(left) != nil) {
				h.methodNames[left.Name().Text()] = true
			}
		case ast.IsAsExpression(n) && isLooseCast(n):
			for _, d := range p.classDeclsOfType(p.c.GetTypeFromTypeNode(n.Type())) {
				h.classes[d] = true
			}
		}
		n.ForEachChild(visit)
		return false
	}
	root.ForEachChild(visit)
}

// isLooseCastValue reports an expression that is a loose cast, or a
// variable initialized with one.
func (p *Plan) isLooseCastValue(n *ast.Node) bool {
	n = ast.SkipParentheses(n)
	if isLooseCast(n) {
		return true
	}
	if !ast.IsIdentifier(n) {
		return false
	}
	s := p.c.GetSymbolAtLocation(n)
	if s == nil || len(s.Declarations) != 1 {
		return false
	}
	d := s.Declarations[0]
	return ast.IsVariableDeclaration(d) && d.Initializer() != nil && isLooseCast(d.Initializer())
}

// hookedMember reports whether the member tsName of class cls checks for a
// replacement, and whether cls is fake-able.
func (p *Plan) hookedMember(cls *ast.Node, tsName string) (hooked, fake bool) {
	h := p.hooks()
	fake = h.classes[cls]
	return fake || h.methodNames[tsName], fake
}

// classHooked reports whether any member of cls, or of a class in its
// hierarchy, is hooked: the hierarchy's root then embeds rt.ScriptgoOverrides.
func (p *Plan) classHooked(cls *ast.Node) bool {
	h := p.hooks()
	if h.classes[cls] {
		return true
	}
	for _, m := range cls.Members() {
		if (ast.IsMethodDeclaration(m) || ast.IsGetAccessorDeclaration(m)) && m.Body() != nil && m.Name() != nil &&
			ast.IsIdentifier(m.Name()) && !ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) && h.methodNames[m.Name().Text()] {
			return true
		}
	}
	return false
}

// hierarchyHooked reports whether a class in the hierarchy of cls (its
// bases and the classes derived from them) is hooked.
func (p *Plan) hierarchyHooked(cls *ast.Node) bool {
	root := cls
	for b := p.base[root]; b != nil; b = p.base[b] {
		root = b
	}
	for decl := range p.classes {
		r := decl
		for b := p.base[r]; b != nil; b = p.base[b] {
			r = b
		}
		if r == root && p.classHooked(decl) {
			return true
		}
	}
	return false
}

// namespaceModule is the module a namespace import names (import * as ns),
// given ns used as a value.
func (p *Plan) namespaceModule(ns *ast.Node) *ast.Symbol {
	if !ast.IsIdentifier(ns) {
		return nil
	}
	s := p.c.GetSymbolAtLocation(ns)
	if ns.Parent != nil && ast.IsShorthandPropertyAssignment(ns.Parent) {
		if vs := p.c.GetShorthandAssignmentValueSymbol(ns.Parent); vs != nil {
			s = vs
		}
	}
	if s == nil || len(s.Declarations) == 0 || !ast.IsNamespaceImport(s.Declarations[0]) {
		return nil
	}
	return p.c.GetAliasedSymbol(s)
}

// namespaceFunc is the program function the namespace ns exports as name.
func (p *Plan) namespaceFunc(ns *ast.Node, name string) *ast.Node {
	mod := p.namespaceModule(ns)
	if mod == nil {
		return nil
	}
	for _, exp := range p.c.GetExportsOfModule(mod) {
		if exp.Name != name {
			continue
		}
		if exp.Flags&ast.SymbolFlagsAlias != 0 {
			if t := p.c.GetAliasedSymbol(exp); t != nil {
				exp = t
			}
		}
		for _, d := range exp.Declarations {
			if ast.IsFunctionDeclaration(d) && d.Body() != nil && len(d.TypeParameters()) == 0 &&
				!ast.GetSourceFileOfNode(d).IsDeclarationFile {
				return d
			}
		}
	}
	return nil
}

// spiedExportAccessor returns the .DefineAccessor(...) call for an exported
// function that is spied on through a module namespace, or ("", false).
func (e *Emitter) spiedExportAccessor(exportName string, target *ast.Symbol, h *hookSet) (string, bool) {
	for _, fd := range target.Declarations {
		if !h.funcs[fd] {
			continue
		}
		owner, prefix := e.plan, ""
		if e.plan.ws != nil {
			if o := e.plan.ws.byFile[ast.GetSourceFileOfNode(fd)]; o != nil && o != e.plan {
				owner, prefix = o, o.wsAlias+"."
				e.useAlias(o.wsAlias, o.goPackage)
			}
		}
		goName := owner.nameOf(fd)
		if goName == "" {
			continue
		}
		v := prefix + goName + "_spy"
		return fmt.Sprintf(".DefineAccessor(%q, func() rt.Value { if %s != nil { return %s }; return rt.Value(%s%s_impl) }, func(v rt.Value) { %s = v })",
			exportName, v, v, prefix, goName, v), true
	}
	return "", false
}

// classStaticMethod is the static method named name on the program class that
// clsExpr refers to (vi.spyOn(C, "create")), or nil.
func (p *Plan) classStaticMethod(clsExpr *ast.Node, name string) *ast.Node {
	clsExpr = skipCasts(clsExpr)
	if !ast.IsIdentifier(clsExpr) {
		return nil
	}
	s := p.c.GetSymbolAtLocation(clsExpr)
	if s == nil {
		return nil
	}
	if s.Flags&ast.SymbolFlagsAlias != 0 {
		if t := p.c.GetAliasedSymbol(s); t != nil {
			s = t
		}
	}
	for _, d := range s.Declarations {
		if !ast.IsClassDeclaration(d) || ast.GetSourceFileOfNode(d).IsDeclarationFile || len(p.classTypeParams(d)) > 0 {
			continue
		}
		for _, m := range d.Members() {
			if ast.IsMethodDeclaration(m) && ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) &&
				m.Body() != nil && m.Name() != nil && ast.IsIdentifier(m.Name()) &&
				m.Name().Text() == name && len(m.TypeParameters()) == 0 {
				return m
			}
		}
	}
	return nil
}

// spiedStaticMethods returns the static methods of class cls that are spied on.
func (p *Plan) spiedStaticMethods(cls *ast.Node) []*ast.Node {
	h := p.hooks()
	var out []*ast.Node
	for _, m := range cls.Members() {
		if ast.IsMethodDeclaration(m) && ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) && h.statics[m] {
			out = append(out, m)
		}
	}
	return out
}

// classHasStaticSpy reports whether any static method of class cls is spied on.
func (p *Plan) classHasStaticSpy(cls *ast.Node) bool {
	return len(p.spiedStaticMethods(cls)) > 0
}

// classMethodDecl is the instance method of a program class that the
// property access n names, if it names one.
func (p *Plan) classMethodDecl(n *ast.Node) *ast.Node {
	if !ast.IsPropertyAccessExpression(n) {
		return nil
	}
	s := p.c.GetSymbolAtLocation(n.Name())
	if s == nil || s.Flags&ast.SymbolFlagsMethod == 0 || s.ValueDeclaration == nil {
		return nil
	}
	d := s.ValueDeclaration
	if !ast.IsMethodDeclaration(d) || d.Body() == nil || ast.HasSyntacticModifier(d, ast.ModifierFlagsStatic) ||
		d.Parent == nil || !ast.IsClassDeclaration(d.Parent) || len(p.classTypeParams(d.Parent)) > 0 ||
		ast.GetSourceFileOfNode(d).IsDeclarationFile {
		return nil
	}
	return d
}

// hookedMethodAt is the class (and its Go name) of the replaceable method
// the property access n names (hooks.go), or nil.
func (e *Emitter) hookedMethodAt(n *ast.Node) (*ast.Node, string) {
	d := e.plan.classMethodDecl(n)
	if d == nil {
		return nil, ""
	}
	cls := d.Parent
	if hooked, _ := e.plan.hookedMember(cls, n.Name().Text()); !hooked {
		return nil, ""
	}
	owner := e.plan
	if e.plan.ws != nil {
		if o := e.plan.ws.byFile[ast.GetSourceFileOfNode(cls)]; o != nil {
			owner = o
		}
	}
	return cls, owner.classes[cls]
}

// scanProto records the methods taken from the prototype C.prototype (n).
func (p *Plan) scanProto(n *ast.Node, h *hookSet) {
	var cls *ast.Node
	if s := p.c.GetSymbolAtLocation(skipCasts(n.Expression())); s != nil && !p.isLibSymbol(s) {
		if s.Flags&ast.SymbolFlagsAlias != 0 {
			s = p.c.GetAliasedSymbol(s)
		}
		for _, d := range s.Declarations {
			if ast.IsClassDeclaration(d) && !ast.GetSourceFileOfNode(d).IsDeclarationFile {
				cls = d
			}
		}
	}
	if cls == nil {
		return
	}
	names := h.proto[cls]
	if names == nil {
		names = map[string]bool{}
		h.proto[cls] = names
	}
	// Walk up through parentheses and casts.
	at := n
	var castType *ast.Node
	for {
		par := at.Parent
		if par == nil {
			break
		}
		if ast.IsParenthesizedExpression(par) {
			at = par
			continue
		}
		if ast.IsAsExpression(par) || par.Kind == ast.KindSatisfiesExpression {
			if k := par.Type().Kind; k != ast.KindUnknownKeyword && k != ast.KindAnyKeyword {
				castType = par.Type()
			}
			at = par
			continue
		}
		break
	}
	par := at.Parent
	switch {
	case par != nil && ast.IsPropertyAccessExpression(par) && par.Expression() == at && castType == nil:
		names[par.Name().Text()] = true
		return
	case par != nil && ast.IsCallExpression(par) && len(par.Arguments()) >= 2 && par.Arguments()[0] == at &&
		ast.IsStringLiteral(par.Arguments()[1]) && ast.IsPropertyAccessExpression(par.Expression()) &&
		par.Expression().Name().Text() == "get":
		names[par.Arguments()[1].Text()] = true
		return
	case castType != nil:
		props := p.c.GetPropertiesOfType(p.c.GetTypeFromTypeNode(castType))
		for _, prop := range props {
			names[prop.Name] = true
		}
		if len(props) > 0 {
			return
		}
		// An index signature (Record<string, unknown>): any method.
	}
	names["*"] = true
}

// protoMethods are the methods of class cls that its prototype hands out.
func (p *Plan) protoMethods(cls *ast.Node) []*ast.Node {
	names := p.hooks().proto[cls]
	if len(names) == 0 {
		return nil
	}
	var out []*ast.Node
	for _, m := range cls.Members() {
		if !ast.IsMethodDeclaration(m) || m.Body() == nil || m.Name() == nil || ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) {
			continue
		}
		if !ast.IsIdentifier(m.Name()) || !names["*"] && !names[m.Name().Text()] {
			continue
		}
		out = append(out, m)
	}
	return out
}

// skipCasts is n without parentheses, `as` and `satisfies` around it.
func skipCasts(n *ast.Node) *ast.Node {
	for {
		switch {
		case ast.IsParenthesizedExpression(n):
			n = n.Expression()
		case ast.IsAsExpression(n) || n.Kind == ast.KindSatisfiesExpression || n.Kind == ast.KindNonNullExpression:
			n = n.Expression()
		default:
			return n
		}
	}
}
