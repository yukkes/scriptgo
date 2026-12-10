package emit

import (
	"fmt"
	"sort"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
)

// liftedEnvScope describes an enclosing block whose local function
// declarations have been lifted to package-level methods on a struct type.
type liftedEnvScope struct {
	varName  string               // Go identifier holding *typeName in the block (e.g. "fns37")
	typeName string               // package-unique Go struct name (e.g. "xenv_fns37")
	syms     map[*ast.Symbol]bool // symbols belonging to this lifted env
}

type packableVar struct {
	decl        *ast.Node // VariableDeclaration, ParameterDeclaration, or BindingElement
	sym         *ast.Symbol
	goOrigName  string // local Go variable name (for copying enclosing params into env)
	fieldName   string // Go struct field name on xenv_<env>
	typ         string
	isParam     bool
	isBindElem  bool
}

// tryLiftFuncEnv attempts to lift a block's local function declarations (fns)
// into package-level methods on a struct type `xenv_<env>`, eliminating the
// per-call `_mk` closure factory and `rt.Lazy` indirect calls.
//
// Direct calls to any lifted function emit `env.fn(...)` (static Go method call,
// zero allocations, inlinable). Non-call value references (callbacks, `===`, etc.)
// emit `env._fv_fn()`, which lazily caches the bound method value once on `env`
// to preserve JavaScript function identity and `rt.Adapt` caching.
//
// Returns (popFn, true) on success, or (nil, false) to fall back to the
// closure-struct factory.
func (e *Emitter) tryLiftFuncEnv(env string, block *ast.Node, fns []*ast.Node, stmts []*ast.Node) (func(), bool) {
	if env == "" || block == nil || len(fns) < localFuncEnvMin {
		return nil, false
	}
	if e.inGenericFunc(block) || enclosingClass(block) != nil {
		return nil, false
	}
	if e.liftedBlocks[block] {
		return nil, false
	}

	// Determine if block is the direct body of a non-method function/arrow so
	// its parameters can be copied into the lifted env if captured.
	var enclosingFn *ast.Node
	if p := block.Parent; p != nil &&
		(ast.IsFunctionDeclaration(p) || ast.IsFunctionExpression(p) || ast.IsArrowFunction(p)) &&
		p.Body() == block {
		enclosingFn = p
		for _, param := range enclosingFn.Parameters() {
			if ast.IsParameterPropertyDeclaration(param, enclosingFn) {
				return nil, false
			}
			if ast.IsIdentifier(param.Name()) && param.Name().Text() == "this" {
				return nil, false
			}
			// A closure inside a parameter default initializer runs before
			// the lifted env is constructed and would not see later mutations.
			if init := param.Initializer(); init != nil && containsNestedFunc(init) {
				return nil, false
			}
		}
	}

	// Index the local functions to be lifted and check their method names.
	fnSet := make(map[*ast.Node]bool, len(fns))
	fnBySym := make(map[*ast.Symbol]*ast.Node, len(fns))
	fnMethod := make(map[*ast.Node]string, len(fns))
	usedMember := map[string]bool{}
	for _, s := range fns {
		if !ast.IsFunctionDeclaration(s) || s.Body() == nil || s.Name() == nil || !ast.IsIdentifier(s.Name()) {
			return nil, false
		}
		if params := s.Parameters(); len(params) > 0 && ast.IsIdentifier(params[0].Name()) && params[0].Name().Text() == "this" {
			return nil, false
		}
		sym := e.c.GetSymbolAtLocation(s.Name())
		if sym == nil || e.topLevel[sym] {
			return nil, false
		}
		mName := GoName(s.Name().Text())
		if mName == "_" || strings.HasPrefix(mName, "_up") || strings.HasPrefix(mName, "_v_") || strings.HasPrefix(mName, "_fv_") || usedMember[mName] {
			return nil, false
		}
		usedMember[mName] = true
		fnSet[s] = true
		fnBySym[sym] = s
		fnMethod[s] = mName
	}

	// Collect all symbols that can be packed into xenv_<env>:
	// 1. Block-local variable declarations (excluding `using` and multi-decl vars).
	// 2. Parameters of enclosingFn (when block is enclosingFn's body).
	packable := map[*ast.Symbol]*packableVar{}
	var packableOrder []*packableVar
	addPackable := func(pv *packableVar) {
		if pv.sym == nil || pv.typ == "" || pv.goOrigName == "_" || e.topLevel[pv.sym] {
			return
		}
		if _, exists := packable[pv.sym]; exists {
			return
		}
		packable[pv.sym] = pv
		packableOrder = append(packableOrder, pv)
	}

	if enclosingFn != nil {
		for _, p := range enclosingFn.Parameters() {
			if ast.IsIdentifier(p.Name()) {
				sym := e.c.GetSymbolAtLocation(p.Name())
				if sym == nil || len(sym.Declarations) != 1 || e.plan.declarationOf(sym) != p {
					continue
				}
				t := e.paramType(p)
				addPackable(&packableVar{
					decl:       p,
					sym:        sym,
					goOrigName: GoName(p.Name().Text()),
					typ:        t,
					isParam:    true,
				})
			} else if ast.IsBindingPattern(p.Name()) {
				for _, el := range bindingElements(p.Name()) {
					if !ast.IsIdentifier(el.Name()) {
						continue
					}
					sym := e.c.GetSymbolAtLocation(el.Name())
					if sym == nil || len(sym.Declarations) != 1 || e.plan.declarationOf(sym) != el {
						continue
					}
					t := e.paramType(el)
					if e.missingElementLocal(el) {
						t = Dyn
					}
					addPackable(&packableVar{
						decl:       el,
						sym:        sym,
						goOrigName: GoName(el.Name().Text()),
						typ:        t,
						isParam:    true,
						isBindElem: true,
					})
				}
			}
		}
	}

	for _, s := range stmts {
		if !ast.IsVariableStatement(s) {
			continue
		}
		dl := s.AsVariableStatement().DeclarationList
		if dl.Flags&ast.NodeFlagsUsing != 0 {
			continue
		}
		for _, d := range dl.AsVariableDeclarationList().Declarations.Nodes {
			if ast.IsIdentifier(d.Name()) {
				sym := e.c.GetSymbolAtLocation(d.Name())
				if sym == nil || len(sym.Declarations) != 1 || e.plan.declarationOf(sym) != d {
					continue
				}
				addPackable(&packableVar{
					decl:       d,
					sym:        sym,
					goOrigName: GoName(d.Name().Text()),
					typ:        e.declaredType(d),
				})
			} else if ast.IsBindingPattern(d.Name()) {
				for _, el := range bindingElements(d.Name()) {
					if !ast.IsIdentifier(el.Name()) {
						continue
					}
					sym := e.c.GetSymbolAtLocation(el.Name())
					if sym == nil || len(sym.Declarations) != 1 || e.plan.declarationOf(sym) != el {
						continue
					}
					t := e.paramType(el)
					if e.missingElementLocal(el) {
						t = Dyn
					}
					addPackable(&packableVar{
						decl:       el,
						sym:        sym,
						goOrigName: GoName(el.Name().Text()),
						typ:        t,
						isBindElem: true,
					})
				}
			}
		}
	}

	// Scan the entire block for:
	// - Reassignments to any lifted function (disqualifies lifting).
	// - Non-direct-call value references to any lifted function (needs _fv_fn).
	usedAsVal := map[*ast.Node]bool{}
	reassignedFn := false
	var scanBlock func(n *ast.Node) bool
	scanBlock = func(n *ast.Node) bool {
		if reassignedFn {
			return true
		}
		if skipTypeSubtree(n) {
			return false
		}
		if ast.IsIdentifier(n) && isValueIdentPos(n) {
			if sym := e.valueSymbolAt(n); sym != nil {
				if fn := fnBySym[sym]; fn != nil {
					if isWrittenIdent(n) {
						reassignedFn = true
						return true
					}
					if !isDirectCallCallee(n) {
						usedAsVal[fn] = true
					}
				}
			}
		}
		return n.ForEachChild(scanBlock)
	}
	for _, s := range stmts {
		scanBlock(s)
		if reassignedFn {
			return nil, false
		}
	}

	// Build ancestor lifted-env symbol lookup.
	upScopeIdx := map[*ast.Symbol]int{}
	for k, sc := range e.liftedEnvs {
		for sym := range sc.syms {
			upScopeIdx[sym] = k
		}
	}
	forbiddenNames := map[string]bool{env: true}
	for _, sc := range e.liftedEnvs {
		forbiddenNames[sc.varName] = true
	}

	// Analyze each lifted function body for free variables and disqualifiers.
	captured := map[*ast.Symbol]bool{}
	fnUpNeeded := make(map[*ast.Node]map[int]bool, len(fns))
	envUpNeeded := map[int]bool{}
	for _, fn := range fns {
		upMap := map[int]bool{}
		disqualified := false
		var walkFn func(n *ast.Node) bool
		walkFn = func(n *ast.Node) bool {
			if disqualified {
				return true
			}
			if skipTypeSubtree(n) {
				return false
			}
			switch n.Kind {
			case ast.KindSuperKeyword, ast.KindMetaProperty:
				disqualified = true
				return true
			}
			if ast.IsIdentifier(n) {
				// Prevent shadowing of receiver or bound ancestor env variables.
				if forbiddenNames[GoName(n.Text())] {
					disqualified = true
					return true
				}
				if !isValueIdentPos(n) {
					return false
				}
				sym := e.valueSymbolAt(n)
				if sym == nil || e.topLevel[sym] || e.isLib(sym) {
					return false
				}
				if sym.Flags&(ast.SymbolFlagsType|ast.SymbolFlagsTypeParameter|ast.SymbolFlagsTypeAlias|ast.SymbolFlagsInterface|ast.SymbolFlagsNamespaceModule) != 0 &&
					sym.Flags&(ast.SymbolFlagsValue) == 0 {
					return false
				}
				decl := e.plan.declarationOf(sym)
				if decl == nil {
					return false
				}
				if e.plan.nameOf(decl) != "" {
					return false
				}
				if isDescendantOf(decl, fn) {
					return false
				}
				if fnSet[decl] {
					return false
				}
				if k, ok := upScopeIdx[sym]; ok {
					upMap[k] = true
					envUpNeeded[k] = true
					return false
				}
				if _, ok := packable[sym]; ok {
					captured[sym] = true
					return false
				}
				// Also allow module-level/ambient declarations (e.g. namespaces, enums, imports).
				if isAmbientOrFileScope(decl) {
					return false
				}
				disqualified = true
				return true
			}
			return n.ForEachChild(walkFn)
		}
		for _, p := range fn.Parameters() {
			if ast.IsIdentifier(p.Name()) && forbiddenNames[GoName(p.Name().Text())] {
				disqualified = true
				break
			}
			if p.Initializer() != nil {
				walkFn(p.Initializer())
			}
			if ast.IsBindingPattern(p.Name()) {
				for _, el := range bindingElements(p.Name()) {
					if ast.IsIdentifier(el.Name()) && forbiddenNames[GoName(el.Name().Text())] {
						disqualified = true
						break
					}
					if el.Initializer() != nil {
						walkFn(el.Initializer())
					}
				}
			}
		}
		walkFn(fn.Body())
		if disqualified {
			return nil, false
		}
		if len(upMap) > 0 {
			fnUpNeeded[fn] = upMap
		}
	}

	// Eligible! Assign unique struct field names for captured vars & params,
	// avoiding collisions with method names and _up/_v_/_fv_ helpers.
	for _, fn := range fns {
		if usedAsVal[fn] {
			m := fnMethod[fn]
			usedMember["_v_"+m] = true
			usedMember["_fv_"+m] = true
		}
	}
	var upIndices []int
	for k := range envUpNeeded {
		upIndices = append(upIndices, k)
	}
	sort.Ints(upIndices)
	upFieldName := map[int]string{}
	for _, k := range upIndices {
		fname := fmt.Sprintf("_up%d", k)
		usedMember[fname] = true
		upFieldName[k] = fname
	}

	var capturedPtrs, capturedScalars []*packableVar
	var capturedParams []*packableVar
	for _, pv := range packableOrder {
		if !captured[pv.sym] {
			continue
		}
		fname := pv.goOrigName
		for usedMember[fname] {
			fname += "_"
		}
		usedMember[fname] = true
		pv.fieldName = fname
		if structFieldRank(pv.typ) > 0 {
			capturedScalars = append(capturedScalars, pv)
		} else {
			capturedPtrs = append(capturedPtrs, pv)
		}
		if pv.isParam {
			capturedParams = append(capturedParams, pv)
		}
	}

	// Mark block as lifted and install localRenames + liftedValGetter BEFORE
	// computing signatures (default parameter initializers may reference env
	// vars/methods) or emitting methods.
	e.liftedBlocks[block] = true
	typeName := "xenv_" + env
	if e.plan.localRenames == nil {
		e.plan.localRenames = map[*ast.Node]string{}
	}
	scopeSyms := map[*ast.Symbol]bool{}
	for _, s := range fns {
		m := fnMethod[s]
		e.plan.localRenames[s] = env + "." + m
		e.predeclared[s] = true
		e.hoistedFuncs[s] = true
		if usedAsVal[s] {
			e.liftedValGetter[s] = env + "._fv_" + m + "()"
		}
		if sym := e.c.GetSymbolAtLocation(s.Name()); sym != nil {
			scopeSyms[sym] = true
		}
	}
	for _, pv := range append(append([]*packableVar(nil), capturedPtrs...), capturedScalars...) {
		e.plan.localRenames[pv.decl] = env + "." + pv.fieldName
		if !pv.isParam {
			e.predeclared[pv.decl] = true
		}
		scopeSyms[pv.sym] = true
	}

	fnSigs := make([]signature, len(fns))
	for i, s := range fns {
		savedErase := e.m.eraseTypeParams
		if len(s.TypeParameters()) > 0 {
			e.m.eraseTypeParams = true
		}
		fnSigs[i] = e.signature(s)
		e.m.eraseTypeParams = savedErase
	}

	// Emit package-level struct definition for xenv_<env> (pointer-first, scalars last).
	var structLines []string
	structLines = append(structLines, fmt.Sprintf("type %s struct {", typeName))
	for _, k := range upIndices {
		structLines = append(structLines, fmt.Sprintf("\t%s *%s", upFieldName[k], e.liftedEnvs[k].typeName))
	}
	for i, s := range fns {
		if !usedAsVal[s] {
			continue
		}
		sig := fnSigs[i]
		structLines = append(structLines, fmt.Sprintf("\t_v_%s func(%s)%s", fnMethod[s], strings.Join(sig.types, ", "), retSuffix(sig.ret)))
	}
	for _, pv := range capturedPtrs {
		structLines = append(structLines, fmt.Sprintf("\t%s %s", pv.fieldName, pv.typ))
	}
	for _, pv := range capturedScalars {
		structLines = append(structLines, fmt.Sprintf("\t%s %s", pv.fieldName, pv.typ))
	}
	structLines = append(structLines, "}")
	e.pkgLines = append(e.pkgLines, structLines...)

	// Emit lazy method-value getters for functions used as first-class values.
	for i, s := range fns {
		if !usedAsVal[s] {
			continue
		}
		m := fnMethod[s]
		sig := fnSigs[i]
		ft := fmt.Sprintf("func(%s)%s", strings.Join(sig.types, ", "), retSuffix(sig.ret))
		e.pkgLines = append(e.pkgLines,
			fmt.Sprintf("func (e *%s) _fv_%s() %s {", typeName, m, ft),
			fmt.Sprintf("\tif e._v_%s == nil {", m),
			fmt.Sprintf("\t\te._v_%s = e.%s", m, m),
			"\t}",
			fmt.Sprintf("\treturn e._v_%s", m),
			"}",
		)
	}

	// Push this lifted env scope so methods (and any nested lifted envs inside
	// them, plus the rest of block) know about it.
	scope := &liftedEnvScope{varName: env, typeName: typeName, syms: scopeSyms}
	e.liftedEnvs = append(e.liftedEnvs, scope)

	// Emit each lifted function as a package-level method on *xenv_<env>.
	savedLines, savedIndent := e.lines, e.indent
	for i, s := range fns {
		e.lines = nil
		e.indent = 0
		savedErase := e.m.eraseTypeParams
		if len(s.TypeParameters()) > 0 {
			e.m.eraseTypeParams = true
		}
		sig := fnSigs[i]
		e.line("func (%s *%s) %s(%s)%s {", env, typeName, fnMethod[s], sig.params, retSuffix(sig.ret))
		if upMap := fnUpNeeded[s]; len(upMap) > 0 {
			var ks []int
			for k := range upMap {
				ks = append(ks, k)
			}
			sort.Ints(ks)
			e.indent++
			for _, k := range ks {
				e.line("%s := %s.%s", e.liftedEnvs[k].varName, env, upFieldName[k])
			}
			e.indent--
		}
		e.emitFuncBody(s, s.Body(), sig)
		e.line("}")
		e.m.eraseTypeParams = savedErase
		e.pkgLines = append(e.pkgLines, e.lines...)
	}
	e.lines, e.indent = savedLines, savedIndent

	// Emit the env initialization in the enclosing block.
	var inits []string
	for _, k := range upIndices {
		inits = append(inits, fmt.Sprintf("%s: %s", upFieldName[k], e.liftedEnvs[k].varName))
	}
	for _, pv := range capturedParams {
		inits = append(inits, fmt.Sprintf("%s: %s", pv.fieldName, pv.goOrigName))
	}
	if len(inits) == 0 {
		e.line("%s := &%s{}", env, typeName)
	} else {
		e.line("%s := &%s{%s}", env, typeName, strings.Join(inits, ", "))
	}
	e.line("_ = %s", env)

	pop := func() {
		e.liftedEnvs = e.liftedEnvs[:len(e.liftedEnvs)-1]
	}
	return pop, true
}

