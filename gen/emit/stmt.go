package emit

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
)

func (e *Emitter) statement(n *ast.Node) {
	e.leadingComments(n)
	switch {
	case ast.IsVariableStatement(n):
		var roots []*ast.Node
		if ds := n.AsVariableStatement().DeclarationList.AsVariableDeclarationList().Declarations.Nodes; len(ds) == 1 && ast.IsIdentifier(ds[0].Name()) {
			roots = append(roots, ds[0].Initializer())
		}
		e.withHoisting(roots, func() { e.variableStatement(n) })
	case ast.IsExpressionStatement(n) && ast.IsOptionalChain(ast.SkipParentheses(n.Expression())):
		// x?.f(): if v := x; v != nil { v.f() }.
		x := ast.SkipParentheses(n.Expression())
		v, lp := e.lowered(x)
		if lp == nil {
			if v.t == "" || ((ast.IsCallExpression(x) || ast.IsNewExpression(x)) && isGoCallStmt(v.c)) {
				e.line("%s", v.c)
			} else {
				e.line("_ = %s", v.c)
			}
			break
		}
		stmt := lp.rawKeep
		if stmt == "" {
			stmt = lp.arms[0].keep
		}
		if lp.rawKeepT != "" && !((ast.IsCallExpression(x) || ast.IsNewExpression(x)) && isGoCallStmt(stmt)) {
			stmt = "_ = " + stmt
		}
		e.ifHeads(lp.arms[0].heads, func() { e.line("%s", stmt) })
	case ast.IsExpressionStatement(n) && e.lowerAssignment(n.Expression()):
	case ast.IsExpressionStatement(n):
		e.withHoisting([]*ast.Node{n.Expression()}, func() { e.line("%s", e.simpleStatement(n.Expression())) })
	case ast.IsReturnStatement(n):
		e.withHoisting([]*ast.Node{n.Expression()}, func() { e.emitReturn(n) })
	case ast.IsIfStatement(n):
		var cond string
		e.withHoistingCond(n.AsIfStatement().Expression, func() { cond = e.condition(n.AsIfStatement().Expression) })
		e.ifStatementCond(n, "", cond)
	case ast.IsBlock(n):
		e.line("{")
		e.block(n)
		e.line("}")
	case ast.IsForStatement(n):
		e.forStatement(n)
	case ast.IsForOfStatement(n):
		e.forOfStatement(n)
	case ast.IsForInStatement(n):
		e.forInStatement(n)
	case n.Kind == ast.KindWhileStatement:
		e.line("for %s {", e.condition(n.Expression()))
		e.enterLoop(true)
		e.body(n.AsWhileStatement().Statement)
		e.leaveLoop(true)
		e.line("}")
	case n.Kind == ast.KindDoStatement:
		first := e.fresh("first")
		e.line("for %s := true; %s || %s; %s = false {", first, first, e.condition(n.Expression()), first)
		e.enterLoop(true)
		e.body(n.AsDoStatement().Statement)
		e.leaveLoop(true)
		e.line("}")
	case n.Kind == ast.KindBreakStatement:
		if l := n.AsBreakStatement().Label; l != nil {
			e.labeledJump(n, l.Text(), false)
			break
		}
		e.emitBreak()
	case n.Kind == ast.KindContinueStatement:
		if l := n.AsContinueStatement().Label; l != nil {
			e.labeledJump(n, l.Text(), true)
			break
		}
		e.emitContinue()
	case n.Kind == ast.KindLabeledStatement:
		e.labeledStatement(n)
	case ast.IsThrowStatement(n):
		// A thrown class instance is read dynamically where it is caught.
		e.line("rt.Throw(%s)", e.coerce(e.expr(n.Expression()), Dyn, n.Expression()))
	case ast.IsTryStatement(n):
		e.tryStatement(n)
	case ast.IsSwitchStatement(n):
		e.switchStatement(n)
	case ast.IsFunctionDeclaration(n):
		if !e.hoistedFuncs[n] {
			e.localFunction(n)
		}
	case ast.IsClassDeclaration(n):
		e.localClassDeclaration(n)
	case n.Kind == ast.KindEmptyStatement, n.Kind == ast.KindDebuggerStatement, ast.IsInterfaceDeclaration(n), ast.IsTypeAliasDeclaration(n):
	case ast.IsEnumDeclaration(n):
		e.enumDeclaration(n)
	case n.Kind == ast.KindModuleDeclaration:
		if isInstantiatedModule(n) {
			e.fail(n, "namespace with runtime values")
		}
	case ast.IsImportDeclaration(n):
		e.fail(n, "import")
	case ast.IsExportDeclaration(n) || ast.IsExportAssignment(n):
		e.fail(n, "export statement")
	default:
		e.fail(n, n.Kind.String())
	}
}

func (e *Emitter) predeclareClosures(stmts []*ast.Node) func() {
	// A local function declaration is hoisted in JS: declare its variable
	// before the block's statements so code above it (in closures) can
	// refer to it; localFunction assigns it where it is written.
	var fns []*ast.Node
	for _, s := range stmts {
		if !ast.IsFunctionDeclaration(s) || s.Body() == nil || s.Name() == nil {
			continue
		}
		if sym := e.c.GetSymbolAtLocation(s.Name()); sym == nil || e.topLevel[sym] {
			continue
		}
		fns = append(fns, s)
	}
	// Several of them are fields of one struct instead: each variable a
	// closure captures and assigns lives on the heap on its own, and every
	// closure holds a pointer to each one it uses; the struct is one
	// allocation, and a closure holds one pointer to it.
	env := ""
	if len(fns) >= localFuncEnvMin && !slices.ContainsFunc(fns, func(s *ast.Node) bool { return GoName(s.Name().Text()) == lazyMakeField }) {
		env = e.localFuncEnvName(fns[0].Parent)
	}
	early := e.earlyLocalFunctions(stmts)
	if env != "" {
		// Written at the top of the block, in the factory: every block
		// variable they read is declared before it.
		if early == nil {
			early = map[*ast.Node]bool{}
		}
		for _, s := range fns {
			early[s] = true
		}
	}
	// Index all block-local variable declarations by symbol and declaration order.
	declPos := map[*ast.Symbol]int{}
	declNode := map[*ast.Symbol]*ast.Node{}
	stmtPos := make([]int, len(stmts))
	declFirstPos := map[*ast.Node]int{}
	pos := 0
	for idx, s := range stmts {
		stmtPos[idx] = pos
		if !ast.IsVariableStatement(s) {
			pos++
			continue
		}
		for _, d := range s.AsVariableStatement().DeclarationList.AsVariableDeclarationList().Declarations.Nodes {
			declFirstPos[d] = pos
			if !ast.IsIdentifier(d.Name()) {
				// A destructuring declaration: index each bound name.
				for _, el := range bindingElements(d.Name()) {
					if sym := e.c.GetSymbolAtLocation(el.Name()); sym != nil && !e.topLevel[sym] {
						declPos[sym] = pos
						declNode[sym] = el
					}
					declFirstPos[el] = pos
					pos++
				}
				continue
			}
			sym := e.c.GetSymbolAtLocation(d.Name())
			if sym != nil && !e.topLevel[sym] {
				declPos[sym] = pos
				declNode[sym] = d
			}
			pos++
		}
	}
	// Mark any variable referenced before its declaration (including inside its own
	// initializer, e.g. `const { runner } = await setup(() => runner.emit())`).
	forwardUsed := map[*ast.Node]bool{}
	lazyUsed := map[*ast.Node]bool{}
	markFrom := func(root *ast.Node, minPos int, into map[*ast.Node]bool) {
		if root == nil {
			return
		}
		var walk func(n *ast.Node) bool
		walk = func(n *ast.Node) bool {
			if ast.IsIdentifier(n) {
				if sym := e.valueSymbolAt(n); sym != nil {
					if dp, ok := declPos[sym]; ok && dp >= minPos {
						dn := declNode[sym]
						forwardUsed[dn] = true
						if into != nil {
							into[dn] = true
						}
					}
				}
			}
			return n.ForEachChild(walk)
		}
		walk(root)
	}
	lazyFnSet := map[*ast.Node]bool{}
	if env != "" {
		for _, s := range fns {
			lazyFnSet[s] = true
		}
	}
	for idx, s := range stmts {
		if early[s] {
			// Written at the top of the block: every block variable it
			// reads is declared before it.
			var into map[*ast.Node]bool
			if lazyFnSet[s] {
				into = lazyUsed
			}
			markFrom(s, 0, into)
			continue
		}
		if !ast.IsVariableStatement(s) {
			markFrom(s, stmtPos[idx]+1, nil)
			continue
		}
		for _, d := range s.AsVariableStatement().DeclarationList.AsVariableDeclarationList().Declarations.Nodes {
			markFrom(d.Initializer(), declFirstPos[d], nil)
			if !ast.IsIdentifier(d.Name()) {
				for _, el := range bindingElements(d.Name()) {
					markFrom(el.Initializer(), declFirstPos[el], nil)
				}
			}
		}
	}
	var lazy []*ast.Node
	var popLifted func()
	lifted := false
	packedInEnv := map[*ast.Node]bool{}
	if env != "" {
		popLifted, lifted = e.tryLiftFuncEnv(env, fns[0].Parent, fns, stmts)
	}
	if env != "" && !lifted {
		e.line("var %s struct {", env)
		e.line("\t%s func(int)", lazyMakeField)
		usedField := map[string]bool{lazyMakeField: true}
		for _, s := range fns {
			savedErase := e.m.eraseTypeParams
			if len(s.TypeParameters()) > 0 {
				e.m.eraseTypeParams = true
			}
			sig := e.signature(s)
			e.m.eraseTypeParams = savedErase
			name := e.localFuncName(s)
			if i := strings.LastIndexByte(name, '.'); i >= 0 {
				name = name[i+1:]
			}
			usedField[name] = true
			e.line("\t%s func(%s)%s", name, strings.Join(sig.types, ", "), retSuffix(sig.ret))
			// Made at its first use (lazyLocalFunctions): a call that
			// returns early does not pay for the closures it never calls.
			e.lazyField[s] = env + "." + name
			e.plan.localRenames[s] = "rt.Lazy(&" + env + "." + name + ", " + env + "." + lazyMakeField + ", " + strconv.Itoa(len(lazy)) + ")"
			lazy = append(lazy, s)
			e.predeclared[s] = true
		}
		// Pack block-local variables captured by the lazy function factory
		// into the same struct so they share one allocation instead of
		// escaping individually (scalar fields last so GC ptrdata skips them).
		type envVar struct {
			decl *ast.Node
			name string
			typ  string
		}
		var ptrVars, scalarVars []envVar
		for _, s := range stmts {
			if !ast.IsVariableStatement(s) {
				continue
			}
			dl := s.AsVariableStatement().DeclarationList
			if dl.Flags&ast.NodeFlagsUsing != 0 {
				continue
			}
			for _, d := range dl.AsVariableDeclarationList().Declarations.Nodes {
				if !lazyUsed[d] || !ast.IsIdentifier(d.Name()) {
					continue
				}
				sym := e.c.GetSymbolAtLocation(d.Name())
				if sym == nil || e.topLevel[sym] || len(sym.Declarations) != 1 || e.plan.declarationOf(sym) != d {
					continue
				}
				name := GoName(d.Name().Text())
				if name == "_" || usedField[name] {
					continue
				}
				t := e.declaredType(d)
				if t == "" {
					continue
				}
				usedField[name] = true
				ev := envVar{decl: d, name: name, typ: t}
				if t == "float64" || t == "bool" {
					scalarVars = append(scalarVars, ev)
				} else {
					ptrVars = append(ptrVars, ev)
				}
			}
		}
		if e.plan.localRenames == nil && (len(ptrVars) > 0 || len(scalarVars) > 0) {
			e.plan.localRenames = map[*ast.Node]string{}
		}
		for _, ev := range append(ptrVars, scalarVars...) {
			e.line("\t%s %s", ev.name, ev.typ)
			e.plan.localRenames[ev.decl] = env + "." + ev.name
			e.predeclared[ev.decl] = true
			packedInEnv[ev.decl] = true
		}
		e.line("}")
		e.line("_ = %s", env)
	} else if !lifted {
		for _, s := range fns {
			savedErase := e.m.eraseTypeParams
			if len(s.TypeParameters()) > 0 {
				e.m.eraseTypeParams = true
			}
			sig := e.signature(s)
			e.m.eraseTypeParams = savedErase
			e.line("var %s func(%s)%s", e.localFuncName(s), strings.Join(sig.types, ", "), retSuffix(sig.ret))
			if e.unused(s.Name()) {
				e.line("_ = %s", e.localFuncName(s))
			}
			e.predeclared[s] = true
		}
	}
	for _, s := range stmts {
		if !ast.IsVariableStatement(s) {
			continue
		}
		for _, d := range s.AsVariableStatement().DeclarationList.AsVariableDeclarationList().Declarations.Nodes {
			if !ast.IsIdentifier(d.Name()) {
				for _, el := range bindingElements(d.Name()) {
					if !forwardUsed[el] || e.predeclared[el] {
						continue
					}
					name := GoName(el.Name().Text())
					if name == "_" {
						continue
					}
					t := e.paramType(el)
					if e.missingElementLocal(el) {
						t = Dyn
					}
					e.line("var %s %s", name, t)
					if e.unused(el.Name()) {
						e.line("_ = %s", name)
					}
					e.predeclared[el] = true
				}
				continue
			}
			if packedInEnv[d] || (lifted && e.predeclared[d]) {
				continue
			}
			sym := e.c.GetSymbolAtLocation(d.Name())
			if sym != nil && e.topLevel[sym] {
				continue
			}
			init := d.Initializer()
			isFn := init != nil && (ast.IsArrowFunction(init) || ast.IsFunctionExpression(init))
			if !isFn && !forwardUsed[d] {
				continue
			}
			name := GoName(d.Name().Text())
			t := e.declaredType(d)
			e.line("var %s %s", name, t)
			if e.unused(d.Name()) {
				e.line("_ = %s", name)
			}
			e.predeclared[d] = true
		}
	}
	if len(lazy) > 0 {
		e.line("%s.%s = func(%s int) {", env, lazyMakeField, lazyMakeParam)
		e.line("switch %s {", lazyMakeParam)
		for i, s := range lazy {
			e.line("case %d:", i)
			e.localFunction(s)
			e.hoistedFuncs[s] = true
		}
		e.line("}")
		e.line("}")
	}
	for _, s := range stmts {
		if early[s] && !e.hoistedFuncs[s] {
			e.localFunction(s)
			e.hoistedFuncs[s] = true
		}
	}
	return popLifted
}

// lazyMakeField is the field of a block's local function struct that makes
// the function its argument numbers (rt.Lazy).
const lazyMakeField = "_mk"

// lazyMakeParam names the factory's parameter: a name no TS variable the
// functions read is likely to have.
const lazyMakeParam = "_mkWhich"

