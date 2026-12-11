package emit

import (
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/scanner"
)

func (e *Emitter) arrayLiteral(n *ast.Node) expr {
	elements := n.AsArrayLiteralExpression().Elements.Nodes
	t := e.goTypeOf(n)
	if ctx := e.contextualGoType(n); hasPrefix(ctx, "*rt.Array[") && (len(elements) == 0 || ctx != "*rt.Array["+Dyn+"]" || !hasPrefix(t, "*rt.Array[")) {
		t = ctx
	}
	if !hasPrefix(t, "*rt.Array[") {
		e.fail(n, "array literal of type "+t)
	}
	el := t[len("*rt.Array[") : len(t)-1]
	var items, parts, holeIdxs []string
	spread := false
	flush := func() {
		if len(items) > 0 {
			parts = append(parts, "[]"+el+"{"+strings.Join(items, ", ")+"}")
			items = nil
		}
	}
	for i, x := range elements {
		if x.Kind == ast.KindOmittedExpression {
			items = append(items, zeroOf(el))
			holeIdxs = append(holeIdxs, strconv.Itoa(i))
			continue
		}
		if !ast.IsSpreadElement(x) {
			items = append(items, e.coerce(e.expr(x), el, x))
			continue
		}
		spread = true
		flush()
		src := e.expr(x.Expression())
		switch {
		case src.t == t:
			parts = append(parts, src.c+".Dense()")
		case src.t == "*rt.OrderedSet["+el+"]":
			parts = append(parts, src.c+".Values()")
		case src.t == "*rt.Iter["+el+"]":
			parts = append(parts, src.c+".Values()")
		case src.t == "*rt.Generator["+el+"]":
			parts = append(parts, src.c+".ToArray().Items")
		case src.t == "*rt.Segments" && el == "*rt.SegmentData":
			parts = append(parts, src.c+".Items")
		case src.t == "*rt.Segments" && el == Dyn:
			parts = append(parts, "rt.ToValues("+src.c+".Items)")
		case src.t == "string" && el == "string":
			parts = append(parts, "rt.StrChars("+src.c+")")
		case src.t == "string" && el == Dyn:
			parts = append(parts, "rt.ToValues(rt.StrChars("+src.c+"))")
		case src.t == Dyn || hasPrefix(src.t, "*rt.Array[") || hasPrefix(src.t, "*rt.OrderedSet[") || hasPrefix(src.t, "*rt.OrderedMap[") || hasPrefix(src.t, "*rt.Iter[") || src.t == "*rt.Bytes":
			parts = append(parts, "rt.IterToSlice("+src.c+", "+dynConvFunc(e.coerce(expr{c: "_v", t: Dyn}, el, x), el)+")")
		default:
			e.fail(x, "spread of "+src.t+" into "+t)
		}
	}
	if !spread {
		if len(holeIdxs) > 0 {
			return expr{c: "rt.NewArrayHoles([]" + el + "{" + strings.Join(items, ", ") + "}, " + strings.Join(holeIdxs, ", ") + ")", t: t}
		}
		return expr{c: e.newArrayCall(el, items), t: t}
	}
	flush()
	if len(parts) > 0 {
		return expr{c: "rt.Concat(" + strings.Join(parts, ", ") + ")", t: t}
	}
	return expr{c: "rt.Concat[" + el + "](" + strings.Join(parts, ", ") + ")", t: t}
}

func isInsideSpreadAssignment(n *ast.Node) bool {
	for cur := n.Parent; cur != nil; cur = cur.Parent {
		switch {
		case ast.IsSpreadAssignment(cur):
			return true
		case ast.IsParenthesizedExpression(cur), ast.IsConditionalExpression(cur),
			ast.IsBinaryExpression(cur):
			continue
		default:
			return false
		}
	}
	return false
}

func (e *Emitter) objectLiteral(n *ast.Node) expr {
	if isInsideSpreadAssignment(n) || hasAccessors(n) {
		return e.dynamicObjectLiteral(n)
	}
	ctxType := e.c.GetContextualType(n, checker.ContextFlagsNone)
	if ctxType != nil && ctxType.Flags()&(checker.TypeFlagsAny|checker.TypeFlagsUnknown) != 0 {
		return e.dynamicObjectLiteral(n)
	}
	t := e.goTypeOf(n)
	ctx := e.contextualGoType(n)
	if ctx == Dyn && ctxType != nil {
		// A literal for a union of object types the plan has no union for
		// (`let b: TextContent | ThinkingContent | null`) is built as the
		// variant its tag names, so later conversions to a wider union
		// keep this same object rather than copy it.
		if st := e.taggedVariantLiteral(n, ctxType); st != nil {
			return e.structLiteral(n, st)
		}
		// A literal stored in a dynamic slot (an npm-declared or erased
		// type) stays a dynamic object: code may add properties to it later.
		return e.dynamicObjectLiteral(n)
	}
	if u := e.plan.unionOf(ctx); u != nil {
		if st := e.matchUnionVariant(n, u); st != nil {
			return e.structLiteral(n, st)
		}
	}
	if hasPrefix(ctx, "*rt.Record[") {
		t = ctx
	} else if e.plan.structOf(ctx) != nil {
		t = ctx
	}
	if hasPrefix(t, "*rt.Record[") {
		return e.recordLiteral(n, t)
	}
	if st := e.plan.structOf(t); st != nil {
		return e.structLiteral(n, st)
	}
	return e.dynamicObjectLiteral(n)
}

