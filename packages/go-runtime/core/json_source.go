package core

import "slices"

// JSONSourceLayout is the own-property layout of a parsed closed record.
// Declared values are read from the typed record, not copied into this
// sidecar; unknown values carry the original pure JSON data. The same
// layout is used whether the parser runs at compile time or at runtime.
type JSONSourceLayout struct {
	slots []Text
	extra []JSONField
}

func NewJSONSourceLayout(keys []Text, extra []JSONField) *JSONSourceLayout {
	return &JSONSourceLayout{slots: keys, extra: extra}
}

func jsonSourceArrayIndex(key Text) (uint64, bool) {
	if len(key) == 0 || len(key) > 20 || (len(key) > 2 && key.unit(0) == '0') {
		return 0, false
	}
	var out uint64
	for i := 0; i < len(key); i += 2 {
		ch := key.unit(i)
		if ch < '0' || ch > '9' {
			return 0, false
		}
		out = out*10 + uint64(ch-'0')
	}
	return out, out < 4294967295
}

func compareJSONSourceKeys(a, b Text) int {
	x, xok := jsonSourceArrayIndex(a)
	y, yok := jsonSourceArrayIndex(b)
	switch {
	case !xok && !yok:
		return 0
	case !xok:
		return 1
	case !yok || x < y:
		return -1
	case x > y:
		return 1
	default:
		return 0
	}
}

func (o *JSONSourceLayout) SnapshotKeys() []Text {
	if o == nil {
		return nil
	}
	keys := slices.Clone(o.slots)
	slices.SortStableFunc(keys, compareJSONSourceKeys)
	return keys
}

// SetPresence follows ordinary JavaScript own-key order on deletion and
// subsequent reinsertion. Writes through any Go alias share this layout.
func (o *JSONSourceLayout) SetPresence(key Text, present bool) {
	if o == nil {
		return
	}
	i := slices.Index(o.slots, key)
	if i >= 0 {
		if !present {
			o.slots = slices.Delete(o.slots, i, i+1)
		}
		return
	}
	if present {
		o.slots = append(o.slots, key)
	}
}

// Fields snapshots names in ECMAScript own-key order. Declared values and
// their presence are supplied by the compiler's typed record view, so a
// later mutation is visible to the reader. No prototype lookup is performed.
func (o *JSONSourceLayout) Fields(typed []JSONField) []JSONField {
	if o == nil {
		return typed
	}
	fields := make(map[Text]JSONField, len(o.extra)+len(typed))
	for _, f := range o.extra {
		fields[f.Key] = f
	}
	for _, f := range typed {
		fields[f.Key] = f
	}
	result := make([]JSONField, 0, len(fields))
	for _, key := range o.slots {
		if f, ok := fields[key]; ok {
			result = append(result, f)
			delete(fields, key)
		}
	}
	// A typed view's declared keys unavailable in the source order can
	// only be newly added fields via a checked compiler path.
	for _, f := range typed {
		if other, ok := fields[f.Key]; ok {
			result = append(result, other)
			delete(fields, f.Key)
		}
	}
	slices.SortStableFunc(result, func(a, b JSONField) int { return compareJSONSourceKeys(a.Key, b.Key) })
	return result
}

// JSONSnapshotArray carries immutable untyped JSON input metadata. A
// compiled program cannot mutate a snapshot through its declared shape.
func JSONSnapshotArray(values []Val) Val {
	return Val{Tag: jsonViewTag, Ptr: &typedJSONView{
		length: func() uint32 { return uint32(len(values)) },
		index:  func(i float64) Val { return values[int(i)] },
	}}
}

func JSONSnapshotObject(values []JSONField) Val {
	return JSONTypedRecord(func() []JSONField { return values })
}