// valueSymbolAt is the symbol of the value an identifier reads: for a
// shorthand property ({ x }), the variable x rather than the property.
func (e *Emitter) valueSymbolAt(n *ast.Node) *ast.Symbol {
	if p := n.Parent; p != nil && ast.IsShorthandPropertyAssignment(p) && p.Name() == n {
		if vs := e.c.GetShorthandAssignmentValueSymbol(p); vs != nil {
			return vs
		}
	}
	return e.c.GetSymbolAtLocation(n)
}

// earlyLocalFunctions are the block's local function declarations that code
// before them may call (a reference in an earlier statement, or in another
// such function): JS hoists a function declaration whole, so these are
// assigned at the top of the block rather than where they are written.
func (e *Emitter) earlyLocalFunctions(stmts []*ast.Node) map[*ast.Node]bool {
	fnAt := map[*ast.Symbol]int{}
	for i, s := range stmts {
		if !ast.IsFunctionDeclaration(s) || s.Body() == nil || s.Name() == nil {
			continue
		}
		if sym := e.c.GetSymbolAtLocation(s.Name()); sym != nil && !e.topLevel[sym] {
			fnAt[sym] = i
		}
	}
	if len(fnAt) == 0 {
		return nil
	}
	// direct[f] are the local functions f's body refers to.
	direct := map[*ast.Node][]*ast.Node{}
	refsOf := func(root *ast.Node) []*ast.Node {
		var out []*ast.Node
		var walk func(n *ast.Node) bool
		walk = func(n *ast.Node) bool {
			if ast.IsIdentifier(n) {
				if sym := e.valueSymbolAt(n); sym != nil {
					if j, ok := fnAt[sym]; ok {
						out = append(out, stmts[j])
					}
				}
			}
			return n.ForEachChild(walk)
		}
		walk(root)
		return out
	}
	index := map[*ast.Node]int{}
	for _, j := range fnAt {
		direct[stmts[j]] = refsOf(stmts[j].Body())
		index[stmts[j]] = j
	}
	early := map[*ast.Node]bool{}
	for i, s := range stmts {
		if ast.IsFunctionDeclaration(s) {
			continue
		}
		// Statement i may call any function it reaches; one written
		// after i (or reached through an early one) must be assigned first.
		seen := map[*ast.Node]bool{}
		queue := refsOf(s)
		for len(queue) > 0 {
			f := queue[0]
			queue = queue[1:]
			if seen[f] {
				continue
			}
			seen[f] = true
			if index[f] > i {
				early[f] = true
			}
			queue = append(queue, direct[f]...)
		}
	}
	// Functions reached from an early one run before their place too.
	var queue []*ast.Node
	for f := range early {
		queue = append(queue, f)
	}
	for len(queue) > 0 {
		f := queue[0]
		queue = queue[1:]
		for _, g := range direct[f] {
			if !early[g] {
				early[g] = true
				queue = append(queue, g)
			}
		}
	}
	return early
}

func (e *Emitter) block(n *ast.Node) {
	e.indent++
	stmts := n.Statements()
	if pop := e.predeclareClosures(stmts); pop != nil {
		defer pop()
	}
	for _, s := range stmts {
		e.statement(s)
	}
	e.indent--
}

func (e *Emitter) body(n *ast.Node) {
	if ast.IsBlock(n) {
		e.block(n)
		return
	}
	e.indent++
	e.statement(n)
	e.indent--
}

func isDirectFuncBodyStmt(n *ast.Node) bool {
	if n == nil || n.Parent == nil || !ast.IsBlock(n.Parent) {
		return false
	}
	gp := n.Parent.Parent
	if gp == nil {
		return false
	}
	switch gp.Kind {
	case ast.KindFunctionDeclaration, ast.KindFunctionExpression, ast.KindArrowFunction,
		ast.KindMethodDeclaration, ast.KindConstructor, ast.KindGetAccessor, ast.KindSetAccessor:
		return true
	}
	return false
}

func (e *Emitter) variableStatement(n *ast.Node) {
	declList := n.AsVariableStatement().DeclarationList
	isUsing := declList.Flags&ast.NodeFlagsUsing != 0
	isAwaitUsing := declList.Flags&ast.NodeFlagsBlockScoped == ast.NodeFlagsAwaitUsing
	if isUsing && !isDirectFuncBodyStmt(n) {
		e.fail(n, "using declaration outside function body")
	}
	for _, d := range declList.AsVariableDeclarationList().Declarations.Nodes {
		if ast.IsBindingPattern(d.Name()) {
			if d.Initializer() == nil {
				e.fail(d, "destructuring declaration without an initializer")
			}
			e.destructure(d.Name(), e.expr(d.Initializer()), !e.isTopLevelStatement(n))
			continue
		}
		name := GoName(d.Name().Text())
		t := e.declaredType(d)
		sym := e.c.GetSymbolAtLocation(d.Name())
		top := sym != nil && e.topLevel[sym]
		if top {
			name = e.plan.nameOf(d)
		} else if r := e.plan.localRenames[d]; r != "" {
			name = r
		}
		if init := d.Initializer(); init != nil && e.lowersToIf(init) && !(t == Dyn && (e.missingElementLocal(d) || e.typeofTestedDynRead(d))) && !e.castWriteLocal(d) && !e.refersTo(init, sym) {
			// cond ? a : b or logical/optional chain as statements: if cond { x = a } else { x = b }.
			fresh := !top && !e.predeclared[d]
			x := ast.SkipParentheses(init)
			if ast.IsConditionalExpression(x) {
				if fresh {
					e.line("var %s %s", name, t)
				}
				e.assignLoweredTo(name, t, x, fresh)
			} else if v, lp := e.lowered(x); lp != nil {
				if fresh && e.emitShortInitLogical(name, t, x, lp) {
					// Emitted as `x := a; if x == nil { x = b }`.
				} else {
					if fresh {
						e.line("var %s %s", name, t)
					}
					e.assignLoweredParts(name, t, x, v, lp, fresh)
				}
			} else {
				code := e.coerce(v, t, init)
				if !fresh {
					e.line("%s = %s", name, code)
				} else if e.canShortVarDecl(t, v, code) {
					e.line("%s := %s", name, code)
				} else {
					e.line("var %s %s = %s", name, t, code)
				}
			}
		} else if init != nil {
			var v string
			var initExpr expr
			canShort := false
			if t == Dyn && e.missingElementLocal(d) {
				v = e.maybeMissing(init).c
			} else if t == Dyn && e.typeofTestedDynRead(d) {
				x := init
				for ast.IsParenthesizedExpression(x) {
					x = x.Expression()
				}
				v = e.rawDynRead(x)
			} else if e.castWriteLocal(d) {
				// The asserted object itself, not a converted copy.
				x := init
				for ast.IsParenthesizedExpression(x) || ast.IsAsExpression(x) || x.Kind == ast.KindTypeAssertionExpression {
					x = x.Expression()
				}
				v = e.coerce(e.expr(x), Dyn, x)
			} else {
				initExpr = e.expr(init)
				v = e.coerce(initExpr, t, init)
				canShort = e.canShortVarDecl(t, initExpr, v)
			}
			if top || e.predeclared[d] {
				e.line("%s = %s", name, v)
			} else if e.refersTo(init, sym) {
				// An initializer that refers to the variable itself (e.g. a
				// recursive closure) requires the variable to be declared first.
				e.line("var %s %s", name, t)
				e.line("%s = %s", name, v)
			} else if canShort {
				e.line("%s := %s", name, v)
			} else {
				e.line("var %s %s = %s", name, t, v)
			}
		} else if !top && !e.predeclared[d] {
			if t == Dyn {
				e.line("var %s %s = rt.Undefined", name, t)
			} else {
				e.line("var %s %s", name, t)
			}
		} else if e.predeclared[d] && t == Dyn {
			e.line("%s = rt.Undefined", name)
		}
		if isUsing {
			if isAwaitUsing {
				e.line("defer rt.AsyncDispose(%s)", name)
			} else {
				e.line("defer rt.Dispose(%s)", name)
			}
		} else if !top && e.unused(d.Name()) {
			e.line("_ = %s", name)
		}
	}
}

// canShortVarDecl reports whether `name := v` has the exact same Go static type
// as `var name t = v`.
func (e *Emitter) canShortVarDecl(t string, initExpr expr, v string) bool {
	if t == "" || v == "" || v == "nil" || v == "rt.Undefined" {
		return false
	}
	if t == Dyn {
		// Safe only when v is a single call whose Go static return type is rt.Value.
		open := strings.IndexByte(v, '(')
		if open <= 0 {
			return false
		}
		callee := v[:open]
		if callee == "rt.Lazy" {
			// rt.Lazy(&fns.x, fns._mk, i)(args...) returns the local func's Go result type.
			close1 := matchingClose(v, open)
			return v == initExpr.c && initExpr.t == Dyn && close1 > open && close1+1 < len(v) && v[close1+1] == '(' && matchingClose(v, close1+1) == len(v)-1
		}
		if matchingClose(v, open) != len(v)-1 {
			return false
		}
		switch callee {
		case "rt.GetProp", "rt.OptGetProp", "rt.GetIndex", "rt.GetIndexStr", "rt.CallMethod", "rt.CallDynamic", "rt.AwaitValue", "rt.NullishOr",
			"rt.JSONParse", "rt.BoxNum", "rt.OptNumValue", "rt.Construct", "rt.ArrayElem", "rt.StrMatch", "rt.Value":
			return true
		case "rt.Await":
			return v == initExpr.c && initExpr.t == Dyn
		}
		if callee == "rt.CallMethod0[rt.Value]" || (strings.HasPrefix(callee, "rt.CallMethod") && strings.HasSuffix(callee, ", rt.Value]")) {
			return true
		}
		// User-compiled TS function/method call returning rt.Value (never a
		// builtin or Go stdlib/binding wrapper whose Go return type may differ).
		if v == initExpr.c && initExpr.t == Dyn &&
			!strings.HasPrefix(callee, "rt.") && !strings.HasPrefix(callee, "node_") && !strings.HasPrefix(callee, "bind_") &&
			!strings.HasPrefix(callee, "strings.") && !strings.HasPrefix(callee, "math.") && !strings.HasPrefix(callee, "regexp.") &&
			!strings.HasPrefix(callee, "strconv.") && !strings.HasPrefix(callee, "fmt.") && !strings.HasPrefix(callee, "func(") &&
			isPlainGoCallee(callee) {
			return true
		}
		return false
	}
	if t == "float64" && isBareIntLiteral(v) {
		return false
	}
	// Never shorten interface targets unless the RHS already has that exact
	// interface type (e.g. a concrete struct literal `&Foo{}` would infer `*Foo`
	// instead of interface `Bar`).
	isIface := isClassInterface(t) || e.plan.unionOf(t) != nil || strings.HasPrefix(t, "interface{") || strings.Contains(t, "Like")
	if isIface {
		return v == initExpr.c && initExpr.t == t && !strings.HasPrefix(v, "&") && !strings.HasPrefix(v, "rt.WithLit(&")
	}
	if v == initExpr.c && initExpr.t == t {
		return true
	}
	// Known typed coercion wrappers whose Go return type is unambiguously t.
	switch t {
	case "string":
		return strings.HasPrefix(v, "rt.ToString(") || strings.HasPrefix(v, "\"")
	case "bool":
		return strings.HasPrefix(v, "rt.Truthy(") || v == "true" || v == "false"
	case "float64":
		return strings.HasPrefix(v, "rt.ToNumber(")
	}
	return strings.HasPrefix(v, "rt.As["+t+"](") ||
		strings.HasPrefix(v, "rt.AsStruct["+t+"](") ||
		strings.HasPrefix(v, "rt.OptFrom[") ||
		strings.HasPrefix(v, "rt.Some(") ||
		strings.HasPrefix(v, "rt.Some[")
}

func (e *Emitter) localFunction(n *ast.Node) {
	if n.Body() == nil {
		return
	}
	if n.Name() == nil {
		e.fail(n, "function without name or body")
	}
	savedErase := e.m.eraseTypeParams
	if len(n.TypeParameters()) > 0 {
		e.m.eraseTypeParams = true
		defer func() { e.m.eraseTypeParams = savedErase }()
	}
	sig := e.signature(n)
	name := e.localFuncName(n)
	if field, ok := e.lazyField[n]; ok {
		e.line("%s = func(%s)%s {", field, sig.params, retSuffix(sig.ret))
		e.emitFuncBody(n, n.Body(), sig)
		e.line("}")
		return
	}
	if !e.predeclared[n] {
		e.line("var %s func(%s)%s", name, strings.Join(sig.types, ", "), retSuffix(sig.ret))
	}
	e.line("%s = func(%s)%s {", name, sig.params, retSuffix(sig.ret))
	e.emitFuncBody(n, n.Body(), sig)
	e.line("}")
	if e.unused(n.Name()) {
		e.line("_ = %s", name)
	}
}

func (e *Emitter) ifStatement(n *ast.Node, prefix string) {
	e.ifStatementCond(n, prefix, e.condition(n.AsIfStatement().Expression))
}

// ifStatementCond writes an if statement whose condition is already
// translated to cond.
func (e *Emitter) ifStatementCond(n *ast.Node, prefix, cond string) {
	is := n.AsIfStatement()
	e.line("%sif %s {", prefix, cond)
	e.body(is.ThenStatement)
	switch other := is.ElseStatement; {
	case other == nil:
		e.line("}")
	case prefix == "" && stmtAlwaysExits(is.ThenStatement) && canFlattenElse(other):
		e.line("}")
		if ast.IsIfStatement(other) {
			e.ifStatement(other, "")
		} else if ast.IsBlock(other) {
			for _, s := range other.AsBlock().Statements.Nodes {
				e.statement(s)
			}
		} else {
			e.statement(other)
		}
	case ast.IsIfStatement(other):
		e.ifStatement(other, "} else ")
	default:
		e.line("} else {")
		e.body(other)
		e.line("}")
	}
}

func stmtAlwaysExits(n *ast.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind {
	case ast.KindReturnStatement, ast.KindThrowStatement, ast.KindBreakStatement, ast.KindContinueStatement:
		return true
	case ast.KindBlock:
		stmts := n.AsBlock().Statements.Nodes
		for i := len(stmts) - 1; i >= 0; i-- {
			if stmts[i].Kind == ast.KindEmptyStatement {
				continue
			}
			return stmtAlwaysExits(stmts[i])
		}
		return false
	case ast.KindIfStatement:
		is := n.AsIfStatement()
		return is.ElseStatement != nil && stmtAlwaysExits(is.ThenStatement) && stmtAlwaysExits(is.ElseStatement)
	}
	return false
}

func canFlattenElse(n *ast.Node) bool {
	if n == nil {
		return false
	}
	if ast.IsIfStatement(n) {
		return true
	}
	if ast.IsBlock(n) {
		for _, s := range n.AsBlock().Statements.Nodes {
			switch s.Kind {
			case ast.KindVariableStatement, ast.KindFunctionDeclaration, ast.KindClassDeclaration:
				return false
			}
		}
		return true
	}
	switch n.Kind {
	case ast.KindVariableStatement, ast.KindFunctionDeclaration, ast.KindClassDeclaration:
		return false
	}
	return true
}

