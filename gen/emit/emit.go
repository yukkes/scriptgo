// Package emit writes one Go file for one TypeScript source file. The output
// keeps the source's shape: a TS function is one Go function, a class is a
// struct with methods, and names stay as written. A construct the emitter does
// not handle is recorded in Unsupported with its position; the emitter never
// falls back silently.
package emit

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/scanner"
)

// Unsupported is a construct the emitter could not translate.
type Unsupported struct {
	Kind string
	File string
	Line int
	Text string
}

// expr is a translated expression.
type expr struct {
	c string // Go source
	t string // Go type; "" for no value
	// k holds the value of a numeric constant. The emitter folds constant
	// arithmetic itself: Go would fold it exactly instead of rounding each
	// step to float64 as JavaScript does.
	k *float64
}

type unhandled struct{}

// Emitter translates one source file.
type Emitter struct {
	Unsupported []Unsupported

	program    *compiler.Program
	plan       *Plan
	module     *Module
	c          *checker.Checker
	sf         *ast.SourceFile
	m          *typeMapper
	lines      []string
	pkgLines   []string
	indent     int
	imports    map[string]bool
	refs       map[*ast.Symbol]int
	topLevel   map[*ast.Symbol]bool
	returnType []string
	tmp        int
	// preset holds the value an optional chain already evaluated for a node,
	// and plainRoot the `?.` nodes inside the chain being translated.
	preset    map[*ast.Node]expr
	plainRoot map[*ast.Node]bool
	inChain   map[*ast.Node]bool
}

// New prepares an emitter for one module of the plan.
func New(plan *Plan, m *Module) *Emitter {
	e := &Emitter{
		program:  plan.program,
		plan:     plan,
		module:   m,
		c:        plan.c,
		sf:       m.File,
		imports:  map[string]bool{"scriptgo/rt": true},
		refs:     map[*ast.Symbol]int{},
		topLevel: map[*ast.Symbol]bool{},
		preset:    map[*ast.Node]expr{},
		plainRoot: map[*ast.Node]bool{},
		inChain:   map[*ast.Node]bool{},
	}
	e.m = &typeMapper{c: plan.c, classOf: plan.className, isLib: e.isLib}
	e.countReferences(m.File.AsNode())
	return e
}

// isLib reports whether every declaration of s is in a default library or in
// an @types package: the names the runtime implements.
func (e *Emitter) isLib(s *ast.Symbol) bool {
	if s == nil || len(s.Declarations) == 0 {
		return false
	}
	for _, d := range s.Declarations {
		f := ast.GetSourceFileOfNode(d)
		if !e.program.IsSourceFileDefaultLibrary(f.Path()) && !strings.Contains(f.FileName(), "/node_modules/@types/") {
			return false
		}
	}
	return true
}

// ---- output helpers ---------------------------------------------------

func (e *Emitter) line(format string, args ...any) {
	s := format
	if len(args) > 0 {
		s = fmt.Sprintf(format, args...)
	}
	e.lines = append(e.lines, strings.Repeat("\t", e.indent)+s)
}

func (e *Emitter) lineNumber(n *ast.Node) int {
	return scanner.GetECMALineOfPosition(e.sf, scanner.GetTokenPosOfNode(n, e.sf, false)) + 1
}

func (e *Emitter) fail(n *ast.Node, kind string) {
	text := scanner.GetSourceTextOfNodeFromSourceFile(e.sf, n, false)
	text, _, _ = strings.Cut(text, "\n")
	if len(text) > 100 {
		text = text[:100]
	}
	e.Unsupported = append(e.Unsupported, Unsupported{Kind: kind, File: e.sf.FileName(), Line: e.lineNumber(n), Text: text})
	panic(unhandled{})
}

func (e *Emitter) typeOf(n *ast.Node) *checker.Type { return e.c.GetTypeAtLocation(n) }

func (e *Emitter) goTypeOf(n *ast.Node) string { return e.m.goType(e.typeOf(n)) }

// objectType is the type of a member access's object without undefined and
// null: inside an optional chain the object is known to be present.
func (e *Emitter) objectType(n *ast.Node) *checker.Type {
	t, _ := e.m.withoutNullish(e.typeOf(n))
	return t
}

func (e *Emitter) fresh(prefix string) string {
	e.tmp++
	return fmt.Sprintf("%s%d", prefix, e.tmp)
}

func (e *Emitter) use(pkg string) { e.imports[pkg] = true }

func (e *Emitter) countReferences(root *ast.Node) {
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		if ast.IsIdentifier(n) {
			p := n.Parent
			isDeclName := p != nil && (ast.IsVariableDeclaration(p) || ast.IsParameterDeclaration(p)) && p.Name() == n
			if !isDeclName {
				if s := e.c.GetSymbolAtLocation(n); s != nil {
					e.refs[s]++
				}
			}
		}
		n.ForEachChild(visit)
		return false
	}
	visit(root)
}

