package emit

import (
	"strconv"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/jsnum"
)

// Enums.
//
// An enum value is what it is in JavaScript: a number (float64) or a string.
// A member whose value the checker knows is emitted as that constant; the
// enum object (E, with E.A === 0 and the reverse mapping E[0] === "A") exists
// at run time only for enums JavaScript creates one for: not for const enums
// (inlined) or ambient ones (declare enum: provided by someone else).

// emitsEnumObject reports whether the enum declaration creates an object.
func emitsEnumObject(n *ast.Node) bool {
	return ast.IsEnumDeclaration(n) && (!ast.IsEnumConst(n) || preserveConstEnums) && n.Flags&ast.NodeFlagsAmbient == 0 &&
		!ast.HasSyntacticModifier(n, ast.ModifierFlagsAmbient)
}

// preserveConstEnums is the compiler option: const enums keep their object.
var preserveConstEnums bool

// firstEnumDeclaration is the declaration that creates the object of an enum
// declared in several (merged) declarations.
func (p *Plan) firstEnumDeclaration(n *ast.Node) *ast.Node {
	s := n.Symbol()
	if s == nil {
		return n
	}
	for _, d := range s.Declarations {
		if emitsEnumObject(d) {
			return d
		}
	}
	return n
}

// enumObjectName is the Go variable holding the enum object of decl.
func (e *Emitter) enumObjectName(decl *ast.Node) string {
	first := e.plan.firstEnumDeclaration(decl)
	if name := e.plan.nameOf(first); name != "" {
		return name
	}
	return GoName(first.Name().Text())
}

// enumMemberKey is a member's property name.
func enumMemberKey(m *ast.Node) string {
	name := m.Name()
	if ast.IsComputedPropertyName(name) {
		name = name.Expression()
	}
	return name.Text()
}

// enumConstant is the constant value of an enum member, if the checker knows it.
func (e *Emitter) enumConstant(member *ast.Node) (expr, bool) {
	switch v := e.c.GetConstantValue(member).(type) {
	case string:
		return expr{c: strconv.Quote(v), t: "string"}, true
	case jsnum.Number:
		return expr{c: e.numberCode(float64(v)), t: "float64"}, true
	}
	return expr{}, false
}

// enumMemberValue is a read of enum member s (E.A, or A inside E's own
// initializers): its constant, or a read of the enum object.
func (e *Emitter) enumMemberValue(s *ast.Symbol) (expr, bool) {
	member := s.ValueDeclaration
	if member == nil || member.Kind != ast.KindEnumMember {
		return expr{}, false
	}
	if x, ok := e.enumConstant(member); ok {
		return x, true
	}
	if !emitsEnumObject(member.Parent) {
		return expr{}, false
	}
	return expr{c: "rt.GetProp(" + e.enumObjectName(member.Parent) + ", " + strconv.Quote(enumMemberKey(member)) + ")", t: Dyn}, true
}

// enumDeclaration emits the statements that build the enum object.
func (e *Emitter) enumDeclaration(n *ast.Node) {
	if !emitsEnumObject(n) {
		return
	}
	name := e.enumObjectName(n)
	if e.plan.firstEnumDeclaration(n) == n {
		if e.plan.nameOf(n) == "" {
			e.line("var %s rt.Value = rt.NewObject()", name)
			if e.unused(n.Name()) {
				e.line("_ = %s", name)
			}
		} else {
			e.line("%s = rt.NewObject()", name)
		}
	}
	for _, m := range n.Members() {
		val, ok := e.enumConstant(m)
		if !ok {
			init := m.Initializer()
			if init == nil {
				e.fail(m, "enum member without a constant value")
				continue
			}
			val = expr{c: e.coerce(e.expr(init), Dyn, init), t: Dyn}
		}
		e.line("rt.EnumSet(%s, %s, %s)", name, strconv.Quote(enumMemberKey(m)), val.c)
	}
}