func (e *Emitter) forStatement(n *ast.Node) {
	fs := n.AsForStatement()
	init := ""
	wrapped := false
	if fs.Initializer != nil {
		if ast.IsVariableDeclarationList(fs.Initializer) {
			if fs.Initializer.Flags&ast.NodeFlagsUsing != 0 {
				e.fail(fs.Initializer, "using declaration")
			}
			decls := fs.Initializer.AsVariableDeclarationList().Declarations.Nodes
			if len(decls) == 1 && ast.IsIdentifier(decls[0].Name()) && decls[0].Initializer() != nil {
				d := decls[0]
				t := e.declaredType(d)
				val := e.coerce(e.expr(d.Initializer()), t, d.Initializer())
				if (t == "float64" || t == "string" || t == "bool") && !canInferOptType(val, t) {
					init = GoName(d.Name().Text()) + " := " + t + "(" + val + ")"
				} else {
					init = GoName(d.Name().Text()) + " := " + val
				}
			} else {
				wrapped = true
				e.line("{")
				e.indent++
				for _, d := range decls {
					if ast.IsBindingPattern(d.Name()) && d.Initializer() != nil {
						e.destructure(d.Name(), e.expr(d.Initializer()), true)
						continue
					}
					name := GoName(d.Name().Text())
					t := e.declaredType(d)
					if d.Initializer() != nil {
						e.line("var %s %s = %s", name, t, e.coerce(e.expr(d.Initializer()), t, d.Initializer()))
					} else {
						e.line("var %s %s", name, t)
					}
				}
			}
		} else {
			init = e.simpleStatement(fs.Initializer)
		}
	}
	cond, post := "", ""
	if fs.Condition != nil {
		cond = e.condition(fs.Condition)
	}
	if fs.Incrementor != nil {
		post = e.simpleStatement(fs.Incrementor)
	}
	e.line("for %s; %s; %s {", init, cond, post)
	e.enterLoop(true)
	e.body(fs.Statement)
	e.leaveLoop(true)
	e.line("}")
	if wrapped {
		e.indent--
		e.line("}")
	}
}

// canRangeForOf reports whether a synchronous for-of loop over an *rt.Array[T]
// can use Go's `for _, x := range arr.Items` (which snapshots the slice header)
// instead of an index loop that observes concurrent pushes into the array.
func (e *Emitter) canRangeForOf(exprNode, body *ast.Node) bool {
	for ast.IsParenthesizedExpression(exprNode) {
		exprNode = exprNode.Expression()
	}
	switch {
	case ast.IsArrayLiteralExpression(exprNode):
		return true
	case ast.IsCallExpression(exprNode):
		callee := exprNode.AsCallExpression().Expression
		if ast.IsPropertyAccessExpression(callee) {
			recv := callee.Expression()
			m := callee.Name().Text()
			if ast.IsIdentifier(recv) {
				switch recv.Text() {
				case "Object":
					return m == "keys" || m == "values" || m == "entries"
				case "Array":
					return m == "from"
				}
			}
			rtRecv := e.m.goType(e.typeOf(recv))
			if rtRecv == "string" && (m == "split" || m == "matchAll") {
				return true
			}
			if hasPrefix(rtRecv, "*rt.Array[") {
				switch m {
				case "slice", "filter", "map", "flatMap", "concat", "splice":
					return true
				}
			}
			if (hasPrefix(rtRecv, "*rt.OrderedMap[") || hasPrefix(rtRecv, "*rt.OrderedSet[")) && (m == "keys" || m == "values" || m == "entries") {
				return true
			}
		}
		return false
	case ast.IsIdentifier(exprNode):
		sym := e.c.GetSymbolAtLocation(exprNode)
		if sym == nil || e.topLevel[sym] {
			return false
		}
		// Safe when the local/parameter array is never referenced in the loop
		// body and never captured by any nested closure in the enclosing function.
		if e.refersTo(body, sym) {
			return false
		}
		enclosing := enclosingFunction(exprNode)
		if enclosing == nil {
			return false
		}
		return !e.capturedInNestedFunc(enclosing, sym)
	}
	return false
}

func enclosingFunction(n *ast.Node) *ast.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if ast.IsFunctionLike(p) {
			return p
		}
	}
	return nil
}

func (e *Emitter) capturedInNestedFunc(fn *ast.Node, sym *ast.Symbol) bool {
	captured := false
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		if captured {
			return true
		}
		if n != fn && ast.IsFunctionLike(n) {
			if e.refersTo(n, sym) {
				captured = true
				return true
			}
			return false
		}
		n.ForEachChild(visit)
		return false
	}
	if b := fn.Body(); b != nil {
		b.ForEachChild(visit)
	}
	return captured
}

func (e *Emitter) forOfStatement(n *ast.Node) {
	fo := n.AsForInOrOfStatement()
	if !ast.IsVariableDeclarationList(fo.Initializer) || len(fo.Initializer.AsVariableDeclarationList().Declarations.Nodes) != 1 {
		e.fail(n, "for-of target")
	}
	if fo.Initializer.Flags&ast.NodeFlagsUsing != 0 {
		e.fail(fo.Initializer, "using declaration")
	}
	target := fo.Initializer.AsVariableDeclarationList().Declarations.Nodes[0].Name()
	iterable := e.typeOf(fo.Expression)
	src := e.expr(fo.Expression)
	if fo.AwaitModifier != nil {
		if hasPrefix(src.t, "*rt.AsyncGenerator[") {
			el := src.t[len("*rt.AsyncGenerator[") : len(src.t)-1]
			g, r := e.fresh("g"), e.fresh("r")
			e.line("%s := %s", g, src.c)
			e.line("defer rt.CloseOnThrow(&%s)", g)
			e.line("for {")
			e.line("\t%s := rt.Await(%s.Next())", r, g)
			e.line("\tif %s.Done {", r)
			e.line("\t\tbreak")
			e.line("\t}")
			if ast.IsIdentifier(target) {
				e.line("\t%s := %s.Value", GoName(target.Text()), r)
				if e.unused(target) {
					e.line("\t_ = %s", GoName(target.Text()))
				}
			} else {
				e.indent++
				e.destructure(target, expr{c: r + ".Value", t: el}, true)
				e.indent--
			}
			e.enterLoop(true)
			e.pushIter(g + ".CloseIfOpen()")
			e.body(fo.Statement)
			e.popIter()
			e.leaveLoop(true)
			e.line("}")
			e.line("%s.CloseIfOpen()", g)
			e.line("%s = nil", g)
			return
		}
		if hasPrefix(src.t, "*rt.Array[") {
			el := src.t[len("*rt.Array[") : len(src.t)-1]
			items, i := e.fresh("items"), e.fresh("i")
			e.line("for %s, %s := %s, 0; %s < len(%s.Dense()); %s++ {", items, i, src.c, i, items, i)
			valExpr := items + ".Items[" + i + "]"
			valType := el
			if hasPrefix(el, "*rt.Promise[") {
				valExpr = "rt.Await(" + valExpr + ")"
				valType = el[len("*rt.Promise[") : len(el)-1]
			}
			if ast.IsIdentifier(target) {
				e.line("\t%s := %s", GoName(target.Text()), valExpr)
				if e.unused(target) {
					e.line("\t_ = %s", GoName(target.Text()))
				}
			} else {
				e.indent++
				e.destructure(target, expr{c: valExpr, t: valType}, true)
				e.indent--
			}
			e.enterLoop(true)
			e.body(fo.Statement)
			e.leaveLoop(true)
			e.line("}")
			return
		}
		if src.t == "*node_readline.Interface" {
			g, r := e.fresh("g"), e.fresh("r")
			e.line("%s := %s.Lines()", g, src.c)
			e.line("defer rt.CloseOnThrow(&%s)", g)
			e.line("for {")
			e.line("\t%s := rt.Await(%s.Next())", r, g)
			e.line("\tif %s.Done {", r)
			e.line("\t\tbreak")
			e.line("\t}")
			if ast.IsIdentifier(target) {
				e.line("\t%s := %s.Value", GoName(target.Text()), r)
				if e.unused(target) {
					e.line("\t_ = %s", GoName(target.Text()))
				}
			} else {
				e.indent++
				e.destructure(target, expr{c: r + ".Value", t: "string"}, true)
				e.indent--
			}
			e.enterLoop(true)
			e.pushIter(g + ".CloseIfOpen()")
			e.body(fo.Statement)
			e.popIter()
			e.leaveLoop(true)
			e.line("}")
			e.line("%s.CloseIfOpen()", g)
			e.line("%s = nil", g)
			return
		}
		// Any other async iterable: a class with [Symbol.asyncIterator] or a
		// generator is iterated directly (as many microtask turns per item
		// as in JS); other values through rt.AsyncIterValues.
		g, r, ok := e.fresh("g"), e.fresh("r"), e.fresh("ok")
		e.line("%s := rt.AsyncIterOf(%s)", g, src.c)
		e.line("defer rt.CloseOnThrow(&%s)", g)
		e.line("for {")
		e.line("\t%s, %s := rt.IterNext(%s)", r, ok, g)
		e.line("\tif !%s {", ok)
		e.line("\t\tbreak")
		e.line("\t}")
		if ast.IsIdentifier(target) {
			t := e.m.goType(e.c.GetTypeAtLocation(target))
			if t == "" {
				t = Dyn
			}
			e.line("\tvar %s %s = %s", GoName(target.Text()), t, e.coerce(expr{c: r, t: Dyn}, t, target))
			if e.unused(target) {
				e.line("\t_ = %s", GoName(target.Text()))
			}
		} else {
			e.indent++
			e.destructure(target, expr{c: r, t: Dyn}, true)
			e.indent--
		}
		e.enterLoop(true)
		e.pushIter("rt.IterClose(" + g + ")")
		e.body(fo.Statement)
		e.popIter()
		e.leaveLoop(true)
		e.line("}")
		e.line("rt.IterClose(%s)", g)
		e.line("%s = nil", g)
		return
	}
	if hasPrefix(src.t, "*rt.Generator[") {
		el := src.t[len("*rt.Generator[") : len(src.t)-1]
		g, r := e.fresh("g"), e.fresh("r")
		e.line("%s := %s", g, src.c)
		e.line("defer rt.CloseOnThrow(&%s)", g)
		e.line("for {")
		e.line("\t%s := %s.Next()", r, g)
		e.line("\tif %s.Done {", r)
		e.line("\t\tbreak")
		e.line("\t}")
		if ast.IsIdentifier(target) {
			e.line("\t%s := %s.Value", GoName(target.Text()), r)
			if e.unused(target) {
				e.line("\t_ = %s", GoName(target.Text()))
			}
		} else {
			e.indent++
			e.destructure(target, expr{c: r + ".Value", t: el}, true)
			e.indent--
		}
		e.enterLoop(true)
		e.pushIter(g + ".Close()")
		e.body(fo.Statement)
		e.popIter()
		e.leaveLoop(true)
		e.line("}")
		e.line("%s.Close()", g)
		e.line("%s = nil", g)
		return
	}
	switch {
	case hasPrefix(src.t, "*rt.Array["):
		elem := src.t[len("*rt.Array[") : len(src.t)-1]
		if e.canRangeForOf(fo.Expression, fo.Statement) {
			if ast.IsIdentifier(target) {
				t := e.goTypeOf(target)
				name := GoName(target.Text())
				if e.unused(target) {
					e.line("for range %s.Dense() {", src.c)
				} else if t != "" && t != elem {
					v := e.fresh("v")
					e.line("for _, %s := range %s.Dense() {", v, src.c)
					e.line("\tvar %s %s = %s", name, t, e.coerce(expr{c: v, t: elem}, t, target))
				} else {
					e.line("for _, %s := range %s.Dense() {", name, src.c)
				}
			} else {
				v := e.fresh("v")
				e.line("for _, %s := range %s.Dense() {", v, src.c)
				e.indent++
				e.destructure(target, expr{c: v, t: elem}, true)
				e.indent--
			}
		} else {
			items, i := e.fresh("items"), e.fresh("i")
			e.line("for %s, %s := %s, 0; %s < len(%s.Dense()); %s++ {", items, i, src.c, i, items, i)
			if ast.IsIdentifier(target) {
				t := e.goTypeOf(target)
				if t != "" && t != elem {
					e.line("\tvar %s %s = %s", GoName(target.Text()), t, e.coerce(expr{c: items + ".Items[" + i + "]", t: elem}, t, target))
				} else {
					e.line("\t%s := %s.Items[%s]", GoName(target.Text()), items, i)
				}
				if e.unused(target) {
					e.line("\t_ = %s", GoName(target.Text()))
				}
			} else {
				e.indent++
				e.destructure(target, expr{c: items + ".Items[" + i + "]", t: elem}, true)
				e.indent--
			}
		}
	case src.t == "*rt.Segments":
		if ast.IsIdentifier(target) {
			if e.unused(target) {
				e.line("for range %s.Items {", src.c)
			} else {
				e.line("for _, %s := range %s.Items {", GoName(target.Text()), src.c)
			}
		} else {
			v := e.fresh("v")
			e.line("for _, %s := range %s.Items {", v, src.c)
			e.indent++
			e.destructure(target, expr{c: v, t: "*rt.SegmentData"}, true)
			e.indent--
		}
	case src.t == "*rt.Bytes":
		if !ast.IsIdentifier(target) {
			e.fail(target, "destructured for-of over Uint8Array")
		}
		b := e.fresh("b")
		e.line("for _, %s := range %s.Data {", b, src.c)
		e.line("\t%s := float64(%s)", GoName(target.Text()), b)
	case src.t != Dyn && isMapType(e, iterable):
		if !ast.IsArrayBindingPattern(target) || len(target.AsBindingPattern().Elements.Nodes) != 2 {
			e.fail(target, "for-of over Map")
		}
		var kv []string
		for _, el := range target.AsBindingPattern().Elements.Nodes {
			if ast.IsBindingElement(el) && el.Name() != nil && ast.IsIdentifier(el.Name()) {
				kv = append(kv, GoName(el.Name().Text()))
			} else {
				kv = append(kv, "_")
			}
		}
		e.line("for %s, %s := range %s.All() {", kv[0], kv[1], src.c)
		for _, k := range kv {
			if k != "_" {
				e.line("\t_ = %s", k)
			}
		}
	case src.t != Dyn && e.m.setElement(iterable) != nil:
		if !ast.IsIdentifier(target) {
			e.fail(target, "destructured for-of over Set")
		}
		e.line("for %s := range %s.All() {", GoName(target.Text()), src.c)
	case hasPrefix(src.t, "*rt.Iter["):
		el := src.t[len("*rt.Iter[") : len(src.t)-1]
		if ast.IsIdentifier(target) {
			e.line("for _, %s := range %s.Values() {", GoName(target.Text()), src.c)
		} else {
			v := e.fresh("it")
			e.line("for _, %s := range %s.Values() {", v, src.c)
			e.indent++
			e.destructure(target, expr{c: v, t: el}, true)
			e.indent--
		}
	default:
		if e.m.isString(iterable) && src.t == "string" {
			if !ast.IsIdentifier(target) {
				e.fail(target, "destructured for-of over string")
			}
			r := e.fresh("r")
			e.line("for _, %s := range %s {", r, src.c)
			e.line("\t%s := string(%s)", GoName(target.Text()), r)
		} else {
			elemT := e.goTypeOf(target)
			if elemT == "" {
				elemT = Dyn
			}
			if ast.IsIdentifier(target) && e.unused(target) {
				e.line("for range rt.IterValues(%s) {", src.c)
			} else if ast.IsIdentifier(target) && elemT == Dyn {
				e.line("for _, %s := range rt.IterValues(%s) {", GoName(target.Text()), src.c)
			} else {
				v := e.fresh("it")
				e.line("for _, %s := range rt.IterValues(%s) {", v, src.c)
				if ast.IsIdentifier(target) {
					val := e.coerce(expr{c: v, t: Dyn}, elemT, target)
					if e.canShortVarDecl(elemT, expr{c: val, t: elemT}, val) {
						e.line("\t%s := %s", GoName(target.Text()), val)
					} else {
						e.line("\tvar %s %s = %s", GoName(target.Text()), elemT, val)
					}
				} else {
					e.indent++
					e.destructure(target, expr{c: e.coerce(expr{c: v, t: Dyn}, elemT, target), t: elemT}, true)
					e.indent--
				}
			}
		}
	}
	e.enterLoop(true)
	e.body(fo.Statement)
	e.leaveLoop(true)
	e.line("}")
}