func (e *Emitter) unused(name *ast.Node) bool {
	s := e.c.GetSymbolAtLocation(name)
	return s != nil && e.refs[s] == 0
}

// ---- file -------------------------------------------------------------

// EmitFile returns the Go source for the module. The module's top-level
// code runs in its init function; the entry module also gets func main.
func (e *Emitter) EmitFile(entry bool) string {
	var body []*ast.Node
	var inits []string
	for _, s := range e.sf.Statements.Nodes {
		switch {
		case ast.IsFunctionDeclaration(s):
			e.guard(s, func() { e.functionDeclaration(s) })
		case ast.IsClassDeclaration(s):
			e.guard(s, func() { e.classDeclaration(s) })
		case ast.IsInterfaceDeclaration(s) || ast.IsTypeAliasDeclaration(s):
		case ast.IsImportDeclaration(s) || ast.IsExportDeclaration(s):
			// Imports run first, in order, before the module's own code.
			if ast.IsTypeOnlyImportOrExportDeclaration(s) {
				continue
			}
			var specifier *ast.Node
			if ast.IsImportDeclaration(s) {
				specifier = s.AsImportDeclaration().ModuleSpecifier
			} else {
				specifier = s.AsExportDeclaration().ModuleSpecifier
			}
			if specifier == nil {
				continue
			}
			if m := e.plan.moduleOf(specifier); m != nil {
				inits = append(inits, m.InitFunc+"()")
			}
		case ast.IsExportAssignment(s):
			if s.AsExportAssignment().IsExportEquals {
				e.guard(s, func() { e.fail(s, "export =") })
				continue
			}
			e.pkgLines = append(e.pkgLines, fmt.Sprintf("var %s %s", e.plan.nameOf(s), e.valueType(s.Expression())))
			body = append(body, s)
		case ast.IsVariableStatement(s):
			for _, d := range s.AsVariableStatement().DeclarationList.AsVariableDeclarationList().Declarations.Nodes {
				if !ast.IsIdentifier(d.Name()) {
					continue
				}
				if sym := e.c.GetSymbolAtLocation(d.Name()); sym != nil {
					e.topLevel[sym] = true
				}
				e.pkgLines = append(e.pkgLines, fmt.Sprintf("var %s %s", e.plan.nameOf(d), e.declaredType(d)))
			}
			body = append(body, s)
		default:
			body = append(body, s)
		}
	}
	decls := e.lines
	e.lines = nil
	flag := e.module.InitFunc + "_done"
	e.pkgLines = append(e.pkgLines, "var "+flag+" bool")
	e.line("func %s() {", e.module.InitFunc)
	e.indent++
	e.line("if %s {", flag)
	e.line("\treturn")
	e.line("}")
	e.line("%s = true", flag)
	for _, call := range inits {
		e.line("%s", call)
	}
	for _, s := range body {
		e.guard(s, func() {
			if ast.IsExportAssignment(s) {
				x := s.Expression()
				e.line("%s = %s", e.plan.nameOf(s), e.coerce(e.expr(x), e.valueType(x), x))
				return
			}
			e.statement(s)
		})
	}
	e.indent--
	e.line("}")
	if entry {
		e.line("")
		e.line("func main() {")
		e.line("\trt.Run(%s)", e.module.InitFunc)
		e.line("}")
	}
	var imports []string
	for i := range e.imports {
		imports = append(imports, "\t\""+i+"\"")
	}
	sort.Strings(imports)
	out := []string{"// Code generated by scriptgo from " + filepath.Base(e.sf.FileName()) + ". DO NOT EDIT.", "", "package main", "", "import ("}
	out = append(out, imports...)
	out = append(out, ")", "", "var _ rt.Value", "")
	out = append(out, e.pkgLines...)
	out = append(out, "")
	out = append(out, decls...)
	out = append(out, e.lines...)
	return strings.Join(out, "\n") + "\n"
}

func (e *Emitter) valueType(x *ast.Node) string {
	if t := e.goTypeOf(x); t != "" {
		return t
	}
	return Dyn
}

// guard translates one top-level unit; an unsupported construct replaces the
// unit's output with a panic that names the position.
func (e *Emitter) guard(n *ast.Node, f func()) {
	// A nested function literal swaps the line buffer while it emits; restore
	// the buffer this unit started with, not whichever one is current.
	lines, mark, indent, ret := e.lines, len(e.lines), e.indent, len(e.returnType)
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(unhandled); !ok {
				panic(r)
			}
			e.lines, e.indent, e.returnType = lines[:mark], indent, e.returnType[:ret]
			e.line("panic(\"scriptgo: unsupported at %s:%d\")", filepath.Base(e.sf.FileName()), e.lineNumber(n))
		}
	}()
	f()
}

