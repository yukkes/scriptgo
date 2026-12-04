package emit

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
)

// Names for the Go structs of anonymous object types. An anonymous type is
// named after where it is first written: the return type of parseSpec is
// ParseSpecResult, the options parameter of load is LoadOptions, the
// settings property of interface Config is ConfigSettings. A type written
// nowhere nameable keeps a numbered name (Obj12).

// anonTypeName is the Go name for the anonymous object type t: its context
// name when free, else prefix followed by a sequence number.
func (p *Plan) anonTypeName(t *checker.Type, prefix string) string {
	if base := p.contextTypeName(t); base != "" {
		name := base
		for i := 2; p.usedNames[name] || p.reservedTypeName(name); i++ {
			name = fmt.Sprintf("%s%d", base, i)
		}
		p.usedNames[name] = true
		return name
	}
	p.anonSeq++
	name := fmt.Sprintf("%s%d", prefix, p.anonSeq)
	for p.usedNames[name] {
		p.anonSeq++
		name = fmt.Sprintf("%s%d", prefix, p.anonSeq)
	}
	p.usedNames[name] = true
	return name
}

// reservedTypeName reports a name a named type of the program (interface,
// type alias, class, enum) takes or may take later: an anonymous type does
// not claim it first.
func (p *Plan) reservedTypeName(name string) bool {
	if p.typeNames == nil {
		p.typeNames = map[string]bool{}
		for _, m := range p.Modules {
			var visit func(n *ast.Node) bool
			visit = func(n *ast.Node) bool {
				switch {
				case ast.IsInterfaceDeclaration(n), ast.IsTypeAliasDeclaration(n), ast.IsClassDeclaration(n), ast.IsEnumDeclaration(n):
					if nm := n.Name(); nm != nil {
						p.typeNames[GoExportName(nm.Text())] = true
						p.typeNames[GoName(nm.Text())] = true
					}
				}
				n.ForEachChild(visit)
				return false
			}
			m.File.AsNode().ForEachChild(visit)
		}
	}
	return p.typeNames[name]
}

// contextTypeName is the name of t from where its declaration is written,
// or "".
func (p *Plan) contextTypeName(t *checker.Type) string {
	s := t.Symbol()
	if s == nil || len(s.Declarations) == 0 {
		return ""
	}
	parts := contextNameParts(s.Declarations[0], 0)
	if len(parts) == 0 {
		return ""
	}
	var b strings.Builder
	for _, part := range parts {
		part = namePart(part)
		if part == "" {
			return ""
		}
		b.WriteString(GoExportName(part))
	}
	name := b.String()
	if name == "" || !unicode.IsUpper(rune(name[0])) || len(name) > 60 {
		return ""
	}
	return name
}

// contextNameParts names node (a type literal or object literal) from its
// surroundings, outermost part first; nil when they give no name.
func contextNameParts(n *ast.Node, depth int) []string {
	if n == nil || depth > 4 {
		return nil
	}
	par := n.Parent
	if par == nil {
		return nil
	}
	switch {
	case ast.IsUnionTypeNode(par):
		if tag := uniqueUnionVariantTag(n, par); tag != "" {
			return appendPart(contextNameParts(par, depth+1), tag)
		}
		return contextNameParts(par, depth+1)
	// Through wrappers: (T), T[], T | null, Promise<T>, x as T, (expr).
	case ast.IsParenthesizedTypeNode(par), ast.IsTypeReferenceNode(par),
		ast.IsParenthesizedExpression(par), ast.IsAsExpression(par) || ast.IsSatisfiesExpression(par):
		return contextNameParts(par, depth+1)
	case ast.IsArrayTypeNode(par), ast.IsArrayLiteralExpression(par):
		return appendPart(contextNameParts(par, depth+1), "Item")
	case ast.IsPropertySignatureDeclaration(par) || ast.IsPropertyDeclaration(par) || ast.IsPropertyAssignment(par):
		name := propertyNameText(par.Name())
		if name == "" {
			return nil
		}
		return appendPart(ownerNameParts(par.Parent, depth+1), name)
	case ast.IsParameterDeclaration(par) && par.Type() == n:
		if !ast.IsIdentifier(par.Name()) {
			return appendPart(functionNameParts(par.Parent, depth+1), "Args")
		}
		return appendPart(functionNameParts(par.Parent, depth+1), par.Name().Text())
	case ast.IsVariableDeclaration(par):
		if !ast.IsIdentifier(par.Name()) {
			return nil
		}
		// A local variable is named within its function (LoadOpts, not Opts).
		for f := par.Parent; f != nil; f = f.Parent {
			if ast.IsFunctionLike(f) {
				if fn := functionNameParts(f, depth+1); len(fn) > 0 {
					return append(fn, par.Name().Text())
				}
				break
			}
		}
		return []string{par.Name().Text()}
	case ast.IsTypeAliasDeclaration(par):
		return []string{par.Name().Text()}
	case ast.IsReturnStatement(par):
		for f := par.Parent; f != nil; f = f.Parent {
			if ast.IsFunctionLike(f) {
				return appendPart(functionNameParts(f, depth+1), "Result")
			}
		}
		return nil
	case ast.IsFunctionLike(par) && (par.Type() == n || par.Body() == n):
		// The declared return type, or an arrow function's expression body.
		return appendPart(functionNameParts(par, depth+1), "Result")
	}
	return nil
}