func isMapType(e *Emitter, t *checker.Type) bool {
	k, _ := e.m.mapTypes(t)
	return k != nil
}

func (e *Emitter) enterLoop(isLoop bool) {
	if len(e.tryStack) == 0 {
		return
	}
	top := e.tryStack[len(e.tryStack)-1]
	top.breakDepth++
	if isLoop {
		top.continueDepth++
	}
}

func (e *Emitter) leaveLoop(isLoop bool) {
	if len(e.tryStack) == 0 {
		return
	}
	top := e.tryStack[len(e.tryStack)-1]
	top.breakDepth--
	if isLoop {
		top.continueDepth--
	}
}

func (e *Emitter) emitReturn(n *ast.Node) {
	ret := ""
	if len(e.returnType) > 0 {
		ret = e.returnType[len(e.returnType)-1]
	}
	x := n.Expression()
	switch {
	case x == nil:
		// `return;` in a function whose Go result is a value: undefined.
		if ret != "" {
			e.emitReturnValue(zeroOf(ret))
		} else {
			e.emitReturnValue("")
		}
	case ret == "" && inAsyncFunction(n):
		e.line("%s", e.asyncVoidResult(x))
		e.emitReturnValue("")
	case ret == "":
		if !e.lowerAssignment(x) {
			e.line("%s", e.simpleStatement(x))
		}
		e.emitReturnValue("")
	default:
		e.emitReturnNode(x, n, ret)
	}
}

func (e *Emitter) emitReturnNode(x, n *ast.Node, ret string) {
	x = ast.SkipParentheses(x)
	switch {
	case ast.IsConditionalExpression(x):
		// return cond ? a : b as flat `if cond { return a }; return b`
		// (or one-line `return rt.If(...)` for simple literal/ident branches).
		ce0 := x.AsConditionalExpression()
		if isSimpleBranchAST(ce0.WhenTrue) && isSimpleBranchAST(ce0.WhenFalse) {
			e.emitReturnFinal(e.returnValue(x, n, ret), x, ret)
			return
		}
		for ast.IsConditionalExpression(x) {
			ce := x.AsConditionalExpression()
			e.line("if %s {", e.condition(ce.Condition))
			e.indent++
			e.emitReturnNode(ce.WhenTrue, n, ret)
			e.indent--
			e.line("}")
			x = ast.SkipParentheses(ce.WhenFalse)
		}
		e.emitReturnNode(x, n, ret)
	case isLogicalExpr(x):
		v, lp := e.lowered(x)
		if lp == nil {
			e.emitReturnFinal(e.returnExpr(v, x, n, ret), x, ret)
			return
		}
		for _, arm := range lp.arms {
			k := e.returnExpr(expr{c: arm.keep, t: lp.t}, x, n, ret)
			e.ifHeads(arm.heads, func() { e.emitReturnValue(k) })
		}
		if e.hoist == nil && !lp.zeroRight && !lp.rightIsZero && lp.rightNode != nil && e.lowersToIf(lp.rightNode) {
			e.emitReturnNode(lp.rightNode, n, ret)
			return
		}
		e.emitReturnFinal(e.returnExpr(expr{c: lp.right, t: lp.t}, x, n, ret), x, ret)
	case ast.IsBinaryExpression(x) && ast.IsAssignmentOperator(x.AsBinaryExpression().OperatorToken.Kind):
		be := x.AsBinaryExpression()
		if !ast.IsArrayLiteralExpression(be.Left) && !ast.IsObjectLiteralExpression(be.Left) {
			if !e.lowerAssignment(x) {
				e.line("%s", e.assignment(x))
			}
			e.emitReturnValue(e.returnExpr(e.expr(be.Left), x, n, ret))
			return
		}
		e.emitReturnFinal(e.returnValue(x, n, ret), x, ret)
	default:
		e.emitReturnFinal(e.returnValue(x, n, ret), x, ret)
	}
}

func (e *Emitter) emitReturnFinal(val string, x *ast.Node, ret string) {
	if len(e.tryStack) == 0 && len(e.closingIters()) == 0 && ret != "" && canUnwrapReturnIIFE(x) {
		if body, ok := unwrapZeroParamIIFE(val, ret); ok {
			e.line("%s", body)
			return
		}
	}
	e.emitReturnValue(val)
}

func canUnwrapReturnIIFE(x *ast.Node) bool {
	inner := skipAssertions(x)
	return ast.IsObjectLiteralExpression(inner) ||
		ast.IsArrayLiteralExpression(inner) ||
		ast.IsNewExpression(inner) ||
		ast.IsBinaryExpression(inner) ||
		ast.IsConditionalExpression(inner) ||
		ast.IsOptionalChain(inner)
}

func unwrapZeroParamIIFE(s, ret string) (string, bool) {
	prefix := "func() " + ret + " {"
	if !strings.HasPrefix(s, prefix) || !strings.HasSuffix(s, "}()") {
		return "", false
	}
	open := len(prefix) - 1
	closePos := matchingGoBrace(s, open)
	if closePos != len(s)-3 {
		return "", false
	}
	body := strings.TrimSpace(s[open+1 : closePos])
	if body == "" || strings.Contains(body, "defer ") {
		return "", false
	}
	return body, true
}

func matchingGoBrace(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '"', '\'':
			q := s[i]
			for i++; i < len(s); i++ {
				if s[i] == '\\' {
					i++
				} else if s[i] == q {
					break
				}
			}
		case '`':
			for i++; i < len(s) && s[i] != '`'; i++ {
			}
		case '/':
			if i+1 < len(s) && s[i+1] == '/' {
				for i += 2; i < len(s) && s[i] != '\n'; i++ {
				}
			} else if i+1 < len(s) && s[i+1] == '*' {
				for i += 2; i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/'); i++ {
				}
				i++
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func isGoCallStmt(s string) bool {
	if s == "" || strings.HasPrefix(s, "func() ") || strings.HasPrefix(s, "(") || !strings.HasSuffix(s, ")") {
		return false
	}
	for _, conv := range []string{"rt.Value(", "float64(", "string(", "bool(", "int(", "int32(", "uint32("} {
		if strings.HasPrefix(s, conv) {
			return false
		}
	}
	// Find the '(' matching the final ')' while ignoring string literals.
	// Track top-level parentheses from left to right.
	depth := 0
	lastOpen := -1
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"', '\'':
			q := s[i]
			for i++; i < len(s); i++ {
				if s[i] == '\\' {
					i++
				} else if s[i] == q {
					break
				}
			}
		case '`':
			for i++; i < len(s) && s[i] != '`'; i++ {
			}
		case '/':
			if i+1 < len(s) && s[i+1] == '/' {
				for i += 2; i < len(s) && s[i] != '\n'; i++ {
				}
			} else if i+1 < len(s) && s[i+1] == '*' {
				for i += 2; i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/'); i++ {
				}
				i++
			}
		case '(':
			if depth == 0 {
				lastOpen = i
			}
			depth++
		case ')':
			depth--
		}
	}
	if depth != 0 || lastOpen <= 0 {
		return false
	}
	prev := s[lastOpen-1]
	return prev == '_' || prev == ')' || prev == ']' || (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9')
}

// returnValue is the Go value return x gives in a function whose result is
// ret (writing a void call it returns as a statement first).
func (e *Emitter) returnValue(x, n *ast.Node, ret string) string {
	return e.returnExpr(e.expr(x), x, n, ret)
}

// returnExpr is returnValue for x already translated to v.
func (e *Emitter) returnExpr(v expr, x, n *ast.Node, ret string) string {
	if v.t == "" {
		// A void call returned as a value (e.g. `return process.exit()`).
		e.line("%s", v.c)
		return zeroOf(ret)
	}
	if v.t == Dyn && inAsyncFunction(n) && e.mayBePromise(x) {
		// An async function's return adopts a promise it is given.
		v = expr{c: "rt.AdoptValue(" + v.c + ")", t: Dyn}
	}
	return e.coerce(adoptPromise(v, ret), ret, x)
}

// openIter is the iterator of an enclosing for-of loop: close is the Go
// statement that closes it; tryDepth is the try nesting it was opened at.
type openIter struct {
	close    string
	tryDepth int
}

func (e *Emitter) pushIter(close string) {
	e.openIters = append(e.openIters, openIter{close, len(e.tryStack)})
}

func (e *Emitter) popIter() { e.openIters = e.openIters[:len(e.openIters)-1] }

// closingIters are the statements a return here runs after evaluating its
// value: closing the iterators of the for-of loops it leaves inside the
// innermost try (those outside it close when the try passes the return on).
func (e *Emitter) closingIters() []string {
	var out []string
	for i := len(e.openIters) - 1; i >= 0 && e.openIters[i].tryDepth == len(e.tryStack); i-- {
		out = append(out, e.openIters[i].close)
	}
	return out
}

func (e *Emitter) emitReturnValue(val string) {
	if closes := e.closingIters(); len(closes) > 0 {
		if len(e.tryStack) == 0 && val != "" && !isGoIdent(val) {
			tmp := e.fresh("rv")
			e.line("%s := %s", tmp, val)
			val = tmp
		} else if len(e.tryStack) > 0 {
			if ctx := e.tryStack[len(e.tryStack)-1]; val != "" && ctx.retVar != "" {
				e.line("%s = %s", ctx.retVar, val)
				val = ""
			}
		}
		for _, c := range closes {
			e.line("%s", c)
		}
	}
	if len(e.tryStack) > 0 {
		ctx := e.tryStack[len(e.tryStack)-1]
		if val != "" && ctx.retVar != "" {
			e.line("%s = %s", ctx.retVar, val)
		}
		e.line("%s = 1", ctx.jumpVar)
		if ctx.inFinally {
			e.line("return true")
		} else {
			e.line("return")
		}
		return
	}
	if val != "" {
		e.line("return %s", val)
	} else {
		e.line("return")
	}
}

func (e *Emitter) emitBreak() {
	if len(e.tryStack) > 0 {
		ctx := e.tryStack[len(e.tryStack)-1]
		if ctx.breakDepth == 0 {
			e.line("%s = 2", ctx.jumpVar)
			if ctx.inFinally {
				e.line("return true")
			} else {
				e.line("return")
			}
			return
		}
	}
	e.line("break")
}

func (e *Emitter) emitContinue() {
	if len(e.tryStack) > 0 {
		ctx := e.tryStack[len(e.tryStack)-1]
		if ctx.continueDepth == 0 {
			e.line("%s = 3", ctx.jumpVar)
			if ctx.inFinally {
				e.line("return true")
			} else {
				e.line("return")
			}
			return
		}
	}
	e.line("continue")
}

func (e *Emitter) tryStatement(n *ast.Node) {
	ts := n.AsTryStatement()
	hasRet, hasBreak, hasCont := tryJumps(ts)
	if !hasRet && !hasBreak && !hasCont {
		e.line("rt.Try(func() {")
		e.block(ts.TryBlock)
		if ts.CatchClause != nil {
			cc := ts.CatchClause.AsCatchClause()
			name := "_"
			if cc.VariableDeclaration != nil && ast.IsIdentifier(cc.VariableDeclaration.Name()) {
				name = GoName(cc.VariableDeclaration.Name().Text())
			}
			e.line("}, func(%s rt.Value) {", name)
			e.block(cc.Block)
		} else {
			e.line("}, nil, func() {")
		}
		switch {
		case ts.FinallyBlock != nil:
			if ts.CatchClause != nil {
				e.line("}, func() {")
			}
			e.block(ts.FinallyBlock)
			e.line("})")
		default:
			e.line("}, nil)")
		}
		return
	}

	retType := ""
	if len(e.returnType) > 0 {
		retType = e.returnType[len(e.returnType)-1]
	}
	ctx := &tryCtx{
		jumpVar: e.fresh("jump"),
		retType: retType,
	}
	e.line("var %s int", ctx.jumpVar)
	if hasRet && retType != "" {
		ctx.retVar = e.fresh("ret")
		e.line("var %s %s", ctx.retVar, retType)
	}
	e.tryStack = append(e.tryStack, ctx)

	fn := "rt.Try"
	if ts.FinallyBlock != nil {
		fn = "rt.TryJump"
	}
	e.line("%s(func() {", fn)
	e.block(ts.TryBlock)
	if ts.CatchClause != nil {
		cc := ts.CatchClause.AsCatchClause()
		name := "_"
		if cc.VariableDeclaration != nil && ast.IsIdentifier(cc.VariableDeclaration.Name()) {
			name = GoName(cc.VariableDeclaration.Name().Text())
		}
		e.line("}, func(%s rt.Value) {", name)
		e.block(cc.Block)
	} else {
		e.line("}, nil")
	}
	if ts.FinallyBlock != nil {
		if ts.CatchClause != nil {
			e.line("}, func() bool {")
		} else {
			// replace trailing `}, nil` with `}, nil, func() bool {`
			e.lines[len(e.lines)-1] += ", func() bool {"
		}
		ctx.inFinally = true
		e.block(ts.FinallyBlock)
		e.indent++
		e.line("return false")
		e.indent--
		ctx.inFinally = false
		e.line("})")
	} else {
		e.line("}, nil)")
	}

	e.tryStack = e.tryStack[:len(e.tryStack)-1]

	first := true
	branch := func(code int, emit func()) {
		if first {
			e.line("if %s == %d {", ctx.jumpVar, code)
			first = false
		} else {
			e.line("} else if %s == %d {", ctx.jumpVar, code)
		}
		e.indent++
		emit()
		e.indent--
	}
	if hasRet {
		branch(1, func() { e.emitReturnValue(ctx.retVar) })
	}
	if hasBreak {
		branch(2, func() { e.emitBreak() })
	}
	if hasCont {
		branch(3, func() { e.emitContinue() })
	}
	if !first {
		e.line("}")
	}
}