func (e *Emitter) taggedVariantLiteral(n *ast.Node, ctxType *checker.Type) *structInfo {
	if ctxType.Flags()&checker.TypeFlagsUnion == 0 {
		return nil
	}
	// Fast path: every non-nullish branch is a struct participating in a local union.
	allStructs := true
	var found *structInfo
	for _, m := range ctxType.Types() {
		if m.Flags()&(checker.TypeFlagsNull|checker.TypeFlagsUndefined) != 0 {
			continue
		}
		st := e.plan.structOf(e.m.goType(m))
		if st == nil {
			allStructs = false
			break
		}
		for _, u := range e.plan.structUnions[st.name] {
			if v := e.matchUnionVariant(n, u); v == st {
				if found != nil && found != st {
					found = nil
					allStructs = false
					break
				}
				found = st
			}
		}
	}
	if allStructs && found != nil {
		return found
	}

	// Fallback for unions that cannot form a single local unionInfo (e.g., cross-package
	// unions like AgentMessage): match a string-literal discriminant property directly
	// against the TypeScript union branches, provided every literal property belongs to
	// the uniquely matched struct.
	props := n.AsObjectLiteralExpression().Properties.Nodes
	var litTags [][2]string
	var propNames []string
	for _, p := range props {
		switch {
		case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
			k := p.Name().Text()
			propNames = append(propNames, k)
			init := p.Initializer()
			if ast.IsStringLiteral(init) || init.Kind == ast.KindNoSubstitutionTemplateLiteral {
				litTags = append(litTags, [2]string{k, init.Text()})
			}
		case ast.IsShorthandPropertyAssignment(p):
			propNames = append(propNames, p.Name().Text())
		default:
			return nil
		}
	}
	if len(litTags) == 0 {
		return nil
	}
	for _, tag := range litTags {
		tagProp, tagVal := tag[0], tag[1]
		var matched *checker.Type
		usable := true
		for _, m := range ctxType.Types() {
			if m.Flags()&(checker.TypeFlagsNull|checker.TypeFlagsUndefined) != 0 {
				continue
			}
			prop := e.c.GetPropertyOfType(m, tagProp)
			if prop == nil {
				// Non-object primitives cannot match an object literal; any object
				// branch without this discriminant makes the tag ambiguous.
				if m.Flags()&(checker.TypeFlagsObject|checker.TypeFlagsIntersection|checker.TypeFlagsAny|checker.TypeFlagsUnknown) != 0 {
					usable = false
					break
				}
				continue
			}
			pt := e.c.GetTypeOfSymbol(prop)
			if pt == nil {
				usable = false
				break
			}
			matchesVal, isLit := matchStringLiteralType(pt, tagVal)
			if !isLit {
				usable = false
				break
			}
			if matchesVal {
				if matched != nil {
					usable = false
					break
				}
				matched = m
			}
		}
		if !usable || matched == nil {
			continue
		}
		st := e.plan.structOf(e.m.goType(matched))
		if st == nil {
			continue
		}
		foreign := strings.Contains(st.name, ".")
		allFieldsPresent := true
		for _, k := range propNames {
			f, ok := st.fieldMap[k]
			if !ok || (foreign && (len(f.goName) == 0 || f.goName[0] < 'A' || f.goName[0] > 'Z')) {
				allFieldsPresent = false
				break
			}
		}
		if allFieldsPresent {
			return st
		}
	}
	return nil
}

// matchStringLiteralType checks whether t is a string literal (or union of string literals)
// and reports whether one of its literal values equals want.
func matchStringLiteralType(t *checker.Type, want string) (matches bool, allStringLiterals bool) {
	if t.IsStringLiteral() {
		s, ok := t.AsLiteralType().Value().(string)
		return ok && s == want, ok
	}
	if t.Flags()&checker.TypeFlagsUnion != 0 {
		for _, m := range t.Types() {
			if !m.IsStringLiteral() {
				return false, false
			}
			s, ok := m.AsLiteralType().Value().(string)
			if !ok {
				return false, false
			}
			if s == want {
				matches = true
			}
		}
		return matches, true
	}
	return false, false
}

func (e *Emitter) matchUnionVariant(n *ast.Node, u *unionInfo) *structInfo {
	for _, p := range n.AsObjectLiteralExpression().Properties.Nodes {
		if ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())) && p.Name().Text() == u.tagProp {
			init := p.Initializer()
			if ast.IsStringLiteral(init) || init.Kind == ast.KindNoSubstitutionTemplateLiteral {
				return u.variants[init.Text()]
			}
		}
	}
	return nil
}

