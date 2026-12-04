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