func (e *Emitter) switchStatement(n *ast.Node) {
	ss := n.AsSwitchStatement()
	subject := e.expr(ss.Expression)
	// Go cannot switch on a function (or type parameter) value: compare by
	// identity (===) in a tagless switch.
	tagless := hasPrefix(subject.t, "func(") || e.m.inScopeTP[subject.t]
	sv := ""
	if tagless {
		sv = e.fresh("sw")
		e.line("switch %s := %s; {", sv, subject.c)
	} else {
		e.line("switch %s {", subject.c)
	}
	e.enterLoop(false)
	var pending []string
	clauses := ss.CaseBlock.AsCaseBlock().Clauses.Nodes
	for ci, clause := range clauses {
		isDefault := clause.Kind == ast.KindDefaultClause
		cl := clause.AsCaseOrDefaultClause()
		if !isDefault {
			c := e.coerce(e.expr(cl.Expression), subject.t, cl.Expression)
			if tagless {
				c = "rt.StrictEquals(" + sv + ", " + c + ")"
			}
			pending = append(pending, c)
		}
		stmts := cl.Statements.Nodes
		if len(stmts) == 0 {
			if isDefault {
				e.fail(clause, "default clause falling through")
			}
			continue
		}
		last := stmts[len(stmts)-1]
		ends := stmtEndsCase(last)
		if last.Kind == ast.KindBreakStatement && last.AsBreakStatement().Label == nil {
			stmts = stmts[:len(stmts)-1]
		}
		switch {
		case isDefault && len(pending) > 0:
			// case a: default: ... — the cases fall through into default.
			e.line("case %s:", strings.Join(pending, ", "))
			e.line("\tfallthrough")
			e.line("default:")
		case isDefault:
			e.line("default:")
		default:
			e.line("case %s:", strings.Join(pending, ", "))
		}
		pending = nil
		e.indent++
		for _, s := range stmts {
			if s.Kind == ast.KindBreakStatement && s.AsBreakStatement().Label == nil {
				e.fail(s, "break inside case")
			}
			e.statement(s)
		}
		if !ends && ci+1 < len(clauses) {
			e.line("fallthrough")
		}
		e.indent--
	}
	e.leaveLoop(false)
	e.line("}")
}

func stmtEndsCase(n *ast.Node) bool {
	switch n.Kind {
	case ast.KindBreakStatement, ast.KindReturnStatement, ast.KindThrowStatement, ast.KindContinueStatement:
		return true
	case ast.KindBlock:
		stmts := n.Statements()
		return len(stmts) > 0 && stmtEndsCase(stmts[len(stmts)-1])
	}
	return false
}

// simpleStatement translates an expression used as a statement: assignments
// and updates become Go statements, anything else is evaluated for effect.
func (e *Emitter) simpleStatement(x *ast.Node) string {
	if ast.IsParenthesizedExpression(x) {
		return e.simpleStatement(x.Expression())
	}
	if ast.IsIdentifier(x) {
		return "_ = " + e.expr(x).c
	}
	if x.Kind == ast.KindVoidExpression {
		inner := e.expr(x.Expression())
		if inner.t == "" {
			return inner.c
		}
		return "_ = " + inner.c
	}
	if ast.IsBinaryExpression(x) && ast.IsAssignmentOperator(x.AsBinaryExpression().OperatorToken.Kind) {
		return e.assignment(x)
	}
	if ast.IsPrefixUnaryExpression(x) || ast.IsPostfixUnaryExpression(x) {
		var op ast.Kind
		var operand *ast.Node
		if ast.IsPrefixUnaryExpression(x) {
			op, operand = x.AsPrefixUnaryExpression().Operator, x.AsPrefixUnaryExpression().Operand
		} else {
			op, operand = x.AsPostfixUnaryExpression().Operator, x.AsPostfixUnaryExpression().Operand
		}
		if op == ast.KindPlusPlusToken || op == ast.KindMinusMinusToken {
			delta := "+"
			if op == ast.KindMinusMinusToken {
				delta = "-"
			}
			stmt := e.store(operand, func(cur string) string {
				t := e.lvalueType(operand)
				if e.storeT != "" {
					t = e.storeT
				}
				switch {
				case t == "*rt.BigInt":
					m := map[string]string{"+": "Add", "-": "Sub"}[delta]
					return cur + "." + m + "(rt.NewBigInt(\"1\"))"
				case t == "float64":
					return cur + " " + delta + " 1"
				}
				// undefined++ is NaN; a dynamic or optional number goes through rt.
				res := "rt.ToNumber(" + e.coerce(expr{c: cur, t: t}, Dyn, operand) + ") " + delta + " 1"
				return e.coerce(expr{c: res, t: "float64"}, t, operand)
			})
			if lhs, rhs, ok := strings.Cut(stmt, " = "); ok && !strings.ContainsAny(lhs, " ;()") && rhs == lhs+" "+delta+" 1" {
				if delta == "+" {
					return lhs + "++"
				}
				return lhs + "--"
			}
			return stmt
		}
	}
	if x.Kind == ast.KindDeleteExpression {
		return e.deleteExpr(x).c
	}
	if x.Kind == ast.KindVoidExpression {
		return e.simpleStatement(x.Expression())
	}
	v := e.expr(x)
	if v.t == "" {
		return v.c
	}
	if (ast.IsCallExpression(x) || ast.IsNewExpression(x) || x.Kind == ast.KindAwaitExpression) && !strings.HasPrefix(v.c, "func() ") && strings.HasSuffix(v.c, ")") {
		return v.c
	}
	return "_ = " + v.c
}

func (e *Emitter) assignment(x *ast.Node) string {
	be := x.AsBinaryExpression()
	kind := be.OperatorToken.Kind
	touch, skippedUndef := e.assignmentTouch(x, be)
	savedTouched := e.touchedAssignment
	e.touchedAssignment = touch != "" || skippedUndef || e.skipKeyTouch
	stmt := e.assignmentStore(x, be, kind)
	e.touchedAssignment = savedTouched
	if touch != "" {
		return touch + stmt
	}
	return stmt
}

func (e *Emitter) isUndefinedLiteral(n *ast.Node) bool {
	if !isUndefinedExpr(n) {
		return false
	}
	for ast.IsParenthesizedExpression(n) || ast.IsAsExpression(n) ||
		n.Kind == ast.KindNonNullExpression || n.Kind == ast.KindTypeAssertionExpression {
		n = n.Expression()
	}
	sym := e.valueSymbolAt(n)
	return sym == nil || e.m.isLib(sym)
}

func (e *Emitter) assignmentTouch(x *ast.Node, be *ast.BinaryExpression) (string, bool) {
	if e.skipKeyTouch {
		return "", false
	}
	if !ast.IsPropertyAccessExpression(be.Left) {
		return "", false
	}
	obj := be.Left.Expression()
	st := e.plan.structOf(e.goTypeOf(obj))
	if st == nil {
		return "", false
	}
	name := be.Left.Name().Text()
	ctorThis := obj.Kind == ast.KindThisKeyword && inPlainFunction(x)
	if ctorThis {
		// A constructor function's this.x = ...: the order every
		// object it builds gets its properties in.
		st.noteCtorAssign(name)
	}
	st.noteAssign(name)
	// Adding an optional property puts it after those the object
	// has (rt/keys.go). The object is read twice, so only a plain
	// reference. A constructor function's this records required
	// properties too: new builds it from no properties.
	if f, ok := st.fieldMap[name]; ok && (f.optional || ctorThis) && isPlainRef(obj) {
		if be.OperatorToken.Kind == ast.KindEqualsToken && f.optional && !f.keepsUndefined && !ctorThis && e.isUndefinedLiteral(be.Right) {
			// Writing undefined to a non-keepsUndefined optional field leaves
			// it absent in Go (nil pointer / !Opt.Ok), so KeyTouch is a no-op.
			return "", true
		}
		if ox := e.expr(obj); ox.t == "*"+st.name {
			if st.src == nil && !strings.Contains(st.name, ".") {
				if st.keyTouchConst == nil {
					st.keyTouchConst = map[string]string{}
				}
				cName, ok := st.keyTouchConst[name]
				if !ok {
					cName = "xk_" + localIdent(st.name) + "_" + f.goName
					st.keyTouchConst[name] = cName
				}
				if !strings.ContainsAny(ox.c, "()") {
					st.needReqConst = true
					call := "rt.KeyTouchHi(&" + ox.c + ".X_keys, &" + ox.c + ".X_hi, " + ox.c + ".X_rest, " + ox.c + ", " + cName + ", xreq_" + localIdent(st.name) + ")"
					if !ctorThis {
						// An already-present optional field never changes JS key order;
						// guard inline so re-assignments skip KeyTouchHi completely.
						switch {
						case strings.HasPrefix(f.typ, "rt.Opt["):
							return "if !" + ox.c + "." + f.goName + ".Ok { " + call + " }; ", false
						case strings.HasPrefix(f.typ, "*") || strings.HasPrefix(f.typ, "func(") || f.typ == Dyn:
							return "if " + ox.c + "." + f.goName + " == nil { " + call + " }; ", false
						}
					}
					return call + "; ", false
				}
				return "rt.KeyTouchAt(" + ox.c + ", " + cName + "); ", false
			}
			return "rt.KeyTouch(" + ox.c + ", " + strconv.Quote(name) + "); ", false
		}
	}
	return "", false
}

// isPlainRef reports whether n is a name, this, or a property chain on one.
func isPlainRef(n *ast.Node) bool {
	for {
		switch {
		case ast.IsIdentifier(n), n.Kind == ast.KindThisKeyword:
			return true
		case ast.IsPropertyAccessExpression(n) && n.AsPropertyAccessExpression().QuestionDotToken == nil:
			n = n.Expression()
		case ast.IsParenthesizedExpression(n):
			n = n.Expression()
		default:
			return false
		}
	}
}

func (e *Emitter) assignmentStore(x *ast.Node, be *ast.BinaryExpression, kind ast.Kind) string {
	if kind == ast.KindEqualsToken {
		if ast.IsArrayLiteralExpression(be.Left) {
			return e.arrayDestructAssign(be.Left, be.Right)
		}
		if ast.IsObjectLiteralExpression(be.Left) {
			return e.objectDestructAssign(be.Left, be.Right)
		}
		if cls, _ := e.hookedMethodAt(be.Left); cls != nil {
			// A class method replaced on an instance (hooks.go): the
			// replacement is the instance's.
			pa := be.Left.AsPropertyAccessExpression()
			rhs := e.coerce(e.expr(be.Right), Dyn, be.Right)
			if inner, ok := unwrapBoxNum(rhs); ok {
				return "rt.SetPropNum(" + e.coerce(e.expr(pa.Expression), Dyn, pa.Expression) + ", " + strconv.Quote(pa.Name().Text()) + ", " + inner + ")"
			}
			return "rt.SetProp(" + e.coerce(e.expr(pa.Expression), Dyn, pa.Expression) + ", " + strconv.Quote(pa.Name().Text()) + ", " + rhs + ")"
		}
		target := e.lvalueType(be.Left)
		return e.store(be.Left, func(string) string {
			t := target
			if e.storeT != "" {
				t = e.storeT
			}
			return e.coerce(e.expr(be.Right), t, be.Right)
		})
	}
	if kind == ast.KindQuestionQuestionEqualsToken || kind == ast.KindBarBarEqualsToken || kind == ast.KindAmpersandAmpersandEqualsToken {
		target := e.lvalueType(be.Left)
		return e.store(be.Left, func(cur string) string {
			target := target
			if e.storeT != "" {
				target = e.storeT
			}
			v := e.fresh("v")
			test := e.logicalAssignTest(kind, target, v, be.Left)
			rhs := e.coerce(e.expr(be.Right), target, be.Right)
			return "func() " + target + " { " + v + " := " + cur + "; if " + test + " { return " + rhs + " }; return " + v + " }()"
		})
	}
	op := compoundOperator(kind)
	if op == "" {
		e.fail(x, "compound assignment "+kind.String())
	}
	stmt := e.store(be.Left, func(cur string) string {
		right := e.expr(be.Right)
		if r := ast.SkipParentheses(be.Right); ast.IsBinaryExpression(r) || ast.IsConditionalExpression(r) {
			// x *= a - b is x = x * (a - b).
			right.c = "(" + right.c + ")"
		}
		lvT := e.lvalueType(be.Left)
		if e.storeT != "" {
			lvT = e.storeT
		}
		curX := expr{c: cur, t: lvT}
		if _, ok := isOptType(lvT); ok {
			// An optional value is undefined or its value: operate on it as
			// a dynamic value (undefined + "x" is "undefinedx").
			curX = expr{c: cur + ".OptValue()", t: Dyn}
		}
		res := e.binaryCode(op, curX, right, be.Left, be.Right, x)
		return e.coerce(expr{c: res, t: binaryResultType(op, curX, right)}, lvT, x)
	})
	if op == "+" || op == "-" || op == "*" || op == "/" {
		if lhs, rhs, ok := strings.Cut(stmt, " = "); ok && isPlainGoLValue(lhs) {
			if rest, ok := strings.CutPrefix(rhs, lhs+" "+op+" "); ok {
				return lhs + " " + op + "= " + rest
			}
		}
	}
	return stmt
}

func (e *Emitter) lvalueType(target *ast.Node) string {
	if ast.IsElementAccessExpression(target) {
		if el := e.m.arrayElement(e.typeOf(target.Expression())); el != nil {
			return e.m.goType(el)
		}
	}
	if t := e.goTypeOf(target); t != "" {
		return t
	}
	return Dyn
}

// withStoreT runs value with e.storeT set to t: the Go type of the current
// value expression store hands it, when that differs from the target's
// checker type (a dynamic property read is rt.Value).
func (e *Emitter) withStoreT(t string, value func(string) string) func(string) string {
	return func(cur string) string {
		saved := e.storeT
		e.storeT = t
		defer func() { e.storeT = saved }()
		return value(cur)
	}
}