func (e *Emitter) dynamicObjectLiteral(n *ast.Node) expr {
	props := n.AsObjectLiteralExpression().Properties.Nodes
	hasSpread := false
	for _, p := range props {
		if ast.IsSpreadAssignment(p) {
			hasSpread = true
			break
		}
	}
	if !hasSpread {
		// Methods that use this refer to the object being built.
		selfName := ""
		for _, p := range props {
			if (ast.IsMethodDeclaration(p) || ast.IsGetAccessorDeclaration(p) || ast.IsSetAccessorDeclaration(p)) && usesObjectThis(p) {
				selfName = e.fresh("self")
				e.objThis[n] = selfName
				break
			}
		}
		var parts, accessors []string
		for _, p := range props {
			switch {
			case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
				parts = append(parts, strconv.Quote(p.Name().Text()), e.coerce(e.expr(p.Initializer()), Dyn, p.Initializer()))
			case ast.IsPropertyAssignment(p) && ast.IsComputedPropertyName(p.Name()):
				keyExpr := p.Name().AsComputedPropertyName().Expression
				parts = append(parts, e.propertyKey(keyExpr), e.coerce(e.expr(p.Initializer()), Dyn, p.Initializer()))
			case ast.IsShorthandPropertyAssignment(p):
				parts = append(parts, strconv.Quote(p.Name().Text()), e.coerce(e.identifier(p.Name()), Dyn, p))
			case ast.IsMethodDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
				fn := e.functionLiteral(p, nil)
				parts = append(parts, strconv.Quote(p.Name().Text()), fn.c)
			case ast.IsMethodDeclaration(p) && ast.IsComputedPropertyName(p.Name()):
				keyExpr := p.Name().AsComputedPropertyName().Expression
				fn := e.functionLiteral(p, nil)
				parts = append(parts, e.propertyKey(keyExpr), fn.c)
			case (ast.IsGetAccessorDeclaration(p) || ast.IsSetAccessorDeclaration(p)) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
				accessors = append(accessors, e.accessorDef(p))
			default:
				e.fail(p, "object literal member")
			}
		}
		obj := "rt.NewObject(" + strings.Join(parts, ", ") + ")" + strings.Join(accessors, "")
		if selfName != "" {
			obj = "func() rt.Value { var " + selfName + " rt.Value; " + selfName + " = " + obj + "; return " + selfName + " }()"
		}
		return expr{c: obj, t: Dyn}
	}
	var segments, curKV []string
	flushKV := func() {
		if len(curKV) > 0 {
			segments = append(segments, "rt.NewObject("+strings.Join(curKV, ", ")+")")
			curKV = nil
		}
	}
	for _, p := range props {
		switch {
		case ast.IsSpreadAssignment(p):
			flushKV()
			segments = append(segments, e.coerce(e.expr(p.Expression()), Dyn, p.Expression()))
		case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
			curKV = append(curKV, strconv.Quote(p.Name().Text()), e.coerce(e.expr(p.Initializer()), Dyn, p.Initializer()))
		case ast.IsPropertyAssignment(p) && ast.IsComputedPropertyName(p.Name()):
			keyExpr := p.Name().AsComputedPropertyName().Expression
			curKV = append(curKV, e.propertyKey(keyExpr), e.coerce(e.expr(p.Initializer()), Dyn, p.Initializer()))
		case ast.IsShorthandPropertyAssignment(p):
			curKV = append(curKV, strconv.Quote(p.Name().Text()), e.coerce(e.identifier(p.Name()), Dyn, p))
		case ast.IsMethodDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
			fn := e.functionLiteral(p, nil)
			curKV = append(curKV, strconv.Quote(p.Name().Text()), fn.c)
		case ast.IsGetAccessorDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
			fn := e.functionLiteral(p, nil)
			curKV = append(curKV, strconv.Quote(p.Name().Text()), "("+fn.c+")()")
		case ast.IsSetAccessorDeclaration(p):
			continue
		default:
			e.fail(p, "object literal member")
		}
	}
	flushKV()
	return expr{c: "rt.SpreadObject(" + strings.Join(segments, ", ") + ")", t: Dyn}
}

