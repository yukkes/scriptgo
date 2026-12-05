package emit

import (
	"github.com/microsoft/typescript-go/internal/ast"
)

// Namespaces.
//
// A namespace with runtime values that is declared at the top level of a
// module (or inside such a namespace) is flattened: its declarations become
// top-level Go declarations named <Namespace>_<name> (Parser_parseSourceFile),
// its other statements run where the namespace stands in the module's code,
// and NS.member reads that declaration directly. A namespace used as a value
// (passed around, or merged with a function, class or enum) is not supported.

// flatNamespace reports whether n is a namespace the emitter flattens.
func flatNamespace(n *ast.Node) bool {
	if n == nil || n.Kind != ast.KindModuleDeclaration || !ast.IsIdentifier(n.Name()) || !isInstantiatedModule(n) {
		return false
	}
	for p := n.Parent; p != nil; p = p.Parent {
		switch {
		case ast.IsSourceFile(p):
			return !ast.IsExternalModuleAugmentation(n) && !ast.IsGlobalScopeAugmentation(n)
		case p.Kind == ast.KindModuleBlock:
		case p.Kind == ast.KindModuleDeclaration:
			if !flatNamespace(p) {
				return false
			}
			return true
		default:
			return false
		}
	}
	return false
}

// namespaceMerged reports whether the namespace's symbol also names a class
// or enum, whose value the namespace extends. (A namespace merged with a
// function is flattened: f(...) calls the function, f.member the namespace's
// declaration.)
func namespaceMerged(n *ast.Node) bool {
	s := n.Symbol()
	return s != nil && s.Flags&(ast.SymbolFlagsClass|ast.SymbolFlagsEnum) != 0
}

// flatNamespaceOf is the flattened namespace declaration among s's
// declarations (s may also name a function), or nil.
func flatNamespaceOf(s *ast.Symbol) *ast.Node {
	if s == nil || s.Flags&ast.SymbolFlagsValueModule == 0 {
		return nil
	}
	for _, d := range s.Declarations {
		if isFlatNamespaceDecl(d) && !namespaceMerged(d) {
			return d
		}
	}
	return nil
}

// namespaceBody returns the statements of a (possibly dotted: namespace
// A.B { }) namespace declaration and the Go name prefix of its members.
func namespaceBody(n *ast.Node, prefix string) ([]*ast.Node, string) {
	for {
		prefix += n.Name().Text() + "_"
		body := n.AsModuleDeclaration().Body
		if body == nil {
			return nil, prefix
		}
		if body.Kind == ast.KindModuleDeclaration {
			n = body
			continue
		}
		return body.AsModuleBlock().Statements.Nodes, prefix
	}
}

// isFlatNamespaceDecl reports whether d (a namespace's symbol declaration)
// is flattened, so NS.member names a top-level declaration.
func isFlatNamespaceDecl(d *ast.Node) bool {
	return d != nil && d.Kind == ast.KindModuleDeclaration && flatNamespace(d)
}
