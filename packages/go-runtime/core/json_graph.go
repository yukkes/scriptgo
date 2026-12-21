package core

// JSONGraphKind is an internal carrier for the closed recursive JSON
// family. It is not the general JavaScript dynamic-value representation.
type JSONGraphKind uint8

const (
	JSONGraphUndefinedKind JSONGraphKind = iota
	JSONGraphNullKind
	JSONGraphNumberKind
	JSONGraphBooleanKind
	JSONGraphTextKind
	JSONGraphObjectKind
	JSONGraphArrayKind
	JSONGraphSymbolKind
	JSONGraphBigIntKind
)

const jsonGraphSymbolViewTag uint8 = 250
const jsonGraphBigIntViewTag uint8 = 251

type JSONGraph struct {
	Kind    JSONGraphKind
	Number  float64
	payload any
}

type jsonGraphSymbol struct{ description Text }

func JSONGraphUndefined() JSONGraph       { return JSONGraph{} }
func JSONGraphNull() JSONGraph            { return JSONGraph{Kind: JSONGraphNullKind} }
func JSONGraphNumber(n float64) JSONGraph { return JSONGraph{Kind: JSONGraphNumberKind, Number: n} }
func JSONGraphBoolean(b bool) JSONGraph {
	v := JSONGraph{Kind: JSONGraphBooleanKind}
	if b {
		v.Number = 1
	}
	return v
}
func JSONGraphText(s Text) JSONGraph { return JSONGraph{Kind: JSONGraphTextKind, payload: s} }
func JSONGraphSymbol(description Text) JSONGraph {
	return JSONGraph{Kind: JSONGraphSymbolKind, payload: &jsonGraphSymbol{description: description}}
}
func JSONGraphBigIntDecimal(decimal Text) JSONGraph {
	// The emitter validates the immutable normalized decimal literal.
	// No BigInt arithmetic or conversion is supported by this carrier.
	return JSONGraph{Kind: JSONGraphBigIntKind, payload: decimal}
}
func JSONGraphRecord(v *JSONGraphObject) JSONGraph {
	return JSONGraph{Kind: JSONGraphObjectKind, payload: v}
}
func JSONGraphArray(v *Array[JSONGraph]) JSONGraph {
	return JSONGraph{Kind: JSONGraphArrayKind, payload: v}
}
func (v JSONGraph) TextValue() Text               { return v.payload.(Text) }
func (v JSONGraph) BooleanValue() bool            { return v.Number != 0 }
func (v JSONGraph) ObjectValue() *JSONGraphObject { return v.payload.(*JSONGraphObject) }
func (v JSONGraph) ArrayValue() *Array[JSONGraph] { return v.payload.(*Array[JSONGraph]) }

type JSONGraphObject struct {
	order   *JSONSourceLayout
	members map[Text]JSONGraph
}

func NewJSONGraphObject() *JSONGraphObject {
	return &JSONGraphObject{order: NewJSONSourceLayout(nil, nil), members: make(map[Text]JSONGraph)}
}
func (o *JSONGraphObject) Put(key Text, value JSONGraph) {
	if _, present := o.members[key]; !present {
		o.order.slots = append(o.order.slots, key)
	}
	o.members[key] = value
}
func (o *JSONGraphObject) Get(key Text) JSONGraph { return o.members[key] }
func (o *JSONGraphObject) Keys() *Array[Text] {
	out := NewArray[Text]()
	for _, key := range o.order.SnapshotKeys() {
		out.PushBounded(key)
	}
	return out
}
func (o *JSONGraphObject) view() Val {
	return Val{Tag: jsonViewTag, Ptr: &typedJSONView{identity: o, fields: func() []JSONField {
		out := make([]JSONField, 0, len(o.members))
		for _, key := range o.order.SnapshotKeys() {
			current := key
			out = append(out, JSONField{Key: current, Read: func() Val { return o.members[current].view() }})
		}
		return out
	}}}
}
func (v JSONGraph) view() Val {
	switch v.Kind {
	case JSONGraphUndefinedKind:
		return Undefined()
	case JSONGraphNullKind:
		return Null()
	case JSONGraphNumberKind:
		return Number(v.Number)
	case JSONGraphBooleanKind:
		return Boolean(v.BooleanValue())
	case JSONGraphTextKind:
		return TextValue(v.TextValue())
	case JSONGraphObjectKind:
		return v.ObjectValue().view()
	case JSONGraphArrayKind:
		array := v.ArrayValue()
		return Val{Tag: jsonViewTag, Ptr: &typedJSONView{identity: array,
			length: func() uint32 { return uint32(array.Length()) },
			index: func(i float64) Val {
				if array.State(i) != 1 {
					return Undefined()
				}
				return array.GetPresent(i).view()
			},
		}}
	case JSONGraphSymbolKind:
		return Val{Tag: jsonGraphSymbolViewTag}
	case JSONGraphBigIntKind:
		return Val{Tag: jsonGraphBigIntViewTag}
	default:
		panic("scriptgo: invalid JSON graph tag")
	}
}

func (v ParsedJSON) GraphValue() JSONGraph {
	if v.Object != nil {
		out := NewJSONGraphObject()
		for _, key := range v.OwnKeys() {
			out.Put(key, v.Object.fields[key].GraphValue())
		}
		return JSONGraphRecord(out)
	}
	if v.Array != nil {
		out := NewArray[JSONGraph]()
		for _, element := range *v.Array {
			out.PushBounded(element.GraphValue())
		}
		return JSONGraphArray(out)
	}
	switch v.Scalar.Tag {
	case UndefinedTag:
		return JSONGraphUndefined()
	case NullTag:
		return JSONGraphNull()
	case NumberTag:
		return JSONGraphNumber(v.Scalar.Num)
	case BooleanTag:
		return JSONGraphBoolean(v.Scalar.NarrowBoolean())
	case TextTag:
		return JSONGraphText(v.Scalar.NarrowText())
	default:
		panic("scriptgo: non-JSON parsed scalar")
	}
}

func ParseJSONGraphObject(input Text) (*JSONGraphObject, *Thrown) {
	parsed, ex := ParseTypedJSON(input)
	if ex != nil {
		return nil, ex
	}
	if parsed.Object == nil {
		return nil, parsed.CheckFailure(asciiText("object"), asciiText("$"))
	}
	return parsed.GraphValue().ObjectValue(), nil
}

// JSONStringifyGraph traverses only this checked data graph. It has no
// replacer or getters and has separate recursive identity tracking. The
// ordinary typed writer remains usable without linking this graph API.
func JSONStringifyGraph(value JSONGraph, gap Text) (Val, *Thrown) {
	input := value.view()
	if input.Tag == UndefinedTag || input.Tag == jsonGraphSymbolViewTag {
		return Undefined(), nil
	}
	w := jsonTypedWriter{gap: gap, maxUnits: Node24MaxStringUnits, graphActive: make(map[any]bool)}
	if ex := w.write(input, 0); ex != nil {
		return Undefined(), ex
	}
	return TextValue(Text(w.buf.String())), nil
}