func (e *Emitter) structLiteral(n *ast.Node, st *structInfo) expr {
	props := n.AsObjectLiteralExpression().Properties.Nodes
	hasSpread := false
	for _, p := range props {
		if ast.IsPropertyAssignment(p) && ast.IsComputedPropertyName(p.Name()) {
			dyn := e.dynamicObjectLiteral(n)
			return expr{c: e.plan.structFromDyn(st) + "(" + dyn.c + ")", t: "*" + st.name}
		}
		if ast.IsSpreadAssignment(p) {
			hasSpread = true
		}
	}
	if !hasSpread {
		selfName := ""
		for _, p := range props {
			if (ast.IsMethodDeclaration(p) || ast.IsGetAccessorDeclaration(p) || ast.IsSetAccessorDeclaration(p)) && usesObjectThis(p) {
				selfName = e.fresh("self")
				e.objThis[n] = selfName
				break
			}
		}
		var keys []string
		for _, p := range props {
			if nm := p.Name(); nm != nil && (ast.IsIdentifier(nm) || ast.IsStringLiteral(nm)) {
				keys = append(keys, nm.Text())
			}
		}
		st.noteLiteralOrder(keys)
		var inits, rest []string
		for _, p := range props {
			var name string
			var val expr
			valNode := p
			switch {
			case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
				name = p.Name().Text()
				valNode = p.Initializer()
				val = e.expr(valNode)
			case ast.IsShorthandPropertyAssignment(p):
				name = p.Name().Text()
				valNode = p.Name()
				val = e.identifier(valNode)
			case ast.IsMethodDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
				name = p.Name().Text()
				val = e.functionLiteral(p, nil)
			case ast.IsGetAccessorDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
				name = p.Name().Text()
				fn := e.functionLiteral(p, nil)
				retT := Dyn
				if r, ok := funcReturnType(fn.t); ok && r != "" {
					retT = r
				}
				val = expr{c: "(" + fn.c + ")()", t: retT}
			case ast.IsSetAccessorDeclaration(p):
				continue
			default:
				e.fail(p, "object literal member")
			}
			f, ok := st.fieldMap[name]
			if !ok {
				// A property the struct does not declare (the literal's type
				// is a sub-interface sharing its family's struct).
				rest = append(rest, strconv.Quote(name), e.coerce(val, Dyn, valNode))
				continue
			}
			v := e.coerce(val, f.typ, valNode)
			if f.keepsUndefined {
				v = "rt.OrUndefined(" + v + ")"
			}
			inits = append(inits, f.goName+": "+v)
		}
		var optHi []string
		for _, k := range keys {
			if f, ok := st.fieldMap[k]; ok && f.optional {
				if st.src == nil && !strings.Contains(st.name, ".") {
					if st.keyTouchConst == nil {
						st.keyTouchConst = map[string]string{}
					}
					cName, ok := st.keyTouchConst[k]
					if !ok {
						cName = "xk_" + localIdent(st.name) + "_" + f.goName
						st.keyTouchConst[k] = cName
					}
					optHi = append(optHi, cName)
				} else {
					optHi = []string{"0xffff"}
					break
				}
			}
		}
		if len(optHi) == 1 {
			inits = append(inits, "X_hi: "+optHi[0])
		} else if len(optHi) > 1 {
			inits = append(inits, "X_hi: max("+strings.Join(optHi, ", ")+")")
		}
		if len(rest) > 0 {
			inits = append(inits, "X_rest: rt.NewObject("+strings.Join(rest, ", ")+")")
		}
		lit := "&" + st.name + "{" + strings.Join(inits, ", ") + "}"
		if selfName != "" {
			delete(e.objThis, n)
			tmp := e.fresh("obj")
			lit = "func() *" + st.name + " { var " + selfName + " rt.Value; " + tmp + " := " + lit + "; " + selfName + " = " + tmp + "; return " + tmp + " }()"
		}
		var fieldKeys []string
		for _, k := range keys {
			if _, ok := st.fieldMap[k]; ok {
				fieldKeys = append(fieldKeys, k)
			}
		}
		if len(fieldKeys) > 1 {
			// The object's keys are in the literal's order (rt/keys.go).
			lit = "rt.WithLit(" + lit + ", " + e.plan.litKeysVar(fieldKeys) + ")"
		}
		return expr{c: lit, t: "*" + st.name}
	}
	// Pure shallow clone of a same-type struct: `{ ...src }` -> `rt.CloneStruct(src, nil)`.
	if len(props) == 1 && ast.IsSpreadAssignment(props[0]) {
		src := e.expr(props[0].Expression())
		if e.plan.structOf(src.t) == st && src.c != "nil" {
			return expr{c: "rt.CloneStruct(" + src.c + ", nil)", t: "*" + st.name}
		}
	}
	o := e.fresh("o")
	kl := e.fresh("k") // the literal's key order (rt.KeyList)
	var stmts []string
	startIdx := 0
	if len(props) > 0 && ast.IsSpreadAssignment(props[0]) {
		src := e.expr(props[0].Expression())
		if e.plan.structOf(src.t) == st && src.c != "nil" {
			stmts = append(stmts, o+" := rt.CloneStruct("+src.c+", &"+kl+")")
			startIdx = 1
		}
	}
	if startIdx == 0 {
		stmts = append(stmts, o+" := &"+st.name+"{}")
	}
	for _, p := range props[startIdx:] {
		switch {
		case ast.IsSpreadAssignment(p):
			src := e.expr(p.Expression())
			sv := e.fresh("s")
			stmts = append(stmts, sv+" := "+src.c)
			// The spread's new properties go after those the object has
			// (rt/keys.go); those its type does not declare go to X_rest.
			start := ""
			end := "; " + kl + ".AddFrom(" + sv + ")"
			if srcSt := e.plan.structOf(src.t); srcSt != nil {
				if srcSt == st && startIdx == 0 && len(stmts) == 2 { // stmts: o := &S{}, s := ...
					// The first spread into the new, empty object, of an object
					// of the same type: a copy. (After an earlier spread it is
					// not: only the properties it has replace the object's.)
					stmts = append(stmts, "if "+sv+" != nil { x := *"+sv+"; x.X_rest = rt.MergeRest(nil, x.X_rest); *"+o+" = x; "+kl+".AddFrom("+sv+") }")
				} else {
					var copies []string
					for _, tf := range st.fields {
						if sf, ok := srcSt.fieldMap[tf.tsName]; ok {
							set := o + "." + tf.goName + " = " + e.plan.convertFieldExpr(sv+"."+sf.goName, sf.typ, tf.typ)
							// An absent optional property is not copied.
							if cond := presentCond(sv+"."+sf.goName, sf); cond != "" {
								set = "if " + cond + " { " + set + " }"
							}
							copies = append(copies, set)
						}
					}
					copies = append(copies, o+".X_rest = rt.MergeRest("+o+".X_rest, rt.UndeclaredProps("+sv+", "+o+"))")
					stmts = append(stmts, "if "+sv+" != nil { "+start+strings.Join(copies, "; ")+end+" }")
				}
			} else {
				var copies []string
				for _, tf := range st.fields {
					raw := "rt.GetProp(" + sv + ", " + strconv.Quote(tf.tsName) + ")"
					copies = append(copies, "if rt.HasProp("+sv+", "+strconv.Quote(tf.tsName)+") { "+o+"."+tf.goName+" = "+e.plan.convertFieldExpr(raw, Dyn, tf.typ)+" }")
				}
				copies = append(copies, o+".X_rest = rt.MergeRest("+o+".X_rest, rt.UndeclaredProps("+sv+", "+o+"))")
				stmts = append(stmts, "if !rt.IsNullish("+sv+") { "+start+strings.Join(copies, "; ")+end+" }")
			}
		case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
			if f, ok := st.fieldMap[p.Name().Text()]; ok {
				v := e.coerce(e.expr(p.Initializer()), f.typ, p.Initializer())
				if f.keepsUndefined {
					v = "rt.OrUndefined(" + v + ")"
				}
				stmts = append(stmts, kl+".Add("+strconv.Quote(f.tsName)+")", o+"."+f.goName+" = "+v)
			} else {
				stmts = append(stmts, o+".X_rest = rt.RestPut("+o+".X_rest, "+strconv.Quote(p.Name().Text())+", "+e.coerce(e.expr(p.Initializer()), Dyn, p.Initializer())+")")
			}
		case ast.IsShorthandPropertyAssignment(p):
			if f, ok := st.fieldMap[p.Name().Text()]; ok {
				v := e.coerce(e.identifier(p.Name()), f.typ, p)
				if f.keepsUndefined {
					v = "rt.OrUndefined(" + v + ")"
				}
				stmts = append(stmts, kl+".Add("+strconv.Quote(f.tsName)+")", o+"."+f.goName+" = "+v)
			} else {
				stmts = append(stmts, o+".X_rest = rt.RestPut("+o+".X_rest, "+strconv.Quote(p.Name().Text())+", "+e.coerce(e.identifier(p.Name()), Dyn, p)+")")
			}
		case ast.IsMethodDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
			if f, ok := st.fieldMap[p.Name().Text()]; ok {
				stmts = append(stmts, o+"."+f.goName+" = "+e.coerce(e.functionLiteral(p, nil), f.typ, p))
			}
		case ast.IsGetAccessorDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
			if f, ok := st.fieldMap[p.Name().Text()]; ok {
				fn := e.functionLiteral(p, nil)
				retT := Dyn
				if r, ok := funcReturnType(fn.t); ok && r != "" {
					retT = r
				}
				stmts = append(stmts, o+"."+f.goName+" = "+e.coerce(expr{c: "(" + fn.c + ")()", t: retT}, f.typ, p))
			}
		case ast.IsSetAccessorDeclaration(p):
			continue
		default:
			e.fail(p, "object literal member")
		}
	}
	stmts = append(stmts, kl+".Apply("+o+")", "return "+o)
	stmts = append([]string{"var " + kl + " rt.KeyList"}, stmts...)
	return expr{c: "func() *" + st.name + " { " + strings.Join(stmts, "; ") + " }()", t: "*" + st.name}
}

