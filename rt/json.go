package rt

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"math"
	"strconv"
	"unicode/utf8"
	"strings"
)

// JSONParse is JSON.parse(text). It preserves object key insertion order by
// decoding JSON objects into *Object and JSON arrays into *Array[Value].
func JSONParse(text string) Value {
	// Duplicate names keep the last value and invalid UTF-8 passes through,
	// as in JS (Go strings may hold any bytes).
	dec := jsontext.NewDecoder(strings.NewReader(text), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	d := jsonDecoder{dec: dec, surrogates: hasSurrogateEscape(text)}
	v, err := d.value()
	if err == nil {
		// One value only: anything after it but whitespace is an error.
		if _, err = dec.ReadToken(); err == io.EOF {
			return v
		} else if err == nil {
			err = errors.New("unexpected non-whitespace character after JSON")
		}
	}
	Throw(&Error{Name: "SyntaxError", Message: err.Error()})
	return nil
}

// jsonDecoder builds JS values from JSON. When the text has \uD800-\uDFFF
// escapes, strings are unquoted here so a lone surrogate stays one (jsontext
// would make it U+FFFD).
type jsonDecoder struct {
	dec        *jsontext.Decoder
	surrogates bool
}

func hasSurrogateEscape(text string) bool {
	for i := 0; ; i++ {
		j := strings.Index(text[i:], `\u`)
		if j < 0 {
			return false
		}
		i += j
		if i+3 < len(text) && (text[i+2] == 'd' || text[i+2] == 'D') && strings.IndexByte("89abcdefABCDEF", text[i+3]) >= 0 {
			return true
		}
	}
}

// str reads a string token.
func (d *jsonDecoder) str() (string, error) {
	if !d.surrogates {
		tok, err := d.dec.ReadToken()
		if err != nil {
			return "", err
		}
		return tok.String(), nil
	}
	raw, err := d.dec.ReadValue()
	if err != nil {
		return "", err
	}
	return unquoteJSON(string(raw)), nil
}

// unquoteJSON unquotes a valid JSON string literal, keeping lone surrogates.
func unquoteJSON(raw string) string {
	raw = raw[1 : len(raw)-1]
	var u []uint16
	b := make([]byte, 0, len(raw))
	flush := func() {
		if len(u) > 0 {
			b = append(b, fromUnits(u)...)
			u = u[:0]
		}
	}
	for i := 0; i < len(raw); {
		c := raw[i]
		if c != '\\' {
			flush()
			b = append(b, c)
			i++
			continue
		}
		e := raw[i+1]
		i += 2
		if e == 'u' {
			n, _ := strconv.ParseUint(raw[i:i+4], 16, 16)
			u = append(u, uint16(n))
			i += 4
			continue
		}
		flush()
		switch e {
		case 'b':
			b = append(b, '\b')
		case 'f':
			b = append(b, '\f')
		case 'n':
			b = append(b, '\n')
		case 'r':
			b = append(b, '\r')
		case 't':
			b = append(b, '\t')
		default: // " \\ /
			b = append(b, e)
		}
	}
	flush()
	return string(b)
}

func (d *jsonDecoder) value() (Value, error) {
	dec := d.dec
	if dec.PeekKind() == '"' {
		return d.str()
	}
	tok, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	switch tok.Kind() {
	case 'n':
		return Null, nil
	case 't':
		return true, nil
	case 'f':
		return false, nil
	case '"':
		return tok.String(), nil
	case '0':
		// Out of range gives ±Inf, as JSON.parse("1e400") is Infinity.
		f, err := tok.Float()
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, err
		}
		return f, nil
	case '[':
		items := []Value{}
		for dec.PeekKind() != ']' {
			v, err := d.value()
			if err != nil {
				return nil, err
			}
			items = append(items, v)
		}
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		return &Array[Value]{Items: items}, nil
	case '{':
		obj := NewObject()
		for dec.PeekKind() != '}' {
			key, err := d.str()
			if err != nil {
				return nil, err
			}
			v, err := d.value()
			if err != nil {
				return nil, err
			}
			obj.Put(key, v)
		}
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		return obj, nil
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
	// An object with toJSON is serialized as what toJSON returns (a Date
	// as its ISO string).
	if m, ok := v.(Methods); ok && m.HasMethod("toJSON") {
		v, _ = m.CallMethod("toJSON", "")
		v = unwrapOpt(v)
	} else if o, ok := v.(*Object); ok {
		if f := o.Get("toJSON"); TypeOf(f) == "function" {
			v = unwrapOpt(CallMethod(o, "toJSON", ""))
		}
	} else if o, ok := v.(Ordered); ok {
		if fn, ok := structGetField(o, "toJSON"); ok && TypeOf(fn) == "function" {
			v = unwrapOpt(CallDynamic(fn, ""))
		}
	} else if f, ok := v.(Fields); ok {
		// A struct with a toJSON function property.
		if fn, ok := f.GetField("toJSON"); ok && TypeOf(fn) == "function" {
			v = unwrapOpt(CallDynamic(fn, ""))
		}
	}
	// A nil Go pointer is an absent (undefined) optional value; a Go function
	// of any signature is a function. Both are skipped like undefined.
	if isNilPointer(v) || isFuncValue(v) {
		return false
	}
	v = asArrayView(v)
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
	case goArray, *MatchArray:
		items, _ := asArrayValues(x)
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
	case Ordered:
		_, ks, vs := structInspect(x)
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
	for i := 0; i < len(s); {
		r, n := decodeWTF8(s[i:])
		if r >= 0xD800 && r <= 0xDFFF {
			// A lone surrogate is escaped (well-formed JSON.stringify).
			buf.WriteString(`\u`)
			buf.WriteString(strconv.FormatInt(int64(r), 16))
			i += n
			continue
		}
		if r == utf8.RuneError && n == 1 {
			buf.WriteByte(s[i])
			i++
			continue
		}
		i += n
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
	case goArray, *MatchArray:
		items, _ := asArrayValues(x)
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
	case Ordered:
		_, ks, vs := structInspect(x)
		return object(ks, func(i int) Value { return vs[i] })
	}
	return v
}
