package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/shim/scriptgo/emit"
)

func emitSnippet(t *testing.T, src string) (string, string, []emit.Unsupported) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "case.ts")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	prog := newProgram([]string{path})
	c, release := prog.GetTypeChecker(context.Background())
	defer release()
	plan := emit.NewPlan(prog, c)
	if len(plan.Modules) == 0 {
		t.Fatal("expected at least one module")
	}
	e := emit.New(plan, plan.Modules[0])
	code := e.EmitFile(false)
	typesCode := plan.EmitTypesFile()
	return code, typesCode, e.Unsupported
}

func TestRecursiveTypesNoStackOverflow(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "recursive-func-array",
			src:  `type F = (...args: F[]) => void; export const f: F = (..._args) => {};`,
		},
		{
			name: "recursive-tuple",
			src:  `type T = [string, T]; export function head(x: T): string { return x[0]; }`,
		},
		{
			name: "self-returning-method",
			src:  `export class C { f(): () => any { return () => this.f; } }`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, unsup := emitSnippet(t, tc.src)
			if len(unsup) > 0 {
				t.Fatalf("unexpected unsupported: %+v", unsup)
			}
			if code == "" {
				t.Fatal("expected generated Go code")
			}
		})
	}
}

func TestRecursiveStructPreservesStaticType(t *testing.T) {
	src := `
interface TreeNode {
	label: string;
	parent?: TreeNode;
	children: TreeNode[];
}
export function make(label: string): TreeNode {
	return { label, children: [] };
}
`
	_, typesCode, unsup := emitSnippet(t, src)
	if len(unsup) > 0 {
		t.Fatalf("unexpected unsupported: %+v", unsup)
	}
	if !strings.Contains(typesCode, "parent *TreeNode") {
		t.Errorf("expected recursive field parent *TreeNode, got:\n%s", typesCode)
	}
	if !strings.Contains(typesCode, "children *rt.Array[*TreeNode]") {
		t.Errorf("expected recursive field children *rt.Array[*TreeNode], got:\n%s", typesCode)
	}
}

func TestComputedAccessorNoPanic(t *testing.T) {
	src := `
const k = "x";
export const o = { get [k]() { return 1; } };
`
	// Should not panic in NewPlan / collectAccessorTargets.
	_, _, _ = emitSnippet(t, src)
}

func TestClassExpressionExtendsNoPanic(t *testing.T) {
	src := `
class Base {
	x = 1;
}
export const Sub = class extends Base {
	y = 2;
};
`
	code, _, _ := emitSnippet(t, src)
	if code == "" {
		t.Fatal("expected generated Go code")
	}
}

func TestStaticPrivateFieldSanitized(t *testing.T) {
	src := `
export class Counter {
	static #count = 0;
	static inc(): number {
		Counter.#count += 1;
		return Counter.#count;
	}
}
`
	code, _, unsup := emitSnippet(t, src)
	if len(unsup) > 0 {
		t.Fatalf("unexpected unsupported: %+v", unsup)
	}
	if strings.Contains(code, "#count") {
		t.Errorf("generated Go code still contains raw #count:\n%s", code)
	}
	if !strings.Contains(code, "Counter_priv_count") {
		t.Errorf("expected Counter_priv_count in generated code:\n%s", code)
	}
}

func TestUnsupportedTS5FeaturesFailExplicitly(t *testing.T) {
	cases := []struct {
		name     string
		src      string
		wantKind string
	}{
		{
			name:     "class-decorator",
			src:      `declare const dec: any; @dec class C {}`,
			wantKind: "decorator",
		},
		{
			name:     "method-decorator",
			src:      `declare const dec: any; class C { @dec m() {} }`,
			wantKind: "decorator",
		},
		{
			name:     "param-decorator",
			src:      `declare const dec: any; class C { constructor(@dec x: number) {} }`,
			wantKind: "decorator",
		},
		{
			name:     "auto-accessor",
			src:      `class C { accessor x = 1; }`,
			wantKind: "auto-accessor property",
		},
		{
			name:     "class-expr-static-block",
			src:      `export const C = class { static { const x = 1; } };`,
			wantKind: "class static block",
		},
		{
			name:     "nested-block-using",
			src:      `function f() { { using x = { [Symbol.dispose]() {} }; void x; } }`,
			wantKind: "using declaration outside function body",
		},
		{
			name:     "for-of-using",
			src:      `function f(xs: Disposable[]) { for (using x of xs) { void x; } }`,
			wantKind: "using declaration",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, unsup := emitSnippet(t, tc.src)
			found := false
			for _, u := range unsup {
				if u.Kind == tc.wantKind {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("expected unsupported kind %q, got %+v", tc.wantKind, unsup)
			}
		})
	}
}

