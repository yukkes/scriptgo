package core

import "strings"

// JSONField contains a known enumerable key and the field's live reader.
// Enumeration snapshots keys, not values: a replacer can change later reads.
type JSONField struct {
	Key  Text
	Read func() Val
}

type typedJSONView struct {
	identity any
	fields   func() []JSONField
	length   func() uint32
	index    func(float64) Val
}

// JSONTypedRecord and JSONTypedArray are traversal-only boxes. A verified
// backend site may pass them into its closed replacer without allowing a
// structural cast, arbitrary method dispatch, prototype or dynamic shape.
func JSONTypedRecord(fields func() []JSONField) Val {
	return Val{Tag: jsonViewTag, Ptr: &typedJSONView{fields: fields}}
}

func JSONTypedArray[T any](a *Array[T], box func(T) Val) Val {
	return Val{Tag: jsonViewTag, Ptr: &typedJSONView{
		length: func() uint32 { return uint32(a.Length()) },
		index: func(i float64) Val {
			if a.State(i) != 1 {
				return Undefined()
			}
			return box(a.GetPresent(i))
		},
	}}
}

func (v Val) jsonView() *typedJSONView { return v.Ptr.(*typedJSONView) }

type jsonTypedWriter struct {
	buf         strings.Builder
	gap         Text
	keys        []Text
	replacer    func(Text, Val) (Val, *Thrown)
	maxUnits    uint64
	graphActive map[any]bool
}

func (w *jsonTypedWriter) append(s Text) *Thrown {
	if uint64(w.buf.Len()/2)+uint64(len(s)/2) > w.maxUnits {
		return ThrowError(NewRangeErrorMessage(asciiText("Invalid string length")))
	}
	w.buf.WriteString(string(s))
	return nil
}

func (w *jsonTypedWriter) indent(depth int) *Thrown {
	if w.gap == "" {
		return nil
	}
	if ex := w.append("\x00\n"); ex != nil {
		return ex
	}
	for i := 0; i < depth; i++ {
		if ex := w.append(w.gap); ex != nil {
			return ex
		}
	}
	return nil
}

func (w *jsonTypedWriter) quote(s Text) *Thrown {
	q, ex := JSONQuoteChecked(s)
	if ex != nil {
		return ex
	}
	return w.append(q)
}

func (w *jsonTypedWriter) read(key Text, value Val) (Val, *Thrown) {
	if w.replacer != nil {
		return w.replacer(key, value)
	}
	return value, nil
}

func (w *jsonTypedWriter) prefix(comma bool, depth int) *Thrown {
	if comma {
		if ex := w.append("\x00,"); ex != nil {
			return ex
		}
	}
	return w.indent(depth)
}

func (w *jsonTypedWriter) array(v *typedJSONView, depth int) *Thrown {
	if ex := w.append("\x00["); ex != nil {
		return ex
	}
	// The array's length is captured once, but elements are read at
	// their turn. A removed element is still visited as undefined.
	n := v.length()
	for i := uint32(0); i < n; i++ {
		item, ex := w.read(NumberText(float64(i)), v.index(float64(i)))
		if ex != nil {
			return ex
		}
		if ex := w.prefix(i != 0, depth+1); ex != nil {
			return ex
		}
		if ex := w.write(item, depth+1); ex != nil {
			return ex
		}
	}
	if n != 0 {
		if ex := w.indent(depth); ex != nil {
			return ex
		}
	}
	return w.append("\x00]")
}

func (w *jsonTypedWriter) object(v *typedJSONView, depth int) *Thrown {
	if ex := w.append("\x00{"); ex != nil {
		return ex
	}
	fields := v.fields()
	if w.keys != nil {
		byKey := make(map[Text]JSONField, len(fields))
		for _, f := range fields {
			byKey[f.Key] = f
		}
		filtered := make([]JSONField, 0, len(w.keys))
		for _, key := range w.keys {
			if f, ok := byKey[key]; ok {
				filtered = append(filtered, f)
			}
		}
		fields = filtered
	}
	written := false
	for _, f := range fields {
		item, ex := w.read(f.Key, f.Read())
		if ex != nil {
			return ex
		}
		if item.Tag == UndefinedTag || (w.graphActive != nil && item.Tag == jsonGraphSymbolViewTag) {
			continue
		}
		if ex = w.prefix(written, depth+1); ex != nil {
			return ex
		}
		if ex = w.quote(f.Key); ex != nil {
			return ex
		}
		if ex = w.append("\x00:"); ex != nil {
			return ex
		}
		if w.gap != "" {
			if ex = w.append("\x00 "); ex != nil {
				return ex
			}
		}
		if ex = w.write(item, depth+1); ex != nil {
			return ex
		}
		written = true
	}
	if written {
		if ex := w.indent(depth); ex != nil {
			return ex
		}
	}
	return w.append("\x00}")
}

func (w *jsonTypedWriter) write(v Val, depth int) *Thrown {
	switch v.Tag {
	case UndefinedTag, NullTag:
		return w.append(jsonNull)
	case jsonGraphSymbolViewTag:
		if w.graphActive != nil {
			return w.append(jsonNull)
		}
		panic("scriptgo: Symbol outside a checked JSON graph")
	case jsonGraphBigIntViewTag:
		if w.graphActive != nil {
			return ThrowError(NewTypeErrorMessage(asciiText("Do not know how to serialize a BigInt")))
		}
		panic("scriptgo: BigInt outside a checked JSON graph")
	case NumberTag:
		return w.append(JSONNumber(v.Num))
	case BooleanTag:
		return w.append(BooleanText(v.NarrowBoolean()))
	case TextTag:
		return w.quote(v.NarrowText())
	case jsonViewTag:
		// Recursive/structurally dynamic shapes have no checked descriptor
		// in this lane; the compiler proves a finite type graph.
		view := v.jsonView()
		if w.graphActive != nil && view.identity != nil {
			if w.graphActive[view.identity] {
				return ThrowError(NewTypeErrorMessage(asciiText("Converting circular structure to JSON")))
			}
			if depth >= 1000 {
				return ThrowError(NewRangeErrorMessage(asciiText("Maximum call stack size exceeded")))
			}
			w.graphActive[view.identity] = true
			defer delete(w.graphActive, view.identity)
		}
		if view.length != nil {
			return w.array(view, depth)
		}
		return w.object(view, depth)
	default:
		panic("scriptgo: unsupported dynamic value in proven JSON traversal")
	}
}

// JSONStringifyTyped serializes only a proved finite shape and checked
// replacer. A nil key list means normal enumeration; an empty non-nil list
// selects no object properties and still leaves array indexes untouched.
func JSONStringifyTyped(value Val, keys []Text, gap Text, replacer func(Text, Val) (Val, *Thrown)) (Val, *Thrown) {
	w := jsonTypedWriter{gap: gap, keys: keys, replacer: replacer, maxUnits: Node24MaxStringUnits}
	value, ex := w.read("", value)
	if ex != nil || value.Tag == UndefinedTag {
		return Undefined(), ex
	}
	if ex = w.write(value, 0); ex != nil {
		return Undefined(), ex
	}
	return TextValue(Text(w.buf.String())), nil
}
