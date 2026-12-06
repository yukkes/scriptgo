package rt

import "testing"

type fieldKinds struct {
	N      float64
	S      string
	B      bool
	On     Opt[float64]
	V      Value
	P      *sampleStruct
	X_rest *Object
	X_keys *Keys
}

var fieldKindsOrder = &FieldOrder{Names: "n\x00s\x00b\x00on\x00v\x00p", Opts: "000100"}

func (s *fieldKinds) XKeys() (**Keys, *FieldOrder) { return &s.X_keys, fieldKindsOrder }

// SetProp/GetProp on struct fields: the in-place paths (setFieldFromDyn,
// structGetField) convert as convertForField does.
func TestStructFieldFastPaths(t *testing.T) {
	s := &fieldKinds{}
	p := &sampleStruct{A: "x"}
	SetProp(s, "n", 7.5)
	SetProp(s, "s", "str")
	SetProp(s, "b", 1.0) // truthy
	SetProp(s, "on", 3.0)
	SetProp(s, "v", p)
	SetProp(s, "p", p)
	if s.N != 7.5 || s.S != "str" || !s.B || !s.On.Ok || s.On.V != 3 || s.V != Value(p) || s.P != p {
		t.Fatalf("after SetProp: %+v", *s)
	}
	SetProp(s, "n", "12") // converted as ToNumber
	SetProp(s, "s", 4.0)  // converted as ToString
	SetProp(s, "on", "5")
	if s.N != 12 || s.S != "4" || !s.On.Ok || s.On.V != 5 {
		t.Fatalf("after converting SetProp: %+v", *s)
	}
	SetProp(s, "on", Undefined)
	SetProp(s, "p", Null)
	SetProp(s, "v", nil)
	if s.On.Ok || s.P != nil || s.V != nil {
		t.Fatalf("after nullish SetProp: %+v", *s)
	}
	if got := GetProp(s, "n"); got != 12.0 {
		t.Fatalf("GetProp n = %v", got)
	}
	s.V = "dyn"
	if got := GetProp(s, "v"); got != "dyn" {
		t.Fatalf("GetProp v = %v", got)
	}
	if got := GetProp(s, "s"); got != "4" {
		t.Fatalf("GetProp s = %v", got)
	}
	if n := testing.AllocsPerRun(100, func() { SetProp(s, "n", 3.0); _ = GetProp(s, "n") }); n != 0 {
		t.Fatalf("SetProp/GetProp of a small number field: %v allocs, want 0", n)
	}
}

func TestStructFieldGetOptBool(t *testing.T) {
	s := &fieldKinds{}
	if got := GetProp(s, "on"); got != Undefined {
		t.Fatalf("GetProp unset optional = %v, want undefined", got)
	}
	s.On = Some(2.0)
	s.B = true
	if got := GetProp(s, "on"); got != 2.0 {
		t.Fatalf("GetProp on = %v", got)
	}
	if got := GetProp(s, "b"); got != true {
		t.Fatalf("GetProp b = %v", got)
	}
	if got := GetProp(s, "p"); got != (*sampleStruct)(nil) && got != nil {
		t.Fatalf("GetProp nil pointer = %#v", got)
	}
	if n := testing.AllocsPerRun(100, func() { _ = GetProp(s, "on"); _ = GetProp(s, "b") }); n != 0 {
		t.Fatalf("GetProp of optional number and boolean: %v allocs, want 0", n)
	}
}