func (e *Emitter) declaredType(d *ast.Node) string {
	if t := e.m.goType(e.c.GetTypeAtLocation(d.Name())); t != "" {
		return t
	}
	return Dyn
}

// ---- declarations -----------------------------------------------------

type signature struct {
	params string
	ret    string
	names  []string
	types  []string
	// prologue lines start the body: a rest parameter arrives as a Go
	// variadic slice and becomes the array the body uses.
	prologue []string
}

func (e *Emitter) signature(n *ast.Node) signature {
	sig := e.c.GetSignatureFromDeclaration(n)
	if sig == nil {
		e.fail(n, "signature")
	}
	var s signature
	var parts []string
	for _, p := range n.Parameters() {
		pd := p.AsParameterDeclaration()
		if !ast.IsIdentifier(p.Name()) {
			e.fail(p, "destructured parameter")
		}
		name := GoName(p.Name().Text())
		t := e.paramType(p)
		if pd.DotDotDotToken != nil {
			if !hasPrefix(t, "*rt.Array[") {
				e.fail(p, "rest parameter of type "+t)
			}
			el := t[len("*rt.Array[") : len(t)-1]
			s.names = append(s.names, name)
			s.types = append(s.types, "..."+el)
			parts = append(parts, name+"_rest ..."+el)
			s.prologue = append(s.prologue, name+" := rt.NewArray["+el+"]("+name+"_rest...)")
			continue
		}
		// An optional parameter keeps its type with undefined, which is a nil
		// pointer or rt.Value. A parameter with a default has the type without
		// undefined: every caller passes a value, the default when it omits one.
		s.names = append(s.names, name)
		s.types = append(s.types, t)
		parts = append(parts, name+" "+t)
	}
	s.params = strings.Join(parts, ", ")
	s.ret = e.m.goType(e.c.GetReturnTypeOfSignature(sig))
	return s
}

// paramType is the Go type of a parameter declaration.
func (e *Emitter) paramType(p *ast.Node) string {
	if t := e.goTypeOf(p.Name()); t != "" {
		return t
	}
	return Dyn
}

func retSuffix(ret string) string {
	if ret == "" {
		return ""
	}
	return " " + ret
}

func (e *Emitter) typeParams(n *ast.Node) (decl, use string) {
	tps := n.TypeParameters()
	if len(tps) == 0 {
		return "", ""
	}
	var d, u []string
	for _, tp := range tps {
		name := GoName(tp.Name().Text())
		d = append(d, name+" any")
		u = append(u, name)
	}
	return "[" + strings.Join(d, ", ") + "]", "[" + strings.Join(u, ", ") + "]"
}

func (e *Emitter) functionDeclaration(n *ast.Node) {
	fd := n.AsFunctionDeclaration()
	if n.Name() == nil || n.Body() == nil {
		e.fail(n, "function without name or body")
	}
	if fd.AsteriskToken != nil {
		e.fail(n, "generator function")
	}
	if ast.HasSyntacticModifier(n, ast.ModifierFlagsAsync) {
		e.fail(n, "async function")
	}
	sig := e.signature(n)
	tp, _ := e.typeParams(n)
	e.line("func %s%s(%s)%s {", e.plan.nameOf(n), tp, sig.params, retSuffix(sig.ret))
	e.functionBody(n.Body(), sig.ret, sig.prologue...)
	e.line("}")
	e.line("")
}

func (e *Emitter) functionBody(body *ast.Node, ret string, prologue ...string) {
	e.returnType = append(e.returnType, ret)
	e.indent++
	for _, l := range prologue {
		e.line("%s", l)
	}
	for _, s := range body.Statements() {
		e.statement(s)
	}
	if ret != "" && !endsWithReturn(body) {
		e.line(`panic("scriptgo: missing return")`)
	}
	e.indent--
	e.returnType = e.returnType[:len(e.returnType)-1]
}

type field struct {
	name, typ string
	init      *ast.Node
	param     bool
}