// store writes value(current) into target.
func (e *Emitter) store(target *ast.Node, value func(current string) string) string {
	for ast.IsParenthesizedExpression(target) || ast.IsNonNullExpression(target) || ast.IsAsExpression(target) {
		target = target.Expression()
	}
	switch {
	case ast.IsIdentifier(target):
		name := GoName(target.Text())
		if d := e.plan.declarationOf(e.c.GetSymbolAtLocation(target)); d != nil {
			// A module variable renamed to stay unique in its Go package, or a
			// local variable packed into a block's fnsN struct.
			if top := e.plan.nameOf(d); top != "" {
				name = top
			} else if lf := e.lazyField[d]; lf != "" {
				name = lf
			} else if r := e.plan.localRenames[d]; r != "" && !ast.IsFunctionDeclaration(d) {
				name = r
			}
		}
		// The variable keeps its declared Go type whatever narrowing says.
		return name + " = " + e.withStoreT(e.expr(target).t, value)(name)
	case ast.IsPropertyAccessExpression(target):
		// NS.x = v on a flattened namespace's variable.
		if x, ok := e.namespaceMember(target); ok {
			return x.c + " = " + e.withStoreT(x.t, value)(x.c)
		}
		if ast.IsIdentifier(target.Expression()) {
			if s := e.c.GetSymbolAtLocation(target.Expression()); s != nil && s.Flags&ast.SymbolFlagsClass != 0 && !e.isLib(s) {
				if cls := e.plan.className(s); cls != "" {
					memberName := e.plan.memberGoName(target.Name().Text())
					if ast.IsPrivateIdentifier(target.Name()) {
						memberName = privateGoName(target.Name().Text())
					}
					f := cls + "_" + memberName
					return f + " = " + value(f)
				}
			}
		}
		obj := e.expr(target.Expression())
		prop := target.Name().Text()
		// (x as T).p = v on a dynamic x: written to x itself, not to the
		// struct copy the assertion would make.
		if inner := skipAssertions(target.Expression()); inner != target.Expression() {
			if in := e.expr(inner); in.t == Dyn {
				return e.storeSetProp(in.c, prop, value)
			}
		}
		if st := e.plan.structOf(obj.t); st != nil {
			if f, ok := st.fieldMap[prop]; ok {
				bumpHi := !e.touchedAssignment && f.optional
				e.touchedAssignment = false
				hiPrefix := func(o string) string {
					if bumpHi {
						return o + ".X_hi = 0xffff; "
					}
					return ""
				}
				if f.keepsUndefined {
					return e.storePropOnce(obj.c, func(o string) (string, string) {
						ref := o + "." + f.goName
						return hiPrefix(o) + ref + " = rt.OrUndefined(", ref
					}, ")", e.withStoreT(f.typ, value))
				}
				return e.storePropOnce(obj.c, func(o string) (string, string) {
					ref := o + "." + f.goName
					return hiPrefix(o) + ref + " = ", ref
				}, "", e.withStoreT(f.typ, value))
			}
			// A member the struct does not declare (one a sub-interface of
			// its family adds): held dynamically.
			return e.storeSetProp(obj.c, prop, value)
		}
		if obj.t == "*node_url.URL" {
			// A URL property setter updates href and the other parts.
			return e.storePropOnce(obj.c, func(o string) (string, string) {
				return o + ".Set(" + strconv.Quote(prop) + ", ", o + "." + GoExportName(prop)
			}, ")", e.withStoreT("string", value))
		}
		if spec := e.plan.isBoundType(obj.t); spec != nil && spec.dynMember[prop] {
			return e.storeSetProp(obj.c, prop, value)
		}
		if e.plan.isBoundType(obj.t) != nil && !isWorkspaceType(obj.t) {
			return e.storePropOnce(obj.c, func(o string) (string, string) {
				ref := o + "." + GoExportName(prop)
				return ref + " = ", ref
			}, "", value)
		}
		if isClassPointer(obj.t) || isClassInterface(obj.t) {
			goProp := e.memberPropGoName(target.Name())
			s := e.c.GetSymbolAtLocation(target.Name())
			if s != nil && s.Flags&ast.SymbolFlagsSetAccessor != 0 {
				recv := obj.c
				if target.Expression().Kind == ast.KindThisKeyword {
					recv = e.virtualThis(target.Name())
				}
				setName, getName := "Set_"+prop, "Get_"+prop
				if ast.IsPrivateIdentifier(target.Name()) {
					priv := privateGoName(target.Name().Text())
					setName, getName = "Set_"+priv, "Get_"+priv
				}
				return e.storePropOnce(recv, func(o string) (string, string) {
					return o + "." + setName + "(", o + "." + getName + "()"
				}, ")", value)
			}
			asSuffix := ""
			if isClassInterface(obj.t) {
				asSuffix = e.asMethod(e.declaringClass(s))
			}
			fieldT := ""
			if s != nil && s.ValueDeclaration != nil && (ast.IsPropertyDeclaration(s.ValueDeclaration) || ast.IsParameterDeclaration(s.ValueDeclaration)) {
				fieldT = e.m.goType(e.c.GetTypeAtLocation(s.ValueDeclaration.Name()))
			}
			valFn := value
			if fieldT != "" {
				valFn = e.withStoreT(fieldT, value)
			}
			return e.storePropOnce(obj.c, func(o string) (string, string) {
				ref := o + asSuffix + "." + goProp
				return ref + " = ", ref
			}, "", valFn)
		}
		if strings.HasPrefix(obj.t, "*rt.Record[") {
			key := strconv.Quote(prop)
			return e.storePropOnce(obj.c, func(o string) (string, string) {
				return o + ".Set(" + key + ", ", o + ".Get(" + key + ")"
			}, ")", value)
		}
		if strings.HasPrefix(obj.t, "*rt.Array[") && prop == "length" {
			return e.storePropOnce(obj.c, func(o string) (string, string) {
				return o + ".SetLength(", o + ".Length()"
			}, ")", value)
		}
		if obj.t == "*rt.RegExp" && prop == "lastIndex" {
			return e.storePropOnce(obj.c, func(o string) (string, string) {
				return o + ".LastIndex = ", o + ".LastIndex"
			}, "", value)
		}
		if obj.t == "*rt.Error" {
			switch prop {
			case "name":
				return e.storePropOnce(obj.c, func(o string) (string, string) { return o + ".Name = ", o + ".Name" }, "", value)
			case "message":
				return e.storePropOnce(obj.c, func(o string) (string, string) { return o + ".Message = ", o + ".Message" }, "", value)
			case "stack":
				return e.storePropOnce(obj.c, func(o string) (string, string) { return o + ".Stack = ", o + ".Stack" }, "", value)
			case "cause":
				return e.storePropOnce(obj.c, func(o string) (string, string) { return o + ".Cause = ", o + ".Cause" }, "", value)
			case "code":
				return e.storePropOnce(obj.c, func(o string) (string, string) { return o + ".Code = ", o + ".Code" }, "", value)
			default:
				return e.storeSetProp(obj.c, prop, value)
			}
		}
		if obj.t == Dyn || e.plan.unionOf(obj.t) != nil || e.isTypeParamName(obj.t) || hasPrefix(obj.t, "*rt.Array[") {
			return e.storeSetProp(obj.c, prop, value)
		}
		e.fail(target, "property assignment on "+obj.t)
	case ast.IsElementAccessExpression(target):
		obj := e.expr(target.Expression())
		if strings.HasPrefix(obj.t, "*rt.Record[") {
			arg := target.AsElementAccessExpression().ArgumentExpression
			key := e.coerce(e.expr(arg), "string", arg)
			return e.storeElemOnce(obj.c, key, func(o, k string) (string, string) {
				return o + ".Set(" + k + ", ", o + ".Get(" + k + ")"
			}, ")", value)
		}
		if obj.t == "*rt.Bytes" || obj.t == "*rt.Float32Array" || obj.t == "*rt.Int32Array" || obj.t == "*rt.Uint16Array" {
			arg := target.AsElementAccessExpression().ArgumentExpression
			index := e.coerce(e.expr(arg), "float64", arg)
			return e.storeElemOnce(obj.c, index, func(o, k string) (string, string) {
				return o + ".Set(" + k + ", ", o + ".At(" + k + ")"
			}, ")", value)
		}
		if strings.HasPrefix(obj.t, "*rt.Array[") {
			arg := target.AsElementAccessExpression().ArgumentExpression
			index := e.coerce(e.expr(arg), "float64", arg)
			return e.storeElemOnce(obj.c, index, func(o, k string) (string, string) {
				return o + ".Set(" + k + ", ", o + ".At(" + k + ")"
			}, ")", value)
		}
		if obj.t == Dyn || e.plan.structOf(obj.t) != nil || isClassPointer(obj.t) || isClassInterface(obj.t) || e.isTypeParamName(obj.t) || e.plan.unionOf(obj.t) != nil {
			arg := target.AsElementAccessExpression().ArgumentExpression
			argExpr := e.expr(arg)
			if argExpr.t == "string" {
				return e.storeElemOnce(obj.c, argExpr.c, func(o, k string) (string, string) {
					return "rt.SetIndexStr(" + o + ", " + k + ", ", "rt.GetIndexStr(" + o + ", " + k + ")"
				}, ")", e.withStoreT(Dyn, value))
			}
			key := e.coerce(argExpr, Dyn, arg)
			return e.storeElemOnce(obj.c, key, func(o, k string) (string, string) {
				return "rt.SetIndex(" + o + ", " + k + ", ", "rt.GetIndex(" + o + ", " + k + ")"
			}, ")", e.withStoreT(Dyn, value))
		}
		e.fail(target, "element assignment on "+obj.t)
	}
	e.fail(target, "assignment target")
	return ""
}