func isEmptyArrayLiteral(n *ast.Node) bool {
	for ast.IsParenthesizedExpression(n) {
		n = n.Expression()
	}
	return ast.IsArrayLiteralExpression(n) && len(n.AsArrayLiteralExpression().Elements.Nodes) == 0
}

// functionLiteral translates an arrow function or function expression.
// padTypes, when non-nil, pads missing parameters with the expected Go types
// (e.g. index float64 for array callbacks or reject func(rt.Value) for Promise).
func (e *Emitter) functionLiteral(n *ast.Node, padTypes []string, wantRet ...string) expr {
	if ast.IsFunctionExpression(n) && containsThis(n.Body()) {
		e.fail(n, "function expression using this")
	}
	savedErase := e.m.eraseTypeParams
	if len(n.TypeParameters()) > 0 {
		e.m.eraseTypeParams = true
		defer func() { e.m.eraseTypeParams = savedErase }()
	}
	isAsync := ast.HasSyntacticModifier(n, ast.ModifierFlagsAsync)
	sig := e.signature(n)
	origRet := sig.ret
	if len(wantRet) > 0 {
		sig.ret = wantRet[0]
	}
	var overriddenParams []*ast.Node
	if padTypes != nil {
		nParams := n.Parameters()
		rebuilt := false
		for i := 0; i < len(nParams) && i < len(padTypes) && i < len(sig.types); i++ {
			if padTypes[i] != "func(...rt.Value)" || sig.types[i] == "func(...rt.Value)" || !hasPrefix(sig.types[i], "func(") {
				continue
			}
			p := nParams[i]
			pd := p.AsParameterDeclaration()
			if ast.IsBindingPattern(p.Name()) || pd.DotDotDotToken != nil || pd.Initializer != nil {
				continue
			}
			if ast.IsIdentifier(p.Name()) && paramHasSpreadCall(n.Body(), p.Name().Text()) {
				continue
			}
			sig.types[i] = "func(...rt.Value)"
			if e.paramTypeOverride == nil {
				e.paramTypeOverride = map[*ast.Node]string{}
			}
			e.paramTypeOverride[p] = "func(...rt.Value)"
			overriddenParams = append(overriddenParams, p)
			rebuilt = true
		}
		if rebuilt {
			parts := make([]string, len(sig.names))
			for i := range sig.names {
				if strings.HasPrefix(sig.types[i], "...") {
					parts[i] = sig.names[i] + "_rest " + sig.types[i]
				} else {
					parts[i] = sig.names[i] + " " + sig.types[i]
				}
			}
			sig.params = strings.Join(parts, ", ")
		}
	}
	if len(overriddenParams) > 0 {
		defer func() {
			for _, p := range overriddenParams {
				delete(e.paramTypeOverride, p)
			}
		}()
	}
	params, types := sig.params, append([]string(nil), sig.types...)
	// A rest parameter takes the extra arguments itself (adaptFunc maps a
	// fixed-arity function type onto it); nothing may follow it.
	if padTypes != nil && !(len(types) > 0 && strings.HasPrefix(types[len(types)-1], "...")) {
		for i := len(sig.names); i < len(padTypes); i++ {
			if params != "" {
				params += ", "
			}
			params += "_ " + padTypes[i]
			types = append(types, padTypes[i])
		}
	}
	saved, indent := e.lines, e.indent
	e.lines, e.indent = nil, 0
	body := n.Body()
	if ast.IsBlock(body) {
		e.emitFuncBody(n, body, sig)
	} else {
		savedTry, savedIters := e.tryStack, e.openIters
		e.tryStack, e.openIters = nil, nil
		if isAsync {
			inner := Dyn
			if hasPrefix(sig.ret, "*rt.Promise[") && strings.HasSuffix(sig.ret, "]") {
				inner = sig.ret[len("*rt.Promise[") : len(sig.ret)-1]
			} else if sig.ret == Dyn && origRet == "*rt.Promise[rt.Void]" {
				inner = "rt.Void"
			}
			e.indent++
			e.paramPrologue(sig)
			ret := "return "
			if sig.ret == "" {
				ret = "_ = "
			}
			if inner == "rt.Void" {
				e.returnType = append(e.returnType, "")
				e.line("%srt.RunAsyncVoid(func() {", ret)
				e.indent++
				e.line("%s", e.asyncVoidResult(body))
				e.indent--
				e.line("})")
			} else {
				e.returnType = append(e.returnType, inner)
				e.line("%srt.RunAsync(func() %s {", ret, inner)
				e.indent++
				e.exprReturn(body, inner)
				e.indent--
				e.line("})")
			}
			e.indent--
			e.returnType = e.returnType[:len(e.returnType)-1]
		} else {
			e.returnType = append(e.returnType, sig.ret)
			e.indent++
			e.paramPrologue(sig)
			if sig.ret == "bool" {
				e.line("return %s", e.condition(body))
			} else if sig.ret != "" {
				e.exprReturn(body, sig.ret)
			} else {
				e.line("%s", e.simpleStatement(body))
			}
			e.indent--
			e.returnType = e.returnType[:len(e.returnType)-1]
		}
		e.tryStack, e.openIters = savedTry, savedIters
	}
	inner := e.lines
	e.lines, e.indent = saved, indent
	pad := strings.Repeat("\t", indent)
	var b strings.Builder
	b.WriteString("func(" + params + ")" + retSuffix(sig.ret) + " {\n")
	for _, l := range inner {
		b.WriteString(pad + l + "\n")
	}
	b.WriteString(pad + "}")
	ft := "func(" + strings.Join(types, ", ") + ")" + retSuffix(sig.ret)
	if ast.IsFunctionExpression(n) && n.Name() != nil && e.selfReferenced(n) {
		// A named function expression calling itself by its name: the name
		// is bound inside the function only.
		name := GoName(n.Name().Text())
		// The name has the function's own type, as references to it see it.
		own := e.goTypeOf(n)
		if own == "" {
			own = ft
		}
		val := e.coerce(expr{c: b.String(), t: ft}, own, n)
		back := e.coerce(expr{c: name, t: own}, ft, n)
		return expr{c: "func() " + ft + " { var " + name + " " + own + "; " + name + " = " + val + "; return " + back + " }()", t: ft}
	}
	return expr{c: b.String(), t: ft}
}

