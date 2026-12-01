package rt

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strconv"
	"strings"
)

// JSONParse is JSON.parse(text). It preserves object key insertion order by
// decoding JSON objects into *Object and JSON arrays into *Array[Value].
func JSONParse(text string) Value {
	dec := json.NewDecoder(strings.NewReader(text))
	v, err := decodeJSONValue(dec)
	if err != nil {
		Throw(&Error{Name: "SyntaxError", Message: err.Error()})
	}
	// Ensure no trailing garbage.
	if tok, err := dec.Token(); err != io.EOF {
		Throw(&Error{Name: "SyntaxError", Message: "Unexpected token in JSON: " + ToString(tok)})
	}
	return v
}

func decodeJSONValue(dec *json.Decoder) (Value, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	return decodeJSONToken(dec, tok)
}

func decodeJSONToken(dec *json.Decoder, tok json.Token) (Value, error) {
	switch t := tok.(type) {
	case nil:
		return Null, nil
	case bool:
		return t, nil
	case float64:
		return t, nil
	case string:
		return t, nil
	case json.Delim:
		switch t {
		case '[':
			items := []Value{}
			for dec.More() {
				v, err := decodeJSONValue(dec)
				if err != nil {
					return nil, err
				}
				items = append(items, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return &Array[Value]{Items: items}, nil
		case '{':
			obj := NewObject()
			for dec.More() {
				ktok, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := ktok.(string)
				v, err := decodeJSONValue(dec)
				if err != nil {
					return nil, err
				}
				obj.Put(key, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return obj, nil
		}
	}
	return Undefined, nil
}

// JSONStringify is JSON.stringify(value, replacer?, space?).
func JSONStringify(v Value, args ...Value) Value {
	indent := ""
	if len(args) >= 2 && !IsNullish(args[1]) {
		switch sp := unwrapOpt(args[1]).(type) {
		case float64:
			n := int(sp)
			if n > 10 {
				n = 10
			}
			if n > 0 {
				indent = strings.Repeat(" ", n)
			}
		case string:
			if len(sp) > 10 {
				sp = sp[:10]
			}
			indent = sp
		}
	}
	if len(args) >= 1 && !IsNullish(args[0]) {
		// A replacer function or an allowlist of property names: the value
		// is rebuilt through it first.
		r := unwrapOpt(args[0])
		if TypeOf(r) == "function" {
			v = replaceJSON("", v, r, nil)
		} else if IsArray(r) {
			allow := map[string]bool{}
			for _, k := range IterValues(r) {
				switch k.(type) {
				case string, float64:
					allow[ToString(k)] = true
				}
			}
			v = replaceJSON("", v, nil, allow)
		}
	}
	var buf bytes.Buffer
	ok := writeJSON(&buf, v, indent, 0)
	if !ok {
		return Undefined
	}
	return buf.String()
}

func writeJSON(buf *bytes.Buffer, v Value, indent string, depth int) bool {
	v = unwrapOpt(v)
	// A nil Go pointer is an absent (undefined) optional value; a Go function
	// of any signature is a function. Both are skipped like undefined.
	if isNilPointer(v) || isFuncValue(v) {
		return false
	}
	switch x := v.(type) {
	case nil, UndefinedType, Func, *Symbol:
		return false
	case NullType:
		buf.WriteString("null")
		return true
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
		return true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			buf.WriteString("null")
			return true
		}
		buf.WriteString(NumberToString(x))
		return true
	case string:
		writeJSONString(buf, x)
		return true
	case arrayLike:
		items := x.inspectValues()
		if len(items) == 0 {
			buf.WriteString("[]")
			return true
		}
		buf.WriteByte('[')
		for i, it := range items {
			if i > 0 {
				buf.WriteByte(',')
			}
			if indent != "" {
				buf.WriteByte('\n')
				buf.WriteString(strings.Repeat(indent, depth+1))
			}
			if !writeJSON(buf, it, indent, depth+1) {
				buf.WriteString("null")
			}
		}
		if indent != "" {
			buf.WriteByte('\n')
			buf.WriteString(strings.Repeat(indent, depth))
		}
		buf.WriteByte(']')
		return true
	case *Object:
		writeJSONObject(buf, x.keys, func(i int) Value { return x.Get(x.keys[i]) }, indent, depth)
		return true
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, vs := x.inspectRecord()
		writeJSONObject(buf, ks, func(i int) Value { return vs[i] }, indent, depth)
		return true
	case Inspectable:
		_, ks, vs := x.InspectFields()
		writeJSONObject(buf, ks, func(i int) Value { return vs[i] }, indent, depth)
		return true
	}
	if isNilPointer(v) {
		buf.WriteString("null")
		return true
	}
	buf.WriteString("{}")
	return true
}

func writeJSONObject(buf *bytes.Buffer, keys []string, at func(int) Value, indent string, depth int) {
	var validKeys []string
	var validVals []Value
	for i, k := range keys {
		val := unwrapOpt(at(i))
		switch val.(type) {
		case nil, UndefinedType, Func, *Symbol:
			continue
		}
		if isNilPointer(val) || isFuncValue(val) {
			continue
		}
		validKeys = append(validKeys, k)
		validVals = append(validVals, val)
	}
	if len(validKeys) == 0 {
		buf.WriteString("{}")
		return
	}
	buf.WriteByte('{')
	for i, k := range validKeys {
		if i > 0 {
			buf.WriteByte(',')
		}
		if indent != "" {
			buf.WriteByte('\n')
			buf.WriteString(strings.Repeat(indent, depth+1))
		}
		writeJSONString(buf, k)
		if indent != "" {
			buf.WriteString(": ")
		} else {
			buf.WriteByte(':')
		}
		writeJSON(buf, validVals[i], indent, depth+1)
	}
	if indent != "" {
		buf.WriteByte('\n')
		buf.WriteString(strings.Repeat(indent, depth))
	}
	buf.WriteByte('}')
}

func writeJSONString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r < 0x20 {
				buf.WriteString(`\u00`)
				h := strconv.FormatInt(int64(r), 16)
				if len(h) == 1 {
					buf.WriteByte('0')
				}
				buf.WriteString(h)
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
}

// replaceJSON is JSON.stringify's SerializeJSONProperty walk with a replacer:
// fn is called with each key and value (after toJSON), and the objects and
// arrays the result holds are walked the same way, keeping only the keys in
// allow when it is set.
func replaceJSON(key string, v Value, fn Value, allow map[string]bool) Value {
	v = unwrapOpt(v)
	if m, ok := v.(Methods); ok && m.HasMethod("toJSON") {
		v, _ = m.CallMethod("toJSON", key)
	} else if d, ok := v.(*Date); ok {
		v = d.ToISOString()
	}
	if fn != nil {
		v = unwrapOpt(CallDynamic(fn, key, v))
	}
	if isNilPointer(v) || isFuncValue(v) {
		return v
	}
	object := func(keys []string, at func(int) Value) Value {
		out := NewObject()
		for i, k := range keys {
			if allow != nil && !allow[k] {
				continue
			}
			out.Put(k, replaceJSON(k, at(i), fn, allow))
		}
		return out
	}
	switch x := v.(type) {
	case nil, UndefinedType, NullType, bool, float64, string, Func, *Symbol:
		return v
	case arrayLike:
		items := x.inspectValues()
		out := make([]Value, len(items))
		for i, it := range items {
			out[i] = replaceJSON(strconv.Itoa(i), it, fn, allow)
		}
		return NewArray[Value](out...)
	case *Object:
		return object(x.keys, func(i int) Value { return x.Get(x.keys[i]) })
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, vs := x.inspectRecord()
		return object(ks, func(i int) Value { return vs[i] })
	case Inspectable:
		_, ks, vs := x.InspectFields()
		return object(ks, func(i int) Value { return vs[i] })
	}
	return v
}