func isInstantiatedModule(n *ast.Node) bool {
	if n == nil || ast.HasSyntacticModifier(n, ast.ModifierFlagsAmbient) {
		return false
	}
	body := n.AsModuleDeclaration().Body
	if body == nil {
		return false
	}
	if body.Kind == ast.KindModuleDeclaration {
		return isInstantiatedModule(body)
	}
	if body.Kind != ast.KindModuleBlock {
		return false
	}
	for _, s := range body.AsModuleBlock().Statements.Nodes {
		switch {
		case s.Kind == ast.KindEmptyStatement, ast.IsInterfaceDeclaration(s), ast.IsTypeAliasDeclaration(s):
			continue
		case ast.HasSyntacticModifier(s, ast.ModifierFlagsAmbient):
			continue
		case s.Kind == ast.KindModuleDeclaration:
			if isInstantiatedModule(s) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func isSimpleSelector(s string) bool {
	if s == "" {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !isGoIdent(part) {
			return false
		}
	}
	return true
}

func (e *Emitter) storePropOnce(objCode string, parts func(o string) (lhsPrefix, cur string), suffix string, value func(string) string) string {
	if isPureSimpleGo(objCode) || isSimpleSelector(objCode) {
		lhs, cur := parts(objCode)
		return lhs + value(cur) + suffix
	}
	o := e.fresh("o")
	lhs, cur := parts(o)
	rhs := value(cur)
	if !containsIdent(rhs, o) {
		lhs0, _ := parts(objCode)
		return lhs0 + rhs + suffix
	}
	return "func() { " + o + " := " + objCode + "; " + lhs + rhs + suffix + " }()"
}

func (e *Emitter) storeSetProp(objCode, prop string, value func(string) string) string {
	valFn := e.withStoreT(Dyn, value)
	qprop := strconv.Quote(prop)
	emit := func(o, rhs string) string {
		if inner, ok := unwrapBoxNum(rhs); ok {
			return "rt.SetPropNum(" + o + ", " + qprop + ", " + inner + ")"
		}
		return "rt.SetProp(" + o + ", " + qprop + ", " + rhs + ")"
	}
	if isPureSimpleGo(objCode) || isSimpleSelector(objCode) {
		return emit(objCode, valFn("rt.GetProp("+objCode+", "+qprop+")"))
	}
	o := e.fresh("o")
	rhs := valFn("rt.GetProp(" + o + ", " + qprop + ")")
	if !containsIdent(rhs, o) {
		return emit(objCode, rhs)
	}
	return "func() { " + o + " := " + objCode + "; " + emit(o, rhs) + " }()"
}

func unwrapBoxNum(s string) (string, bool) {
	const prefix = "rt.BoxNum("
	if !strings.HasPrefix(s, prefix) || !strings.HasSuffix(s, ")") {
		return "", false
	}
	depth := 0
	inStr := byte(0)
	for i := len(prefix) - 1; i < len(s); i++ {
		c := s[i]
		if inStr != 0 {
			if c == '\\' && inStr != '`' {
				i++
			} else if c == inStr {
				inStr = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			inStr = c
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				if i == len(s)-1 {
					return s[len(prefix) : len(s)-1], true
				}
				return "", false
			}
		}
	}
	return "", false
}

func (e *Emitter) storeElemOnce(objCode, keyCode string, parts func(o, k string) (lhsPrefix, cur string), suffix string, value func(string) string) string {
	simpleO := isPureSimpleGo(objCode) || isSimpleSelector(objCode)
	simpleK := isPureSimpleGo(keyCode) || isSimpleSelector(keyCode)
	if simpleO && simpleK {
		lhs, cur := parts(objCode, keyCode)
		return lhs + value(cur) + suffix
	}
	oRef, kRef := objCode, keyCode
	oTmp, kTmp := "", ""
	if !simpleO {
		oTmp = e.fresh("o")
		oRef = oTmp
	}
	if !simpleK {
		kTmp = e.fresh("i")
		kRef = kTmp
	}
	_, cur := parts(oRef, kRef)
	rhs := value(cur)
	needO := oTmp != "" && containsIdent(rhs, oTmp)
	needK := kTmp != "" && containsIdent(rhs, kTmp)
	if !needO {
		oRef = objCode
	}
	if !needK {
		kRef = keyCode
	}
	lhs, _ := parts(oRef, kRef)
	if !needO && !needK {
		return lhs + rhs + suffix
	}
	var binds strings.Builder
	if needO {
		binds.WriteString(oTmp + " := " + objCode + "; ")
	}
	if needK {
		binds.WriteString(kTmp + " := " + keyCode + "; ")
	}
	return "func() { " + binds.String() + lhs + rhs + suffix + " }()"
}

func isClassPointer(t string) bool {
	return strings.HasPrefix(t, "*") && !strings.HasPrefix(t, "*rt.")
}

func compoundOperator(k ast.Kind) string {
	switch k {
	case ast.KindPlusEqualsToken:
		return "+"
	case ast.KindMinusEqualsToken:
		return "-"
	case ast.KindAsteriskEqualsToken:
		return "*"
	case ast.KindSlashEqualsToken:
		return "/"
	case ast.KindPercentEqualsToken:
		return "%"
	case ast.KindAmpersandEqualsToken:
		return "&"
	case ast.KindBarEqualsToken:
		return "|"
	case ast.KindCaretEqualsToken:
		return "^"
	case ast.KindLessThanLessThanEqualsToken:
		return "<<"
	case ast.KindGreaterThanGreaterThanEqualsToken:
		return ">>"
	}
	return ""
}

func tryJumps(ts *ast.TryStatement) (hasRet, hasBreak, hasCont bool) {
	var visit func(n *ast.Node, breakDepth, contDepth int)
	visit = func(n *ast.Node, breakDepth, contDepth int) {
		if n == nil || ast.IsFunctionLike(n) {
			return
		}
		switch {
		case ast.IsReturnStatement(n):
			hasRet = true
		case n.Kind == ast.KindBreakStatement && breakDepth == 0:
			hasBreak = true
		case n.Kind == ast.KindContinueStatement && contDepth == 0:
			hasCont = true
		}
		bd, cd := breakDepth, contDepth
		if ast.IsIterationStatement(n, false) {
			bd++
			cd++
		} else if ast.IsSwitchStatement(n) {
			bd++
		}
		n.ForEachChild(func(c *ast.Node) bool { visit(c, bd, cd); return false })
	}
	scan := func(root *ast.Node) {
		if root != nil {
			root.ForEachChild(func(c *ast.Node) bool { visit(c, 0, 0); return false })
		}
	}
	scan(ts.TryBlock)
	if ts.CatchClause != nil {
		scan(ts.CatchClause.AsCatchClause().Block)
	}
	scan(ts.FinallyBlock)
	return
}

func (e *Emitter) isTopLevelStatement(n *ast.Node) bool {
	if n.Parent != nil && n.Parent.Kind == ast.KindModuleBlock {
		// A statement of a flattened namespace: its names are top level.
		ns := n.Parent.Parent
		for ns != nil && ns.Parent != nil && ns.Parent.Kind == ast.KindModuleDeclaration {
			ns = ns.Parent
		}
		return ns != nil && isFlatNamespaceDecl(ns) && !namespaceMerged(ns) && e.isTopLevelStatement(ns)
	}
	return n.Parent != nil && ast.IsSourceFile(n.Parent)
}

func (e *Emitter) forInStatement(n *ast.Node) {
	fi := n.AsForInOrOfStatement()
	rhs := e.expr(fi.Expression)
	keysExpr := "rt.ObjectKeysAny(" + rhs.c + ")"
	if strings.HasPrefix(rhs.t, "*rt.Record[") {
		keysExpr = rhs.c + ".Keys().Items"
	}
	var targetName string
	declVar := false
	if ast.IsVariableDeclarationList(fi.Initializer) {
		decl := fi.Initializer.AsVariableDeclarationList().Declarations.Nodes[0]
		if !ast.IsIdentifier(decl.Name()) {
			e.fail(decl, "for-in destructuring")
		}
		targetName = GoName(decl.Name().Text())
		declVar = true
	} else if ast.IsIdentifier(fi.Initializer) {
		targetName = GoName(fi.Initializer.Text())
		if d := e.plan.declarationOf(e.c.GetSymbolAtLocation(fi.Initializer)); d != nil {
			if top := e.plan.nameOf(d); top != "" {
				targetName = top
			} else if r := e.plan.localRenames[d]; r != "" && !ast.IsFunctionDeclaration(d) {
				targetName = r
			}
		}
	} else {
		e.fail(fi.Initializer, "for-in target")
	}
	kVar := e.fresh("k")
	e.line("for _, %s := range %s {", kVar, keysExpr)
	e.indent++
	if declVar {
		if targetName != "_" {
			e.line("var %s string = %s", targetName, kVar)
			e.line("_ = %s", targetName)
		} else {
			e.line("_ = %s", kVar)
		}
	} else {
		e.line("%s = %s", targetName, kVar)
	}
	e.indent--
	e.enterLoop(true)
	e.body(fi.Statement)
	e.leaveLoop(true)
	e.line("}")
}

func (e *Emitter) arrayDestructAssign(lhs, rhs *ast.Node) string {
	src := e.expr(rhs)
	d := e.fresh("d")
	var stmts []string
	stmts = append(stmts, d+" := "+src.c)
	isArr := strings.HasPrefix(src.t, "*rt.Array[")
	elType := Dyn
	if isArr {
		elType = src.t[len("*rt.Array[") : len(src.t)-1]
	}
	for i, el := range lhs.AsArrayLiteralExpression().Elements.Nodes {
		if el.Kind == ast.KindOmittedExpression {
			continue
		}
		target := el
		var defNode *ast.Node
		if ast.IsBinaryExpression(el) && el.AsBinaryExpression().OperatorToken.Kind == ast.KindEqualsToken {
			target = el.AsBinaryExpression().Left
			defNode = el.AsBinaryExpression().Right
		}
		var itemExpr expr
		if isArr {
			itemExpr = expr{c: d + ".At(" + strconv.Itoa(i) + ")", t: elType}
		} else {
			itemExpr = expr{c: "rt.GetIndex(" + d + ", " + strconv.Itoa(i) + ".0)", t: Dyn}
		}
		lvT := e.lvalueType(target)
		val := e.coerce(itemExpr, lvT, target)
		if defNode != nil {
			v := e.fresh("v")
			defVal := e.coerce(e.expr(defNode), lvT, defNode)
			val = "func() " + lvT + " { " + v + " := " + itemExpr.c + "; if rt.IsUndefined(" + v + ") { return " + defVal + " }; return " + e.coerce(expr{c: v, t: itemExpr.t}, lvT, target) + " }()"
		}
		stmts = append(stmts, e.store(target, func(string) string { return val }))
	}
	return "func() { " + strings.Join(stmts, "; ") + " }()"
}

func (e *Emitter) objectDestructAssign(lhs, rhs *ast.Node) string {
	src := e.expr(rhs)
	d := e.fresh("d")
	var stmts []string
	stmts = append(stmts, d+" := "+src.c)
	st := e.plan.structOf(src.t)
	for _, prop := range lhs.AsObjectLiteralExpression().Properties.Nodes {
		var propName string
		var target *ast.Node
		var defNode *ast.Node
		switch {
		case ast.IsShorthandPropertyAssignment(prop):
			propName = prop.Name().Text()
			target = prop.Name()
			defNode = prop.AsShorthandPropertyAssignment().ObjectAssignmentInitializer
		case ast.IsPropertyAssignment(prop):
			propName = prop.Name().Text()
			target = prop.Initializer()
			if ast.IsBinaryExpression(target) && target.AsBinaryExpression().OperatorToken.Kind == ast.KindEqualsToken {
				defNode = target.AsBinaryExpression().Right
				target = target.AsBinaryExpression().Left
			}
		default:
			e.fail(prop, "destructuring assignment property")
		}
		var itemExpr expr
		if st != nil {
			if f, ok := st.fieldMap[propName]; ok {
				itemExpr = expr{c: d + "." + f.goName, t: f.typ}
			} else {
				itemExpr = expr{c: "rt.GetProp(" + d + ", " + strconv.Quote(propName) + ")", t: Dyn}
			}
		} else {
			itemExpr = expr{c: "rt.GetProp(" + d + ", " + strconv.Quote(propName) + ")", t: Dyn}
		}
		lvT := e.lvalueType(target)
		val := e.coerce(itemExpr, lvT, target)
		if defNode != nil {
			v := e.fresh("v")
			defVal := e.coerce(e.expr(defNode), lvT, defNode)
			val = "func() " + lvT + " { " + v + " := " + itemExpr.c + "; if rt.IsUndefined(" + v + ") { return " + defVal + " }; return " + e.coerce(expr{c: v, t: itemExpr.t}, lvT, target) + " }()"
		}
		stmts = append(stmts, e.store(target, func(string) string { return val }))
	}
	return "func() { " + strings.Join(stmts, "; ") + " }()"
}

// refersTo reports whether n mentions the symbol sym.
func (e *Emitter) refersTo(n *ast.Node, sym *ast.Symbol) bool {
	if sym == nil {
		return false
	}
	found := false
	var visit func(x *ast.Node) bool
	visit = func(x *ast.Node) bool {
		if found {
			return true
		}
		if ast.IsIdentifier(x) && x.Text() == sym.Name && e.valueSymbolAt(x) == sym {
			found = true
			return true
		}
		x.ForEachChild(visit)
		return found
	}
	visit(n)
	return found
}

// skipAssertions strips parentheses and type assertions (x as T, <T>x, x!).
func skipAssertions(x *ast.Node) *ast.Node {
	for ast.IsParenthesizedExpression(x) || ast.IsAsExpression(x) || x.Kind == ast.KindTypeAssertionExpression || ast.IsNonNullExpression(x) {
		x = x.Expression()
	}
	return x
}

// inAsyncFunction reports whether n is directly inside an async function.
func inAsyncFunction(n *ast.Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if ast.IsFunctionLike(p) {
			return ast.HasSyntacticModifier(p, ast.ModifierFlagsAsync)
		}
	}
	return false
}

// mayBePromise reports whether TypeScript types x as possibly a promise
// (Promise, PromiseLike or a union with one, or any/unknown).
func (e *Emitter) mayBePromise(x *ast.Node) bool {
	t := e.typeOf(x)
	if t == nil {
		return true
	}
	if t.Flags()&(checker.TypeFlagsAny|checker.TypeFlagsUnknown) != 0 {
		return true
	}
	types := []*checker.Type{t}
	if t.Flags()&checker.TypeFlagsUnion != 0 {
		types = t.Types()
	}
	for _, m := range types {
		if s := m.Symbol(); s != nil && (s.Name == "Promise" || s.Name == "PromiseLike") {
			return true
		}
		if e.c.GetPropertyOfType(m, "then") != nil {
			return true
		}
	}
	return false
}

// bindingElements lists the elements of a binding pattern that bind a name,
// through nested patterns.
func bindingElements(pattern *ast.Node) []*ast.Node {
	var out []*ast.Node
	for _, el := range pattern.AsBindingPattern().Elements.Nodes {
		if ast.IsOmittedExpression(el) || el.Name() == nil {
			continue
		}
		if ast.IsBindingPattern(el.Name()) {
			out = append(out, bindingElements(el.Name())...)
			continue
		}
		out = append(out, el)
	}
	return out
}

// asyncVoidResult is the statement for the value x an async function
// without a result returns: a promise is adopted (awaited) before the
// function's own promise settles, as `return promise` does in JavaScript.
func (e *Emitter) asyncVoidResult(x *ast.Node) string {
	t := e.goTypeOf(x)
	if !hasPrefix(t, "*rt.Promise[") && !(t == Dyn && e.mayBePromise(x)) {
		return e.simpleStatement(x)
	}
	v := e.expr(x)
	switch {
	case hasPrefix(v.t, "*rt.Promise["):
		return "rt.Await(" + v.c + ")"
	case v.t == Dyn:
		return "rt.AwaitValue(" + v.c + ")"
	}
	return e.simpleStatement(x)
}

// lowersToIf reports an initializer that is a conditional expression, which
// a declaration writes as an if statement rather than a function literal.
func (e *Emitter) lowersToIf(init *ast.Node) bool {
	x := ast.SkipParentheses(init)
	return ast.IsConditionalExpression(x) || isLogicalExpr(x)
}

func isLogicalExpr(x *ast.Node) bool {
	if ast.IsOptionalChain(x) {
		return true
	}
	if !ast.IsBinaryExpression(x) {
		return false
	}
	switch x.AsBinaryExpression().OperatorToken.Kind {
	case ast.KindAmpersandAmpersandToken, ast.KindBarBarToken, ast.KindQuestionQuestionToken:
		return true
	}
	return false
}

// lowered translates x (a &&, || or ?? expression) and returns its parts
// when it became an if-shaped function literal, or the plain value.
func (e *Emitter) lowered(x *ast.Node) (expr, *logicalParts) {
	e.lastLogical = nil
	v := e.expr(x)
	if lp := e.lastLogical; lp != nil && lp.node == x && strings.HasPrefix(v.c, "func() ") {
		return v, lp
	}
	return v, nil
}

// assignLowered writes target = x as statements, a conditional expression
// (nested ones too) as if/else.
func (e *Emitter) assignLowered(target, t string, x *ast.Node) {
	e.assignLoweredTo(target, t, x, false)
}

// assignLoweredTo is assignLowered; declared says target was just declared
// (holding its type's Go zero value).
func (e *Emitter) assignLoweredTo(target, t string, x *ast.Node, declared bool) {
	e.assignLoweredWithTouch(target, t, "", x, declared)
}

func (e *Emitter) emitAssignLine(target, touch, val string) {
	if touch != "" {
		e.line("%s", strings.TrimSuffix(touch, "; "))
	}
	e.line("%s = %s", target, val)
}

func (e *Emitter) assignLoweredWithTouch(target, t, touch string, x *ast.Node, declared bool) {
	x = ast.SkipParentheses(x)
	if !ast.IsConditionalExpression(x) {
		v, lp := e.lowered(x)
		if lp == nil {
			e.emitAssignLine(target, touch, e.coerce(v, t, x))
			return
		}
		e.assignLoweredPartsWithTouch(target, t, touch, x, v, lp, declared)
		return
	}
	kw := "if"
	for ast.IsConditionalExpression(x) {
		ce := x.AsConditionalExpression()
		e.line("%s %s {", kw, e.condition(ce.Condition))
		e.indent++
		e.assignLoweredWithTouch(target, t, touch, ce.WhenTrue, false)
		e.indent--
		kw = "} else if"
		x = ast.SkipParentheses(ce.WhenFalse)
	}
	e.line("} else {")
	e.indent++
	e.assignLoweredWithTouch(target, t, touch, x, false)
	e.indent--
	e.line("}")
}

func (e *Emitter) assignLoweredParts(target, t string, x *ast.Node, v expr, lp *logicalParts, declared bool) {
	e.assignLoweredPartsWithTouch(target, t, "", x, v, lp, declared)
}

func containsAssignTarget(code, target string) bool {
	if strings.Contains(target, ".") {
		return strings.Contains(code, target)
	}
	return containsGoIdent(code, target)
}

func (e *Emitter) assignLoweredPartsWithTouch(target, t, touch string, x *ast.Node, v expr, lp *logicalParts, declared bool) {
	right := e.coerce(expr{c: lp.right, t: lp.t}, t, x)
	if lp.zeroRight {
		arm := lp.arms[0]
		keep := e.coerce(expr{c: arm.keep, t: lp.t}, t, x)
		if containsAssignTarget(goStringLits.ReplaceAllString(strings.Join(arm.heads, " ")+" "+keep, `""`), target) {
			// The chain reads the target (x = x?.next): storing its
			// undefined first would lose it.
			e.emitAssignLine(target, touch, e.coerce(v, t, x))
			return
		}
		// The chain's undefined first, then the value where it is there.
		if !declared || t == Dyn || right != zeroOf(t) {
			e.emitAssignLine(target, touch, right)
		}
		e.ifHeads(arm.heads, func() { e.emitAssignLine(target, touch, keep) })
		return
	}
	singleHead := true
	for _, arm := range lp.arms {
		if len(arm.heads) != 1 {
			singleHead = false
			break
		}
	}
	if singleHead {
		for i, arm := range lp.arms {
			kw := "if"
			if i > 0 {
				kw = "} else if"
			}
			e.line("%s %s {", kw, arm.heads[0])
			e.indent++
			e.emitAssignLine(target, touch, e.coerce(expr{c: arm.keep, t: lp.t}, t, x))
			e.indent--
		}
		e.line("} else {")
		e.indent++
		if e.hoist == nil && !lp.rightIsZero && lp.rightNode != nil && e.lowersToIf(lp.rightNode) {
			e.assignLoweredWithTouch(target, t, touch, lp.rightNode, false)
		} else {
			e.emitAssignLine(target, touch, right)
		}
		e.indent--
		e.line("}")
		return
	}
	// Multi-head optional-chain ?? on a freshly declared nilable target:
	//   var x *T
	//   if a != nil { x = a.B }
	//   if x == nil { x = right }
	if lp.op == ast.KindQuestionQuestionToken && len(lp.arms) == 1 && (nilable(t) || e.plan.unionOf(t) != nil) && lp.t == t && declared {
		arm := lp.arms[0]
		lastHead := arm.heads[len(arm.heads)-1]
		if rhs, ok := unwrapNilBindHead(lastHead, arm.keep); ok {
			prior := arm.heads[:len(arm.heads)-1]
			if !containsAssignTarget(goStringLits.ReplaceAllString(strings.Join(prior, " ")+" "+rhs, `""`), target) {
				e.ifHeads(prior, func() { e.emitAssignLine(target, touch, rhs) })
				e.line("if %s == nil {", target)
				e.indent++
				e.emitAssignLine(target, touch, right)
				e.indent--
				e.line("}")
				return
			}
		}
	}
	// General multi-head fallback: track whether any arm matched so right runs
	// only on fallthrough.
	okVar := e.fresh("ok")
	e.line("%s := false", okVar)
	for i, arm := range lp.arms {
		keep := e.coerce(expr{c: arm.keep, t: lp.t}, t, x)
		emitArm := func() {
			e.ifHeads(arm.heads, func() {
				e.emitAssignLine(target, touch, keep)
				e.line("%s = true", okVar)
			})
		}
		if i == 0 {
			emitArm()
		} else {
			e.line("if !%s {", okVar)
			e.indent++
			emitArm()
			e.indent--
			e.line("}")
		}
	}
	e.line("if !%s {", okVar)
	e.indent++
	if e.hoist == nil && !lp.rightIsZero && lp.rightNode != nil && e.lowersToIf(lp.rightNode) {
		e.assignLoweredWithTouch(target, t, touch, lp.rightNode, false)
	} else {
		e.emitAssignLine(target, touch, right)
	}
	e.indent--
	e.line("}")
}

// unwrapNilBindHead matches `v := rhs; v != nil` where keep == v and returns rhs.
func unwrapNilBindHead(head, keep string) (string, bool) {
	if !isGoIdent(keep) {
		return "", false
	}
	prefix := keep + " := "
	suffix := "; " + keep + " != nil"
	if !strings.HasPrefix(head, prefix) || !strings.HasSuffix(head, suffix) {
		return "", false
	}
	return head[len(prefix) : len(head)-len(suffix)], true
}

// extractSimpleLogicalArm matches a single-head arm whose keep is the tested
// value itself (`v := rhs; cond(v)` or `ident` with `cond(ident)`), returning
// the RHS expression and the negated condition parameterized by `name`.
func extractSimpleLogicalArm(arm logicalArm, name string) (rhs, fallbackCond string, ok bool) {
	if len(arm.heads) != 1 || !isGoIdent(arm.keep) {
		return "", "", false
	}
	v := arm.keep
	head := arm.heads[0]
	var cond string
	if prefix := v + " := "; strings.HasPrefix(head, prefix) {
		// Find top-level `; ` after `v := `.
		rest := head[len(prefix):]
		depth := 0
		var quote byte
		sep := -1
		for i := 0; i+1 < len(rest); i++ {
			ch := rest[i]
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
				if depth == 0 && rest[i+1] == ' ' {
					sep = i
				}
			}
			if sep >= 0 {
				break
			}
		}
		if sep < 0 {
			return "", "", false
		}
		rhs = rest[:sep]
		cond = rest[sep+2:]
	} else {
		rhs = v
		cond = head
	}
	cond = stripOuterParens(cond)
	switch cond {
	case v + " != nil":
		return rhs, name + " == nil", true
	case v + ".Ok":
		return rhs, "!" + name + ".Ok", true
	case "!rt.IsNullish(" + v + ")":
		return rhs, "rt.IsNullish(" + name + ")", true
	case v + ` != ""`:
		return rhs, name + ` == ""`, true
	case "rt.Truthy(" + v + ")":
		return rhs, "!rt.Truthy(" + name + ")", true
	case "rt.OptTruthyString(" + v + ")":
		return rhs, "!rt.OptTruthyString(" + name + ")", true
	case "rt.OptTruthyNumber(" + v + ")":
		return rhs, "!rt.OptTruthyNumber(" + name + ")", true
	case "rt.OptTruthyBool(" + v + ")":
		return rhs, "!rt.OptTruthyBool(" + name + ")", true
	case "rt.NumberTruthy(" + v + ")":
		return rhs, "!rt.NumberTruthy(" + name + ")", true
	}
	return "", "", false
}

// emitShortInitLogical lowers fresh `const x = a ?? b` or `const x = a || b`
// into `x := a; if x == nil { x = b }` when every arm's kept value is the
// tested value itself of exact type t.
func (e *Emitter) emitShortInitLogical(name, t string, x *ast.Node, lp *logicalParts) bool {
	if (lp.op != ast.KindQuestionQuestionToken && lp.op != ast.KindBarBarToken) || lp.t != t || lp.zeroRight || lp.rightIsZero || len(lp.arms) == 0 {
		return false
	}
	isIface := isClassInterface(t) || e.plan.unionOf(t) != nil || strings.HasPrefix(t, "interface{") || strings.Contains(t, "Like")
	if isIface {
		// Assigning a concrete typed-nil pointer into an interface produces a
		// non-nil interface value, breaking subsequent `name == nil` checks.
		return false
	}
	type step struct {
		rhs, fb string
	}
	steps := make([]step, 0, len(lp.arms))
	for _, arm := range lp.arms {
		rhs, fb, ok := extractSimpleLogicalArm(arm, name)
		if !ok {
			return false
		}
		if t == Dyn && fb == name+" == nil" {
			// Guard against boxing a concrete typed-nil pointer into rt.Value.
			return false
		}
		steps = append(steps, step{rhs, fb})
	}
	if e.canShortVarDecl(t, expr{c: steps[0].rhs, t: t}, steps[0].rhs) {
		e.line("%s := %s", name, steps[0].rhs)
	} else {
		e.line("var %s %s = %s", name, t, steps[0].rhs)
	}
	for i := 1; i < len(steps); i++ {
		e.line("if %s {", steps[i-1].fb)
		e.line("\t%s = %s", name, steps[i].rhs)
		e.line("}")
	}
	e.line("if %s {", steps[len(steps)-1].fb)
	e.indent++
	if e.hoist == nil && lp.rightNode != nil && e.lowersToIf(lp.rightNode) {
		e.assignLowered(name, t, lp.rightNode)
	} else {
		right := e.coerce(expr{c: lp.right, t: lp.t}, t, x)
		e.line("%s = %s", name, right)
	}
	e.indent--
	e.line("}")
	return true
}

// isPlainGoCallee reports whether s is a selector/ident callee (optionally with
// Go generic type arguments `[...]`), with no spaces or operators outside `[...]`.
func isPlainGoCallee(s string) bool {
	if s == "" {
		return false
	}
	depth := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '[' {
			depth++
			continue
		}
		if ch == ']' {
			depth--
			if depth < 0 {
				return false
			}
			continue
		}
		if depth > 0 {
			continue
		}
		if !(ch == '_' || ch == '.' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')) {
			return false
		}
	}
	return depth == 0
}