// selfReferenced reports whether named function expression fn refers to
// itself by its name.
func (e *Emitter) selfReferenced(fn *ast.Node) bool {
	sym := fn.Symbol()
	name := fn.Name().Text()
	found := false
	var walk func(n *ast.Node) bool
	walk = func(n *ast.Node) bool {
		if found {
			return true
		}
		if ast.IsIdentifier(n) && n.Text() == name && n != fn.Name() {
			if s := e.c.GetSymbolAtLocation(n); s != nil && s == sym {
				found = true
				return true
			}
		}
		return n.ForEachChild(walk)
	}
	fn.Body().ForEachChild(walk)
	return found
}

func paramHasSpreadCall(root *ast.Node, name string) bool {
	if root == nil {
		return false
	}
	found := false
	var walk func(n *ast.Node) bool
	walk = func(n *ast.Node) bool {
		if found {
			return false
		}
		if ast.IsCallExpression(n) {
			ce := n.AsCallExpression()
			if ast.IsIdentifier(ce.Expression) && ce.Expression.Text() == name && ce.Arguments != nil {
				for _, arg := range ce.Arguments.Nodes {
					if ast.IsSpreadElement(arg) {
						found = true
						return false
					}
				}
			}
		}
		n.ForEachChild(walk)
		return false
	}
	walk(root)
	return found
}

func containsThis(root *ast.Node) bool {
	found := false
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		if found {
			return true
		}
		if n.Kind == ast.KindThisKeyword {
			found = true
			return true
		}
		if ast.IsFunctionDeclaration(n) || ast.IsFunctionExpression(n) {
			return false
		}
		n.ForEachChild(visit)
		return false
	}
	root.ForEachChild(visit)
	return found
}

