package emit

import (
	"reflect"
	"testing"
)

func TestCanInferOptType(t *testing.T) {
	cases := []struct {
		code, want string
		ok         bool
	}{
		{`"hello"`, "string", true},
		{`x.Name`, "string", true},
		{`true`, "bool", true},
		{`1.5`, "float64", true},
		{`0.0`, "float64", true},
		{`len(xs)`, "float64", true},
		{`0`, "float64", false},
		{`-42`, "float64", false},
		{`nil`, "*Foo", false},
		{`&Foo{}`, "*Foo", false},
		{`x`, "rt.Value", false},
	}
	for _, tc := range cases {
		if got := canInferOptType(tc.code, tc.want); got != tc.ok {
			t.Errorf("canInferOptType(%q, %q) = %v, want %v", tc.code, tc.want, got, tc.ok)
		}
	}
}

func TestIsBareIntLiteral(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"0", true},
		{"42", true},
		{"-7", true},
		{"+3", true},
		{"0.0", false},
		{"1e5", false},
		{"x", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isBareIntLiteral(tc.in); got != tc.want {
			t.Errorf("isBareIntLiteral(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestParseGoFuncSig(t *testing.T) {
	cases := []struct {
		sig    string
		params []string
		ret    string
		ok     bool
	}{
		{"func()", nil, "", true},
		{"func(string, float64) bool", []string{"string", "float64"}, "bool", true},
		{"func(func(int, int) bool, *rt.Array[string]) *rt.Promise[rt.Void]", []string{"func(int, int) bool", "*rt.Array[string]"}, "*rt.Promise[rt.Void]", true},
		{"func(string, ...rt.Value)", []string{"string", "...rt.Value"}, "", true},
		{"*rt.Object", nil, "", false},
	}
	for _, tc := range cases {
		p, r, ok := parseGoFuncSig(tc.sig)
		if ok != tc.ok || r != tc.ret || !reflect.DeepEqual(p, tc.params) {
			t.Errorf("parseGoFuncSig(%q) = (%v, %q, %v), want (%v, %q, %v)", tc.sig, p, r, ok, tc.params, tc.ret, tc.ok)
		}
	}
}

func TestGoExportName(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"foo", "Foo"},
		{"foo-bar", "FooBar"},
		{"$schema", "S_schema"},
		{"_priv", "X_priv"},
		{"a.b/c", "ABC"},
	}
	for _, tc := range cases {
		if got := GoExportName(tc.in); got != tc.want {
			t.Errorf("GoExportName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsWorkspaceSpec(t *testing.T) {
	cfg := &Config{
		Workspace: []WorkspacePkg{
			{Name: "@earendil-works/pi-ai"},
			{Name: "@earendil-works/pi-tui"},
		},
	}
	cases := []struct {
		spec string
		want bool
	}{
		{"@earendil-works/pi-ai", true},
		{"@earendil-works/pi-ai/providers/all", true},
		{"@earendil-works/pi-tui/components", true},
		{"@earendil-works/pi-ai-extra", false},
		{"openai", false},
	}
	for _, tc := range cases {
		if got := isWorkspaceSpec(cfg, tc.spec); got != tc.want {
			t.Errorf("isWorkspaceSpec(%q) = %v, want %v", tc.spec, got, tc.want)
		}
	}
}

func TestNegateCond(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{`(x != nil)`, `(x == nil)`},
		{`(s != "")`, `(s == "")`},
		{`(x == nil)`, `(x != nil)`},
		{`(flag == true)`, `(flag != true)`},
		{`(a != nil && b != nil)`, `!((a != nil && b != nil))`},
		{`(x != y)`, `!((x != y))`},
		{`!(x == y)`, `(x == y)`},
		{`!rt.Truthy(x)`, `rt.Truthy(x)`},
		{`rt.Truthy(x)`, `!(rt.Truthy(x))`},
	}
	for _, tc := range cases {
		if got := negateCond(tc.in); got != tc.want {
			t.Errorf("negateCond(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDynConvFunc(t *testing.T) {
	cases := []struct {
		body, toT, want string
	}{
		{"_v", Dyn, "rt.Identity"},
		{"rt.ToString(_v)", "string", "rt.ToString"},
		{"rt.ToNumber(_v)", "float64", "rt.ToNumber"},
		{"rt.Truthy(_v)", "bool", "rt.Truthy"},
		{"rt.AsStruct[*Foo](_v)", "*Foo", "rt.AsStruct[*Foo]"},
		{"rt.As[func(string) bool](_v)", "func(string) bool", "rt.As[func(string) bool]"},
		{"as_AgentEvent(_v)", "AgentEvent", "as_AgentEvent"},
		{"ws_pi_ai.As_Model(_v)", "*ws_pi_ai.Model", "ws_pi_ai.As_Model"},
		{"rt.Value(_v)", Dyn, "func(_v rt.Value) rt.Value { return rt.Value(_v) }"},
		{"any(_v).(*Foo)", "*Foo", "func(_v rt.Value) *Foo { return any(_v).(*Foo) }"},
	}
	for _, tc := range cases {
		if got := dynConvFunc(tc.body, tc.toT); got != tc.want {
			t.Errorf("dynConvFunc(%q, %q) = %q, want %q", tc.body, tc.toT, got, tc.want)
		}
	}
}

func TestIsPureSimpleGo(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{`"hello"`, true},
		{`"a" + "b"`, false},
		{`0.0`, true},
		{`-1.5`, true},
		{`42`, true},
		{`true`, true},
		{`nil`, true},
		{`rt.Undefined`, true},
		{`rt.Null`, true},
		{`rt.Opt[string]{}`, true},
		{`rt.Some("ok")`, true},
		{`rt.Some[float64](0)`, true},
		{`fallback`, true},
		{`x.Field`, false},
		{`fn()`, false},
		{`rt.Some(fn())`, false},
		{`rt.ToString(x)`, false},
		{``, false},
	}
	for _, tc := range cases {
		if got := isPureSimpleGo(tc.in); got != tc.want {
			t.Errorf("isPureSimpleGo(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestContainsIdent(t *testing.T) {
	cases := []struct {
		code, ident string
		want        bool
	}{
		{`rt.OptFrom[string](rt.OptGetProp(x, "o"))`, "o", false},
		{`o1.N + 5.0`, "o1", true},
		{`o10.N + 5.0`, "o1", false},
		{`rt.GetProp(o, "k")`, "o", true},
		{`rt.GetProp(x, "o")`, "o", false},
		{`arr.At(i1)*2`, "i1", true},
	}
	for _, tc := range cases {
		if got := containsIdent(tc.code, tc.ident); got != tc.want {
			t.Errorf("containsIdent(%q, %q) = %v, want %v", tc.code, tc.ident, got, tc.want)
		}
	}
}

func TestIsSimpleSelector(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"arr", true},
		{"this.Field", true},
		{"a.b.c", true},
		{"getO()", false},
		{"arr.At(0)", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isSimpleSelector(tc.in); got != tc.want {
			t.Errorf("isSimpleSelector(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