// isDirectCallCallee reports whether identifier n is the direct callee of a
// non-optional CallExpression (`fn(...)`), where a Go method call expression
// `env.fn(...)` can be emitted directly without allocating a method value.
func isDirectCallCallee(n *ast.Node) bool {
	cur := n
	for cur.Parent != nil && ast.IsParenthesizedExpression(cur.Parent) {
		cur = cur.Parent
	}
	p := cur.Parent
	if p == nil || !ast.IsCallExpression(p) {
		return false
	}
	ce := p.AsCallExpression()
	return ce.QuestionDotToken == nil && ce.Expression == cur
}

func skipTypeSubtree(n *ast.Node) bool {
	if n == nil {
		return true
	}
	if ast.IsTypeNode(n) {
		return true
	}
	switch n.Kind {
	case ast.KindInterfaceDeclaration, ast.KindTypeAliasDeclaration, ast.KindTypeParameter:
		return true
	}
	return false
}

// isValueIdentPos reports whether identifier n is in a runtime value position
// (excluding property names, binding keys, labels, and declaration names).
func isValueIdentPos(n *ast.Node) bool {
	p := n.Parent
	if p == nil {
		return false
	}
	switch p.Kind {
	case ast.KindPropertyAccessExpression:
		return p.Name() != n
	case ast.KindPropertyAssignment:
		return p.Name() != n
	case ast.KindShorthandPropertyAssignment:
		return true
	case ast.KindMethodDeclaration, ast.KindGetAccessor, ast.KindSetAccessor,
		ast.KindPropertyDeclaration, ast.KindPropertySignature, ast.KindMethodSignature,
		ast.KindEnumMember, ast.KindImportSpecifier, ast.KindExportSpecifier,
		ast.KindLabeledStatement, ast.KindBreakStatement, ast.KindContinueStatement,
		ast.KindFunctionDeclaration, ast.KindClassDeclaration, ast.KindEnumDeclaration,
		ast.KindModuleDeclaration, ast.KindVariableDeclaration, ast.KindParameter:
		return p.Name() != n
	case ast.KindBindingElement:
		be := p.AsBindingElement()
		return be.PropertyName != n && be.Name() != n
	}
	return true
}