// recordLiteral builds a dictionary record from an object literal.
func (e *Emitter) recordLiteral(n *ast.Node, t string) expr {
	v := t[len("*rt.Record[") : len(t)-1]
	props := n.AsObjectLiteralExpression().Properties.Nodes
	hasSpread := false
	for _, p := range props {
		if ast.IsSpreadAssignment(p) {
			hasSpread = true
			break
		}
	}
	if !hasSpread {
		var keys, values []string
		for _, p := range props {
			switch {
			case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
				keys = append(keys, strconv.Quote(p.Name().Text()))
				values = append(values, e.coerce(e.expr(p.Initializer()), v, p.Initializer()))
			case ast.IsPropertyAssignment(p) && ast.IsComputedPropertyName(p.Name()):
				keyExpr := p.Name().AsComputedPropertyName().Expression
				keys = append(keys, e.coerce(e.expr(keyExpr), "string", keyExpr))
				values = append(values, e.coerce(e.expr(p.Initializer()), v, p.Initializer()))
			case ast.IsShorthandPropertyAssignment(p):
				keys = append(keys, strconv.Quote(p.Name().Text()))
				values = append(values, e.coerce(e.identifier(p.Name()), v, p))
			default:
				e.fail(p, "record literal member")
			}
		}
		return expr{c: "rt.NewRecord([]string{" + strings.Join(keys, ", ") + "}, []" + v + "{" + strings.Join(values, ", ") + "})", t: t}
	}
	var parts, curK, curV []string
	flush := func() {
		if len(curK) > 0 {
			parts = append(parts, "rt.NewRecord([]string{"+strings.Join(curK, ", ")+"}, []"+v+"{"+strings.Join(curV, ", ")+"})")
			curK, curV = nil, nil
		}
	}
	for _, p := range props {
		switch {
		case ast.IsSpreadAssignment(p):
			flush()
			parts = append(parts, e.coerce(e.expr(p.Expression()), t, p.Expression()))
		case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
			curK = append(curK, strconv.Quote(p.Name().Text()))
			curV = append(curV, e.coerce(e.expr(p.Initializer()), v, p.Initializer()))
		case ast.IsPropertyAssignment(p) && ast.IsComputedPropertyName(p.Name()):
			keyExpr := p.Name().AsComputedPropertyName().Expression
			curK = append(curK, e.coerce(e.expr(keyExpr), "string", keyExpr))
			curV = append(curV, e.coerce(e.expr(p.Initializer()), v, p.Initializer()))
		case ast.IsShorthandPropertyAssignment(p):
			curK = append(curK, strconv.Quote(p.Name().Text()))
			curV = append(curV, e.coerce(e.identifier(p.Name()), v, p))
		default:
			e.fail(p, "record literal member")
		}
	}
	flush()
	if len(parts) > 0 {
		return expr{c: "rt.SpreadRecord(" + strings.Join(parts, ", ") + ")", t: t}
	}
	return expr{c: "rt.SpreadRecord[" + v + "](" + strings.Join(parts, ", ") + ")", t: t}
}

// templateRaw is the raw text of a template part, as the source spells it
// (String.raw and a tag's strings.raw): the text between ` or } and ` or
// ${, with line endings normalized to \n.
func (e *Emitter) templateRaw(n *ast.Node) string {
	src := scanner.GetSourceTextOfNodeFromSourceFile(ast.GetSourceFileOfNode(n), n, false)
	src = strings.TrimPrefix(src, "`")
	src = strings.TrimPrefix(src, "}")
	if strings.HasSuffix(src, "${") {
		src = src[:len(src)-2]
	} else {
		src = strings.TrimSuffix(src, "`")
	}
	return strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
}

func (e *Emitter) taggedTemplate(n *ast.Node) expr {
	tt := n.AsTaggedTemplateExpression()
	var parts, rawParts []string
	var exprArgs []*ast.Node
	if tt.Template.Kind == ast.KindNoSubstitutionTemplateLiteral {
		parts = append(parts, strconv.Quote(tt.Template.Text()))
		rawParts = append(rawParts, strconv.Quote(e.templateRaw(tt.Template)))
	} else if ast.IsTemplateExpression(tt.Template) {
		te := tt.Template.AsTemplateExpression()
		parts = append(parts, strconv.Quote(te.Head.Text()))
		rawParts = append(rawParts, strconv.Quote(e.templateRaw(te.Head)))
		for _, span := range te.TemplateSpans.Nodes {
			sp := span.AsTemplateSpan()
			exprArgs = append(exprArgs, sp.Expression)
			parts = append(parts, strconv.Quote(sp.Literal.Text()))
			rawParts = append(rawParts, strconv.Quote(e.templateRaw(sp.Literal)))
		}
	} else {
		e.fail(n, "tagged template")
	}
	if ast.IsPropertyAccessExpression(tt.Tag) && tt.Tag.Name().Text() == "raw" {
		if id, lib := e.libIdentifier(tt.Tag.Expression()); lib && id == "String" {
			var vals []string
			for _, a := range exprArgs {
				vals = append(vals, e.coerce(e.expr(a), Dyn, a))
			}
			tmpl := "rt.NewArray[string](" + strings.Join(rawParts, ", ") + ")"
			if len(vals) > 0 {
				return expr{c: "rt.StringRaw(" + tmpl + ", " + strings.Join(vals, ", ") + ")", t: "string"}
			}
			return expr{c: "rt.StringRaw(" + tmpl + ")", t: "string"}
		}
	}
	tag := e.expr(tt.Tag)
	if !hasPrefix(tag.t, "func(") {
		e.fail(n, "tagged template with tag of type "+tag.t)
	}
	sig := e.c.GetResolvedSignature(n)
	if sig == nil {
		e.fail(n, "unresolved tagged template")
	}
	callArgs := []string{"rt.NewArray[string](" + strings.Join(parts, ", ") + ")"}
	params := sig.Parameters()
	for i := 1; i < len(params); i++ {
		decl := params[i].ValueDeclaration
		if decl != nil && ast.IsParameterDeclaration(decl) && decl.AsParameterDeclaration().DotDotDotToken != nil {
			t := e.paramType(decl)
			el := t[len("*rt.Array[") : len(t)-1]
			for _, a := range exprArgs[min(i-1, len(exprArgs)):] {
				callArgs = append(callArgs, e.coerce(e.expr(a), el, a))
			}
			break
		}
		if i-1 < len(exprArgs) {
			t := e.m.goType(e.c.GetTypeOfSymbol(params[i]))
			if t == "" {
				t = Dyn
			}
			callArgs = append(callArgs, e.coerce(e.expr(exprArgs[i-1]), t, exprArgs[i-1]))
		}
	}
	return expr{c: tag.c + "(" + strings.Join(callArgs, ", ") + ")", t: e.goTypeOf(n)}
}