// uniqueUnionVariantTag returns the string-literal discriminant value of a
// TypeLiteralNode inside a UnionTypeNode when no sibling variant shares the
// exact same set of property names (so the struct won't be shared across
// differently tagged variants).
func uniqueUnionVariantTag(n, union *ast.Node) string {
	if !ast.IsTypeLiteralNode(n) {
		return ""
	}
	tag, sig := typeLiteralTagAndSig(n)
	if tag == "" {
		return ""
	}
	for _, member := range union.AsUnionTypeNode().Types.Nodes {
		if member == n || !ast.IsTypeLiteralNode(member) {
			continue
		}
		_, otherSig := typeLiteralTagAndSig(member)
		if otherSig == sig {
			return ""
		}
	}
	return tag
}

func typeLiteralTagAndSig(n *ast.Node) (tag string, sig string) {
	members := n.AsTypeLiteralNode().Members.Nodes
	names := make([]string, 0, len(members))
	for _, m := range members {
		if !ast.IsPropertySignatureDeclaration(m) {
			return "", ""
		}
		pname := propertyNameText(m.Name())
		if pname == "" {
			return "", ""
		}
		names = append(names, pname)
		switch pname {
		case "type", "kind", "role", "status", "action", "event", "op", "tag", "mode":
			if tag == "" {
				if mt := m.Type(); mt != nil && ast.IsLiteralTypeNode(mt) {
					if lit := mt.AsLiteralTypeNode().Literal; lit != nil && ast.IsStringLiteral(lit) {
						val := lit.Text()
						if len(val) > 0 && len(val) <= 32 {
							tag = val
						}
					}
				}
			}
		}
	}
	return tag, strings.Join(names, "\x00")
}

// ownerNameParts names the type or object a property belongs to.
func ownerNameParts(owner *ast.Node, depth int) []string {
	switch {
	case owner == nil:
		return nil
	case ast.IsInterfaceDeclaration(owner), ast.IsClassDeclaration(owner):
		if owner.Name() != nil {
			return []string{owner.Name().Text()}
		}
		return nil
	case ast.IsTypeLiteralNode(owner), ast.IsObjectLiteralExpression(owner):
		return contextNameParts(owner, depth)
	}
	return nil
}

// functionNameParts names a function: its own name, or the variable or
// property it is assigned to, with the class for a method.
func functionNameParts(f *ast.Node, depth int) []string {
	if f == nil || depth > 4 {
		return nil
	}
	switch {
	case ast.IsMethodDeclaration(f) || ast.IsGetAccessorDeclaration(f) || ast.IsSetAccessorDeclaration(f):
		name := propertyNameText(f.Name())
		if name == "" {
			return nil
		}
		if c := f.Parent; c != nil && ast.IsClassDeclaration(c) && c.Name() != nil {
			return []string{c.Name().Text(), name}
		}
		return ownerAndName(f.Parent, name, depth)
	case ast.IsConstructorDeclaration(f):
		if c := f.Parent; c != nil && ast.IsClassDeclaration(c) && c.Name() != nil {
			return []string{c.Name().Text()}
		}
		return nil
	case ast.IsFunctionDeclaration(f) || ast.IsFunctionExpression(f):
		if f.Name() != nil {
			return []string{f.Name().Text()}
		}
	}
	// An unnamed function expression or arrow function: what it is assigned to.
	par := f.Parent
	for par != nil && (ast.IsParenthesizedExpression(par) || ast.IsAsExpression(par)) {
		par = par.Parent
	}
	switch {
	case par == nil:
		return nil
	case ast.IsVariableDeclaration(par) && ast.IsIdentifier(par.Name()):
		return []string{par.Name().Text()}
	case ast.IsPropertyAssignment(par) || ast.IsPropertyDeclaration(par):
		name := propertyNameText(par.Name())
		if name == "" {
			return nil
		}
		if ast.IsPropertyDeclaration(par) && par.Parent != nil && ast.IsClassDeclaration(par.Parent) && par.Parent.Name() != nil {
			return []string{par.Parent.Name().Text(), name}
		}
		return ownerAndName(par.Parent, name, depth)
	}
	return nil
}

func ownerAndName(owner *ast.Node, name string, depth int) []string {
	if parts := ownerNameParts(owner, depth+1); len(parts) > 0 {
		return append(parts, name)
	}
	return []string{name}
}

func propertyNameText(n *ast.Node) string {
	if n == nil {
		return ""
	}
	if ast.IsIdentifier(n) || ast.IsStringLiteral(n) || ast.IsPrivateIdentifier(n) {
		return strings.TrimPrefix(n.Text(), "#")
	}
	return ""
}

func appendPart(parts []string, part string) []string {
	if len(parts) == 0 {
		return nil
	}
	return append(parts, part)
}

// namePart turns a source name into a part of a Go type name: leading
// underscores and # dropped, SCREAMING_SNAKE_CASE and snake_case to
// CamelCase.
func namePart(s string) string {
	s = strings.TrimLeft(s, "_#$")
	sep := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }
	if strings.IndexFunc(s, sep) < 0 && strings.ToUpper(s) != s {
		return s
	}
	var b strings.Builder
	for _, w := range strings.FieldsFunc(s, sep) {
		lw := strings.ToLower(w)
		if strings.ToUpper(w) != w {
			lw = w // already mixed case
		}
		b.WriteString(strings.ToUpper(lw[:1]) + lw[1:])
	}
	return b.String()
}
