package core

import "testing"

func TestJSONGraphTypedRoundTripAndValueKinds(t *testing.T) {
	k := asciiText
	t0, fail := ParseJSONGraphObject(k(`{"keeper":"Ines","lit":true,"swell":[1.5,null,"calm"],"fog":{"horn":"long"}}`))
	if fail != nil {
		t.Fatal(fail)
	}
	t0.Put(k("empty"), JSONGraphUndefined())
	t0.Put(k("marked"), JSONGraphSymbol(k("north")))
	a := NewArray[JSONGraph]()
	a.PushBounded(JSONGraphSymbol(k("spare")), JSONGraphNumber(2), JSONGraphRecord(t0), JSONGraphRecord(t0))
	out, fail := JSONStringifyGraph(JSONGraphArray(a), "")
	const item = `{"keeper":"Ines","lit":true,"swell":[1.5,null,"calm"],"fog":{"horn":"long"}}`
	if fail != nil || out.NarrowText().UTF8() != `[null,2,`+item+`,`+item+`]` {
		t.Fatal("unexpected repeated-reference result", out, fail)
	}
	t0.Put(k("ledger"), JSONGraphBigIntDecimal(k("40")))
	if _, ex := JSONStringifyGraph(JSONGraphArray(a), ""); ex == nil || ex.Value.NarrowError().Message().UTF8() != "Do not know how to serialize a BigInt" {
		t.Fatal("expected nested BigInt TypeError", ex)
	}
	t0.Put(k("ledger"), JSONGraphArray(a))
	if _, ex := JSONStringifyGraph(JSONGraphArray(a), ""); ex == nil || ex.Value.NarrowError().Name().UTF8() != "TypeError" {
		t.Fatal("expected recursive cycle error", ex)
	}
	t0.Put(k("1"), JSONGraphText(k("integer name")))
	if t0.Keys().GetPresent(0) != k("1") {
		t.Fatal("numeric own key not first")
	}
}