// objectLiteralThis returns the object literal whose method binds the this
// keyword n, or nil when this belongs to a class or function.
func objectLiteralThis(n *ast.Node) *ast.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		switch {
		case ast.IsArrowFunction(p):
			continue
		case ast.IsMethodDeclaration(p) || ast.IsGetAccessorDeclaration(p) || ast.IsSetAccessorDeclaration(p):
			if p.Parent != nil && ast.IsObjectLiteralExpression(p.Parent) {
				return p.Parent
			}
			return nil
		case ast.IsFunctionLike(p) || ast.IsClassLike(p):
			return nil
		}
	}
	return nil
}

// usesObjectThis reports whether an object literal member uses this.
func usesObjectThis(member *ast.Node) bool {
	found := false
	var visit func(x *ast.Node) bool
	visit = func(x *ast.Node) bool {
		if found {
			return true
		}
		if x.Kind == ast.KindThisKeyword && objectLiteralThis(x) == member.Parent {
			found = true
			return true
		}
		x.ForEachChild(visit)
		return found
	}
	member.ForEachChild(visit)
	return found
}

// hasAccessors reports whether an object literal defines get or set accessors.
func hasAccessors(n *ast.Node) bool {
	for _, p := range n.AsObjectLiteralExpression().Properties.Nodes {
		if ast.IsGetAccessorDeclaration(p) || ast.IsSetAccessorDeclaration(p) {
			return true
		}
	}
	return false
}

// accessorDef emits .DefineAccessor(name, get, set) for one accessor of an
// object literal.
func (e *Emitter) accessorDef(p *ast.Node) string {
	name := strconv.Quote(p.Name().Text())
	if ast.IsGetAccessorDeclaration(p) {
		fn := e.functionLiteral(p, nil, Dyn)
		if fn.t == "func() rt.Value" {
			return ".DefineAccessor(" + name + ", " + fn.c + ", nil)"
		}
		retT := Dyn
		if r, ok := funcReturnType(fn.t); ok && r != "" {
			retT = r
		}
		get := "func() rt.Value { return " + e.coerce(expr{c: "(" + fn.c + ")()", t: retT}, Dyn, p) + " }"
		return ".DefineAccessor(" + name + ", " + get + ", nil)"
	}
	if params := p.Parameters(); len(params) == 1 && ast.IsIdentifier(params[0].Name()) && params[0].AsParameterDeclaration().Initializer == nil && p.Body() != nil {
		sig := e.signature(p)
		if len(sig.types) == 1 && len(sig.names) == 1 && sig.ret == "" && len(sig.prologue) == 0 && sig.names[0] != "_v" {
			if sig.types[0] == Dyn {
				fn := e.functionLiteral(p, nil)
				if fn.t == "func(rt.Value)" {
					return ".DefineAccessor(" + name + ", nil, " + fn.c + ")"
				}
			} else if sig.names[0] != "_" {
				saved, indent := e.lines, e.indent
				e.lines, e.indent = nil, 0
				e.indent++
				val := e.coerce(expr{c: "_v", t: Dyn}, sig.types[0], p)
				if e.canShortVarDecl(sig.types[0], expr{c: val, t: sig.types[0]}, val) {
					e.line("%s := %s", sig.names[0], val)
				} else {
					e.line("var %s %s = %s", sig.names[0], sig.types[0], val)
				}
				if e.unused(params[0].Name()) {
					e.line("_ = %s", sig.names[0])
				}
				e.indent--
				e.emitFuncBody(p, p.Body(), sig)
				inner := e.lines
				e.lines, e.indent = saved, indent
				pad := strings.Repeat("\t", indent)
				var b strings.Builder
				b.WriteString("func(_v rt.Value) {\n")
				for _, l := range inner {
					b.WriteString(pad + l + "\n")
				}
				b.WriteString(pad + "}")
				return ".DefineAccessor(" + name + ", nil, " + b.String() + ")"
			}
		}
	}
	fn := e.functionLiteral(p, nil)
	if fn.t == "func(rt.Value)" {
		return ".DefineAccessor(" + name + ", nil, " + fn.c + ")"
	}
	params, _, _ := parseGoFuncSig(fn.t)
	arg := "_v"
	if len(params) > 0 {
		arg = e.coerce(expr{c: "_v", t: Dyn}, params[0], p)
	}
	set := "func(_v rt.Value) { (" + fn.c + ")(" + arg + ") }"
	return ".DefineAccessor(" + name + ", nil, " + set + ")"
}

// presentCond is the Go condition that optional field f, read as x, holds
// a value, or "" when the field is always present.
func presentCond(x string, f structField) string {
	if !f.optional {
		return ""
	}
	if _, ok := isOptType(f.typ); ok {
		return x + ".Ok"
	}
	if nilable(f.typ) {
		return x + " != nil"
	}
	if f.typ == Dyn {
		if f.keepsUndefined {
			return x + " != nil"
		}
		return "!rt.IsUndefined(" + x + ")"
	}
	return ""
}