func isWrittenIdent(n *ast.Node) bool {
	cur := n
	for cur.Parent != nil && ast.IsParenthesizedExpression(cur.Parent) {
		cur = cur.Parent
	}
	p := cur.Parent
	if p == nil {
		return false
	}
	switch p.Kind {
	case ast.KindBinaryExpression:
		be := p.AsBinaryExpression()
		return be.Left == cur && ast.IsAssignmentOperator(be.OperatorToken.Kind)
	case ast.KindPrefixUnaryExpression:
		op := p.AsPrefixUnaryExpression().Operator
		return op == ast.KindPlusPlusToken || op == ast.KindMinusMinusToken
	case ast.KindPostfixUnaryExpression:
		op := p.AsPostfixUnaryExpression().Operator
		return op == ast.KindPlusPlusToken || op == ast.KindMinusMinusToken
	case ast.KindForInStatement:
		return p.AsForInOrOfStatement().Initializer == cur
	case ast.KindForOfStatement:
		return p.AsForInOrOfStatement().Initializer == cur
	}
	return false
}

func isDescendantOf(node, anc *ast.Node) bool {
	for cur := node; cur != nil; cur = cur.Parent {
		if cur == anc {
			return true
		}
	}
	return false
}

func isAmbientOrFileScope(decl *ast.Node) bool {
	if decl == nil {
		return true
	}
	if ast.IsSourceFile(decl) || ast.IsImportClause(decl) || ast.IsNamespaceImport(decl) || ast.IsImportSpecifier(decl) {
		return true
	}
	if ast.HasSyntacticModifier(decl, ast.ModifierFlagsAmbient) {
		return true
	}
	for p := decl.Parent; p != nil; p = p.Parent {
		if ast.IsSourceFile(p) {
			return true
		}
		if ast.IsFunctionLike(p) || ast.IsBlock(p) {
			return false
		}
	}
	return false
}

func (e *Emitter) inGenericFunc(n *ast.Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if (ast.IsFunctionLike(p) || ast.IsClassLike(p)) && len(p.TypeParameters()) > 0 && e.keepsGoGenerics(p) {
			return true
		}
	}
	return false
}

func containsNestedFunc(root *ast.Node) bool {
	found := false
	var walk func(n *ast.Node) bool
	walk = func(n *ast.Node) bool {
		if found || skipTypeSubtree(n) {
			return found
		}
		if ast.IsFunctionLike(n) || ast.IsClassLike(n) {
			found = true
			return true
		}
		return n.ForEachChild(walk)
	}
	walk(root)
	return found
}