func (e *Emitter) logicalAssignTest(kind ast.Kind, target, v string, left *ast.Node) string {
	switch kind {
	case ast.KindQuestionQuestionEqualsToken:
		if _, ok := isOptType(target); ok {
			return "!" + v + ".Ok"
		}
		if nilable(target) || e.plan.unionOf(target) != nil {
			return v + " == nil"
		}
		if target == Dyn {
			return "rt.IsNullish(" + v + ")"
		}
		return "false"
	case ast.KindBarBarEqualsToken:
		return negateCond(e.truthy(expr{c: v, t: target}, left))
	default:
		return e.truthy(expr{c: v, t: target}, left)
	}
}

func (e *Emitter) plainStoreTarget(left *ast.Node) (lhs, t string, ok bool) {
	if !isPlainRef(left) {
		return "", "", false
	}
	if cls, _ := e.hookedMethodAt(left); cls != nil {
		return "", "", false
	}
	const mark = "\x00value"
	t = e.lvalueType(left)
	saved := e.storeT
	e.storeT = ""
	store := e.store(left, func(string) string {
		if e.storeT != "" {
			t = e.storeT
		}
		return mark
	})
	e.storeT = saved
	lhs, ok = strings.CutSuffix(store, " = "+mark)
	if !ok || !isPlainGoLValue(lhs) || t == "" {
		return "", "", false
	}
	return lhs, t, true
}

func (e *Emitter) logicalAssignIf(x *ast.Node) (lhs, t, stmt string, ok bool) {
	x = ast.SkipParentheses(x)
	if !ast.IsBinaryExpression(x) {
		return "", "", "", false
	}
	be := x.AsBinaryExpression()
	kind := be.OperatorToken.Kind
	if kind != ast.KindQuestionQuestionEqualsToken && kind != ast.KindBarBarEqualsToken && kind != ast.KindAmpersandAmpersandEqualsToken {
		return "", "", "", false
	}
	lhs, t, ok = e.plainStoreTarget(be.Left)
	if !ok {
		return "", "", "", false
	}
	touch, _ := e.assignmentTouch(x, be)
	test := e.logicalAssignTest(kind, t, lhs, be.Left)
	rhs := e.coerce(e.expr(be.Right), t, be.Right)
	return lhs, t, "if " + test + " { " + touch + lhs + " = " + rhs + " }", true
}

func (e *Emitter) assignsToRoot(rhs, left *ast.Node) bool {
	root := left
	for {
		switch {
		case ast.IsParenthesizedExpression(root):
			root = root.Expression()
		case ast.IsPropertyAccessExpression(root):
			root = root.Expression()
		default:
			goto done
		}
	}
done:
	if root.Kind == ast.KindThisKeyword {
		return false
	}
	if !ast.IsIdentifier(root) {
		return true
	}
	sym := e.c.GetSymbolAtLocation(root)
	if sym == nil {
		return true
	}
	found := false
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		if found {
			return true
		}
		if ast.IsBinaryExpression(n) && ast.IsAssignmentOperator(n.AsBinaryExpression().OperatorToken.Kind) {
			if e.refersTo(n.AsBinaryExpression().Left, sym) {
				found = true
				return true
			}
		}
		n.ForEachChild(visit)
		return found
	}
	visit(rhs)
	return found
}

// lowerAssignment writes x = c ? a : b (or a &&, || or ?? expression, or
// an optional chain) or x ||= / ??= / &&= to a plain variable/field as an if
// statement; false when the statement is not one.
func (e *Emitter) lowerAssignment(x *ast.Node) bool {
	x = ast.SkipParentheses(x)
	if !ast.IsBinaryExpression(x) {
		return false
	}
	be := x.AsBinaryExpression()
	kind := be.OperatorToken.Kind
	if kind == ast.KindQuestionQuestionEqualsToken || kind == ast.KindBarBarEqualsToken || kind == ast.KindAmpersandAmpersandEqualsToken {
		lhs, t, ok := e.plainStoreTarget(be.Left)
		if !ok {
			return false
		}
		touch, _ := e.assignmentTouch(x, be)
		test := e.logicalAssignTest(kind, t, lhs, be.Left)
		e.line("if %s {", test)
		e.indent++
		if e.lowersToIf(be.Right) {
			e.assignLoweredWithTouch(lhs, t, touch, be.Right, false)
		} else {
			e.emitAssignLine(lhs, touch, e.coerce(e.expr(be.Right), t, be.Right))
		}
		e.indent--
		e.line("}")
		return true
	}
	if kind != ast.KindEqualsToken || !e.lowersToIf(be.Right) {
		return false
	}
	lhs, t, ok := e.plainStoreTarget(be.Left)
	if !ok {
		return false
	}
	if !ast.IsIdentifier(be.Left) && e.assignsToRoot(be.Right, be.Left) {
		return false
	}
	touch, _ := e.assignmentTouch(x, be)
	e.assignLoweredWithTouch(lhs, t, touch, be.Right, false)
	return true
}

func isPlainGoLValue(s string) bool {
	if s == "" {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !isGoIdent(part) {
			return false
		}
	}
	return true
}

func isGoIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if !(r == '_' || unicode.IsLetter(r) || i > 0 && unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}

// ifHeads writes body inside nested if statements, one per condition.
func (e *Emitter) ifHeads(heads []string, body func()) {
	for _, h := range heads {
		e.line("if %s {", h)
		e.indent++
	}
	body()
	for range heads {
		e.indent--
		e.line("}")
	}
}

// localFuncName is the Go name of a function declared in a function body:
// its own name, unless that is the Go name of a top-level declaration the
// enclosing function refers to (through another name, e.g. an import
// alias), which the local would shadow; then it is suffixed.
// localFuncEnvMin is how many local functions a block declares before they
// become fields of one struct (predeclareClosures).
const localFuncEnvMin = 3

// localFuncEnvName names the struct holding the local functions of block,
// the same each time the block is emitted.
func (e *Emitter) localFuncEnvName(block *ast.Node) string {
	if v, ok := e.plan.localFuncEnvs[block]; ok {
		return v
	}
	if e.plan.localFuncEnvs == nil {
		e.plan.localFuncEnvs = map[*ast.Node]string{}
	}
	v := "fns" + strconv.Itoa(len(e.plan.localFuncEnvs)+1)
	e.plan.localFuncEnvs[block] = v
	return v
}

func (e *Emitter) localFuncName(fn *ast.Node) string {
	name := GoName(fn.Name().Text())
	if v, ok := e.plan.localRenames[fn]; ok {
		return v
	}
	if e.plan.localRenames == nil {
		e.plan.localRenames = map[*ast.Node]string{}
	}
	result := name
	container := fn.Parent
	for container != nil && !ast.IsFunctionLike(container) && !ast.IsSourceFile(container) {
		container = container.Parent
	}
	if container != nil && !ast.IsSourceFile(container) && e.topNamesReferenced(container)[name] {
		result = name + "_local"
	}
	e.plan.localRenames[fn] = result
	return result
}

// topNamesReferenced is the set of Go names of top-level declarations that
// identifiers in function container refer to (cached per container).
func (e *Emitter) topNamesReferenced(container *ast.Node) map[string]bool {
	if m, ok := e.plan.topRefs[container]; ok {
		return m
	}
	if e.plan.topRefs == nil {
		e.plan.topRefs = map[*ast.Node]map[string]bool{}
	}
	m := map[string]bool{}
	var walk func(n *ast.Node) bool
	walk = func(n *ast.Node) bool {
		if ast.IsIdentifier(n) {
			if s := e.c.GetSymbolAtLocation(n); s != nil {
				if d := e.plan.declarationOf(s); d != nil {
					if top := e.plan.nameOf(d); top != "" {
						m[top] = true
					}
				}
			}
		}
		return n.ForEachChild(walk)
	}
	container.ForEachChild(walk)
	e.plan.topRefs[container] = m
	return m
}

// goStringLits matches Go string literals (to look for identifiers outside them).
var goStringLits = regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`")

// inPlainFunction reports whether n is in a function declaration or
// expression (not an arrow function, method or class member), where this is
// the function's own receiver.
func inPlainFunction(n *ast.Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		switch p.Kind {
		case ast.KindArrowFunction:
			continue
		case ast.KindFunctionDeclaration, ast.KindFunctionExpression:
			return true
		case ast.KindMethodDeclaration, ast.KindConstructor, ast.KindGetAccessor, ast.KindSetAccessor,
			ast.KindClassDeclaration, ast.KindClassExpression, ast.KindPropertyDeclaration, ast.KindClassStaticBlockDeclaration, ast.KindSourceFile:
			return false
		}
	}
	return false
}