func TestUsingAndAwaitUsingEmitDefer(t *testing.T) {
	src := `
export function syncCase() {
	using r = { [Symbol.dispose]() {} };
	return r;
}
export async function asyncCase() {
	await using r = { async [Symbol.asyncDispose]() {} };
	return r;
}
`
	code, _, unsup := emitSnippet(t, src)
	if len(unsup) > 0 {
		t.Fatalf("unexpected unsupported: %+v", unsup)
	}
	if !strings.Contains(code, "defer rt.Dispose(r)") {
		t.Errorf("expected defer rt.Dispose(r) in:\n%s", code)
	}
	if !strings.Contains(code, "defer rt.AsyncDispose(r)") {
		t.Errorf("expected defer rt.AsyncDispose(r) in:\n%s", code)
	}
}

// An array of a union of object types that recurses through the union
// (resolveDiscriminatedUnion, not resolveStruct) keeps its element type.
func TestRecursiveUnionArrayPreservesStaticType(t *testing.T) {
	src := `
type Item =
	| { title: string; path: string; items?: Item[] }
	| { title: string; items: Item[] };
export function walk(items: Item[]): number {
	let n = 0;
	for (const it of items) n += 1 + (it.items ? walk(it.items) : 0);
	return n;
}
`
	_, typesCode, unsup := emitSnippet(t, src)
	if len(unsup) > 0 {
		t.Fatalf("unexpected unsupported: %+v", unsup)
	}
	if regexp.MustCompile(`(?i)\bitems\s+rt\.Value`).MatchString(typesCode) {
		t.Errorf("recursive union array field degraded to rt.Value:\n%s", typesCode)
	}
}

func TestBrandedPrimitiveTypes(t *testing.T) {
	src := `
type Path = string & { __pathBrand: any };
type Millis = number & { readonly __unit: "ms" };
type Escaped = (string & { __escaped: void }) | (void & { __escaped: void }) | "__call";
export function normPath(p: Path): Path { return p; }
export function addMs(a: Millis, b: Millis): Millis { return (a + b) as Millis; }
export function esc(s: string): Escaped { return s as Escaped; }
export function optLit(flag: boolean): "a" | "b" | undefined { return flag ? "a" : undefined; }
export function nullLit(flag: boolean): "a" | "b" | null { return flag ? "a" : null; }
`
	code, _, unsup := emitSnippet(t, src)
	if len(unsup) > 0 {
		t.Fatalf("unexpected unsupported: %+v", unsup)
	}
	for _, want := range []string{
		"func normPath(p string) string",
		"func addMs(a float64, b float64) float64",
		"func esc(s string) rt.Opt[string]",
		"func optLit(flag bool) rt.Opt[string]",
		"func nullLit(flag bool) rt.Value",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("expected %q in generated code:\n%s", want, code)
		}
	}
}

func TestLocalFuncEnvPacksCapturedVars(t *testing.T) {
	src := `
export function run(n: number): number {
	let count = 0;
	let flag = false;
	let label: string | undefined;
	function f1(): number { count += 1; return f2(); }
	function f2(): number { flag = true; label = "ok"; return f3(); }
	function f3(): number { return flag && label ? count + n : 0; }
	return f1();
}
`
	code, _, unsup := emitSnippet(t, src)
	if len(unsup) > 0 {
		t.Fatalf("unexpected unsupported: %+v", unsup)
	}
	for _, want := range []string{
		"fns1.count",
		"fns1.flag",
		"fns1.label",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("expected %q in generated code:\n%s", want, code)
		}
	}
	for _, forbid := range []string{
		"\tvar count float64",
		"\tvar flag bool",
	} {
		if strings.Contains(code, forbid) {
			t.Errorf("unexpected separate local %q in generated code:\n%s", forbid, code)
		}
	}
}

