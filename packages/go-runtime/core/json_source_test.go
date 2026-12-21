package core

import "testing"

func TestJSONSourceLayoutMergesLiveFieldsAndOrderedExtras(t *testing.T) {
	key := asciiText
	order := NewJSONSourceLayout([]Text{key("host"), key("extra"), key("3"), key("port")}, []JSONField{
		{Key: key("extra"), Read: func() Val { return JSONSnapshotArray([]Val{Boolean(true), Null()}) }},
		{Key: key("3"), Read: func() Val { return Number(3) }},
	})
	host, port := key("x"), 9.0
	live := func() []JSONField {
		return order.Fields([]JSONField{
			{Key: key("host"), Read: func() Val { return TextValue(host) }},
			{Key: key("port"), Read: func() Val { return Number(port) }},
		})
	}
	v := JSONTypedRecord(live)
	a, e := JSONStringifyTyped(v, nil, "", nil)
	if e != nil || a.NarrowText().UTF8() != `{"3":3,"host":"x","extra":[true,null],"port":9}` {
		t.Fatalf("bad merged view: %v, %v", a, e)
	}
	order.SetPresence(key("host"), false)
	order.SetPresence(key("host"), true)
	host = key("updated")
	b, e := JSONStringifyTyped(v, nil, "", nil)
	if e != nil || b.NarrowText().UTF8() != `{"3":3,"extra":[true,null],"port":9,"host":"updated"}` {
		t.Fatalf("bad live view: %v, %v", b, e)
	}
}