func (e *Emitter) classDeclaration(n *ast.Node) {
	cd := n.AsClassDeclaration()
	if n.Name() == nil {
		e.fail(n, "anonymous class")
	}
	if cd.HeritageClauses != nil {
		for _, h := range cd.HeritageClauses.Nodes {
			if h.AsHeritageClause().Token == ast.KindExtendsKeyword {
				e.fail(n, "class inheritance")
			}
		}
	}
	name := e.plan.nameOf(n)
	var fields []field
	var ctor *ast.Node
	for _, member := range n.Members() {
		switch {
		case ast.IsPropertyDeclaration(member):
			if ast.HasSyntacticModifier(member, ast.ModifierFlagsStatic) {
				e.fail(member, "static field")
			}
			if !ast.IsIdentifier(member.Name()) {
				e.fail(member, "computed or private field name")
			}
			t := e.goTypeOf(member.Name())
			if t == "" {
				t = Dyn
			}
			fields = append(fields, field{name: GoName(member.Name().Text()), typ: t, init: member.Initializer()})
		case ast.IsConstructorDeclaration(member):
			ctor = member
			for _, p := range member.Parameters() {
				if ast.IsParameterPropertyDeclaration(p, member) && ast.IsIdentifier(p.Name()) {
					fields = append(fields, field{name: GoName(p.Name().Text()), typ: e.goTypeOf(p.Name()), param: true})
				}
			}
		}
	}
	tp, tpUse := e.typeParams(n)
	e.line("type %s%s struct {", name, tp)
	for _, f := range fields {
		e.line("\t%s %s", f.name, f.typ)
	}
	e.line("}")
	e.line("")
	sig := signature{}
	if ctor != nil {
		sig = e.signature(ctor)
	}
	e.line("func New%s%s(%s) *%s%s {", name, tp, sig.params, name, tpUse)
	e.indent++
	e.line("this := &%s%s{}", name, tpUse)
	for _, l := range sig.prologue {
		e.line("%s", l)
	}
	for _, f := range fields {
		if f.init != nil {
			e.line("this.%s = %s", f.name, e.coerce(e.expr(f.init), f.typ, f.init))
		} else if f.param {
			e.line("this.%s = %s", f.name, f.name)
		}
	}
	if ctor != nil && ctor.Body() != nil {
		e.returnType = append(e.returnType, "")
		for _, s := range ctor.Body().Statements() {
			if ast.IsReturnStatement(s) {
				e.fail(s, "return in constructor")
			}
			e.statement(s)
		}
		e.returnType = e.returnType[:len(e.returnType)-1]
	}
	e.line("return this")
	e.indent--
	e.line("}")
	e.line("")
	for _, member := range n.Members() {
		isGet, isSet := ast.IsGetAccessorDeclaration(member), ast.IsSetAccessorDeclaration(member)
		if !ast.IsMethodDeclaration(member) && !isGet && !isSet {
			continue
		}
		if !ast.IsIdentifier(member.Name()) {
			e.fail(member, "computed method name")
		}
		if member.Body() == nil {
			continue
		}
		if ast.IsMethodDeclaration(member) && member.AsMethodDeclaration().AsteriskToken != nil {
			e.fail(member, "generator method")
		}
		if ast.HasSyntacticModifier(member, ast.ModifierFlagsAsync) {
			e.fail(member, "async method")
		}
		msig := e.signature(member)
		method := GoName(member.Name().Text())
		if isGet {
			method = "get_" + member.Name().Text()
		} else if isSet {
			method = "set_" + member.Name().Text()
		}
		if ast.HasSyntacticModifier(member, ast.ModifierFlagsStatic) {
			e.line("func %s_%s%s(%s)%s {", name, method, tp, msig.params, retSuffix(msig.ret))
		} else {
			e.line("func (this *%s%s) %s(%s)%s {", name, tpUse, method, msig.params, retSuffix(msig.ret))
		}
		e.functionBody(member.Body(), msig.ret, msig.prologue...)
		e.line("}")
		e.line("")
	}
	// console.log prints an instance as `Name { field: value }`.
	var names, values []string
	for _, f := range fields {
		names = append(names, `"`+f.name+`"`)
		values = append(values, "this."+f.name)
	}
	e.line("func (this *%s%s) InspectFields() (string, []string, []rt.Value) {", name, tpUse)
	e.line("\treturn %q, []string{%s}, []rt.Value{%s}", n.Name().Text(), strings.Join(names, ", "), strings.Join(values, ", "))
	e.line("}")
	e.line("")
}

func endsWithReturn(body *ast.Node) bool {
	stmts := body.Statements()
	if len(stmts) == 0 {
		return false
	}
	last := stmts[len(stmts)-1]
	if ast.IsReturnStatement(last) || ast.IsThrowStatement(last) {
		return true
	}
	if ast.IsIfStatement(last) && last.AsIfStatement().ElseStatement != nil {
		branch := func(s *ast.Node) bool {
			if ast.IsBlock(s) {
				return endsWithReturn(s)
			}
			return ast.IsReturnStatement(s) || ast.IsThrowStatement(s)
		}
		is := last.AsIfStatement()
		return branch(is.ThenStatement) && branch(is.ElseStatement)
	}
	return false
}
