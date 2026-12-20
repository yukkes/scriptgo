package core

import (
	"slices"
	"testing"
)

func typedJSONText(v string) Text { return TextFromUTF8([]byte(v)) }

func TestTypedJSONPropertyListAndUndefined(t *testing.T) {
	a := NewArray[Text]()
	a.Set(1, typedJSONText("x"))
	a.SetUndefined(3)
	item := JSONTypedRecord(func() []JSONField {
		return []JSONField{
			{Key: typedJSONText("0"), Read: func() Val { return Number(0) }},
			{Key: typedJSONText("drop"), Read: Undefined},
			{Key: typedJSONText("list"), Read: func() Val { return JSONTypedArray(a, TextValue) }},
			{Key: typedJSONText("a"), Read: func() Val { return Number(2) }},
		}
	})
	selection := []Text{typedJSONText("list"), typedJSONText("drop"), typedJSONText("a")}
	out, ex := JSONStringifyTyped(item, selection, "", nil)
	if ex != nil || out.NarrowText().UTF8() != `{"list":[null,"x",null,null],"a":2}` {
		t.Fatalf("filtered result: %#v %v", out, ex)
	}
	out, ex = JSONStringifyTyped(item, []Text{}, "", nil)
	if ex != nil || out.NarrowText().UTF8() != "{}" {
		t.Fatalf("empty PropertyList: %#v %v", out, ex)
	}
}

func TestTypedJSONCallbackObservesSlotsInOrderAndCanOmitRoot(t *testing.T) {
	a := NewArray[float64]()
	a.Set(1, 1)
	a.SetUndefined(3)
	var seen []string
	out, ex := JSONStringifyTyped(JSONTypedArray(a, Number), nil, "", func(k Text, v Val) (Val, *Thrown) {
		seen = append(seen, k.UTF8()+":"+DynamicTypeOf(v).UTF8())
		if k == typedJSONText("0") {
			a.Set(2, 90)
			return Number(7), nil
		}
		return v, nil
	})
	if ex != nil || out.NarrowText().UTF8() != "[7,1,90,null]" ||
		!slices.Equal(seen, []string{":object", "0:undefined", "1:number", "2:number", "3:undefined"}) {
		t.Fatalf("callback order/value: %#v %v %v", out, ex, seen)
	}
	out, ex = JSONStringifyTyped(JSONTypedArray(a, Number), nil, "", func(k Text, v Val) (Val, *Thrown) {
		if k != "" {
			t.Fatalf("callback visited child after omitting root")
		}
		return Undefined(), nil
	})
	if ex != nil || out.Tag != UndefinedTag {
		t.Fatalf("root omission: %#v %v", out, ex)
	}
}

func TestTypedJSONCallbackPropagatesOriginalThrowAndSizeIsChecked(t *testing.T) {
	boom := ThrowError(NewTypeErrorMessage(typedJSONText("once")))
	x := JSONTypedRecord(func() []JSONField {
		return []JSONField{
			{Key: typedJSONText("a"), Read: func() Val { return Number(1) }},
			{Key: typedJSONText("b"), Read: func() Val { t.Fatal("visited after throw"); return Undefined() }},
		}
	})
	out, ex := JSONStringifyTyped(x, nil, "", func(k Text, v Val) (Val, *Thrown) {
		if k == typedJSONText("a") {
			return Undefined(), boom
		}
		return v, nil
	})
	if out.Tag != UndefinedTag || ex != boom {
		t.Fatalf("lost callback exception identity: %#v %v", out, ex)
	}
	limit := jsonTypedWriter{maxUnits: 5}
	if ex := limit.write(TextValue(typedJSONText("abcd")), 0); !IsCaughtError(ex, ErrorClassRangeError) {
		t.Fatalf("no checked size failure: %v", ex)
	}
}