func TestLiftedFuncEnv(t *testing.T) {
	src := `
function apply(fn: (x: number) => number, v: number): number {
	return fn(v);
}
export function outer(base: number): number {
	let acc = base;
	function add(x: number): number { acc += x; return acc; }
	function mul(x: number): number { acc *= x; return inner(x); }
	function inner(y: number): number {
		let factor = y + 1;
		function g1(): number { return add(factor); }
		function g2(): number { return g1() + acc; }
		function g3(): number { return g2(); }
		return g3();
	}
	const cb = add;
	return apply(cb, 2) + mul(3);
}
`
	code, _, unsup := emitSnippet(t, src)
	if len(unsup) > 0 {
		t.Fatalf("unexpected unsupported: %+v", unsup)
	}
	for _, want := range []string{
		"type xenv_fns1 struct",
		"func (fns1 *xenv_fns1) add(",
		"func (e *xenv_fns1) _fv_add()",
		"fns1._fv_add()",
		"fns1.mul(",
		"type xenv_fns2 struct",
		"_up0 *xenv_fns1",
		"fns2.g3()",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("expected %q in generated code:\n%s", want, code)
		}
	}
	for _, forbid := range []string{
		"rt.Lazy(",
		"_mk func(int)",
	} {
		if strings.Contains(code, forbid) {
			t.Errorf("unexpected %q in lifted generated code:\n%s", forbid, code)
		}
	}
}

// withConfig loads a scriptgo.json with the given contents for one test and
// restores the default options afterwards.
func withConfig(t *testing.T, json string) {
	t.Helper()
	load := func(s string) {
		p := filepath.Join(t.TempDir(), "scriptgo.json")
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := emit.LoadConfig(p); err != nil {
			t.Fatal(err)
		}
	}
	load(json)
	t.Cleanup(func() { load("{}") })
}

func TestMethodBearingInterfaceStructAndStructuralView(t *testing.T) {
	withConfig(t, `{"methodStructs": true}`)
	src := `
function identity<T>(x: T): T { return x; }

export interface Service {
	getValue(): number;
	transform(x: number): number;
}

export interface FileLike {
	readonly text: string;
	lineMap?: number[];
	getPos?(line: number): number;
}

export function makeService(): Service {
	return {
		getValue() { return 42; },
		transform: identity,
	};
}

export function useService(s: Service): number {
	return s.transform(s.getValue());
}

export function getLines(f: FileLike): number[] {
	return f.lineMap || (f.lineMap = [0]);
}
`
	code, typesCode, unsup := emitSnippet(t, src)
	if len(unsup) > 0 {
		t.Fatalf("unexpected unsupported: %+v", unsup)
	}
	if !strings.Contains(typesCode, "type Service struct") {
		t.Errorf("expected Service to become a typed Go struct, got:\n%s", typesCode)
	}
	if strings.Contains(typesCode, "type FileLike struct") {
		t.Errorf("expected small/data-heavy structural view FileLike to stay dynamic, got:\n%s", typesCode)
	}
	if !strings.Contains(code, "s.transform(s.getValue())") {
		t.Errorf("expected direct method field calls on *Service, got:\n%s", code)
	}
	if !strings.Contains(code, "identity[float64]") {
		t.Errorf("expected generic function initializer to be instantiated as identity[float64], got:\n%s", code)
	}
	if !strings.Contains(code, "func getLines(f rt.Value)") {
		t.Errorf("expected getLines parameter f to stay rt.Value, got:\n%s", code)
	}
}

func TestEmptyImplementedStructFastPathAndBitwiseOpt(t *testing.T) {
	src := `
export interface Box {
	x: number;
	flag?: number;
}

export function makeCtor() {
	return class implements Box {
		declare x: number;
		declare flag?: number;
	};
}

export function updateAndMask(b: Box, mask: number): number {
	b.flag = 1;
	b.flag = undefined as any;
	return (b.flag | mask) >>> 0;
}
`
	code, _, unsup := emitSnippet(t, src)
	if len(unsup) > 0 {
		t.Fatalf("unexpected unsupported: %+v", unsup)
	}
	if !strings.Contains(code, "return &Box{}") {
		t.Errorf("expected emptyImplementedStruct fast path returning &Box{}, got:\n%s", code)
	}
	if !strings.Contains(code, "if !b.flag.Ok { rt.KeyTouchHi(") {
		t.Errorf("expected inline KeyTouchHi presence guard on optional field, got:\n%s", code)
	}
	if !strings.Contains(code, "rt.OptToInt32(b.flag)") {
		t.Errorf("expected rt.OptToInt32 for bitwise op on optional number, got:\n%s", code)
	}
}

func TestMethodStructsOptIn(t *testing.T) {
	src := `
export interface Service {
	getValue(): number;
	transform(x: number): number;
}
export function useService(s: Service): number {
	return s.transform(s.getValue());
}
`
	_, typesCode, _ := emitSnippet(t, src)
	if strings.Contains(typesCode, "type Service struct") {
		t.Errorf("without methodStructs an interface with methods must stay dynamic, got:\n%s", typesCode)
	}
}
