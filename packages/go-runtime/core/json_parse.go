package core

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

// ParsedJSON is data from the JSON grammar, not a general JavaScript object.
// Object members remember the first insertion slot even when a later key
// replaces the value. No prototypes, revivers or getter invocation are assumed.
type ParsedJSON struct {
	Scalar Val
	Object *parsedJSONObject
	Array  *[]ParsedJSON
}

type parsedJSONObject struct {
	names  []Text
	fields map[Text]ParsedJSON
}

func (v ParsedJSON) Own(key Text) (ParsedJSON, bool) {
	if v.Object == nil {
		return ParsedJSON{}, false
	}
	next, ok := v.Object.fields[key]
	return next, ok
}

func (v ParsedJSON) OwnKeys() []Text {
	if v.Object == nil {
		return nil
	}
	keys := slices.Clone(v.Object.names)
	slices.SortStableFunc(keys, func(a, b Text) int {
		ai, aok := jsonSourceArrayIndex(a)
		bi, bok := jsonSourceArrayIndex(b)
		if !aok && !bok {
			return 0
		}
		if !aok {
			return 1
		}
		if !bok || ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
		return 0
	})
	return keys
}

// JSONView adapts validated JSON data to the existing writer. The source
// graph is acyclic by construction; no equality or dynamic method ABI uses
// these temporary traversal views.
func (v ParsedJSON) JSONView() Val {
	if v.Object != nil {
		keys := v.OwnKeys()
		fields := make([]JSONField, 0, len(keys))
		for _, key := range keys {
			child := v.Object.fields[key]
			fields = append(fields, JSONField{Key: key, Read: func() Val { return child.JSONView() }})
		}
		return JSONSnapshotObject(fields)
	}
	if v.Array != nil {
		return Val{Tag: jsonViewTag, Ptr: &typedJSONView{
			length: func() uint32 { return uint32(len(*v.Array)) },
			index:  func(i float64) Val { return (*v.Array)[int(i)].JSONView() },
		}}
	}
	return v.Scalar
}

// SourceLayout keeps only unknown parsed values alive. Declared fields
// will be read from their checked, native storage in the generated record.
func (v ParsedJSON) SourceLayout(known []Text) *JSONSourceLayout {
	keys := v.OwnKeys()
	extra := []JSONField{}
	for _, key := range keys {
		if !slices.Contains(known, key) {
			value := v.Object.fields[key]
			extra = append(extra, JSONField{Key: key, Read: func() Val { return value.JSONView() }})
		}
	}
	return NewJSONSourceLayout(keys, extra)
}

func (v ParsedJSON) ScalarTag() uint8 {
	if v.Object != nil || v.Array != nil {
		return jsonViewTag
	}
	return v.Scalar.Tag
}

func (v ParsedJSON) CheckFailure(want, path Text) *Thrown {
	got := "object"
	if v.Array != nil {
		got = "array"
	} else if v.Object == nil {
		got = v.Scalar.dynamicKindName()
	}
	return ThrowError(NewTypeErrorMessage(asciiText("expected ") + want + asciiText(" at ") + path + asciiText(", got "+got)))
}

// parseIssue keeps an UTF-16 position until the exceptional path formats
// the pinned JSON grammar diagnostic.
type parseIssue struct {
	why string
	at  int
}

func (e *parseIssue) Error() string { return e.why + " at " + strconv.Itoa(e.at) }

type parsedReader struct {
	text Text
	at   int
}

func (p *parsedReader) err(why string) error { return &parseIssue{why, p.at / 2} }
func (p *parsedReader) peek() uint16 {
	if p.at >= len(p.text) {
		return 0xffff
	}
	return p.text.unit(p.at)
}
func (p *parsedReader) take(c uint16) bool {
	if p.peek() != c {
		return false
	}
	p.at += 2
	return true
}
func (p *parsedReader) ws() {
	for {
		switch p.peek() {
		case ' ', '\t', '\r', '\n':
			p.at += 2
		default:
			return
		}
	}
}
func (p *parsedReader) string() (Text, error) {
	p.at += 2
	start := p.at
	var b strings.Builder
	for p.at < len(p.text) {
		c := p.peek()
		switch {
		case c == '"':
			tail := p.text[start:p.at]
			p.at += 2
			if b.Len() == 0 {
				return tail, nil
			}
			b.WriteString(string(tail))
			return Text(b.String()), nil
		case c < 0x20:
			return "", p.err("Bad control character in string literal")
		case c == '\\':
			b.WriteString(string(p.text[start:p.at]))
			p.at += 2
			if p.at >= len(p.text) {
				return "", p.err("Unterminated string")
			}
			c = p.peek()
			switch c {
			case '"', '\\', '/':
				p.at += 2
			case 'b', 'f', 'n', 'r', 't':
				switch c {
				case 'b':
					c = 8
				case 'f':
					c = 12
				case 'n':
					c = 10
				case 'r':
					c = 13
				case 't':
					c = 9
				}
				p.at += 2
			case 'u':
				p.at += 2
				c = 0
				for j := 0; j < 4; j++ {
					v := p.peek()
					switch {
					case v >= '0' && v <= '9':
						v -= '0'
					case v >= 'A' && v <= 'F':
						v -= 'A' - 10
					case v >= 'a' && v <= 'f':
						v -= 'a' - 10
					default:
						return "", p.err("Bad Unicode escape")
					}
					c = (c << 4) | v
					p.at += 2
				}
			default:
				return "", p.err("Bad escaped character")
			}
			b.WriteByte(byte(c >> 8))
			b.WriteByte(byte(c))
			start = p.at
		default:
			p.at += 2
		}
	}
	return "", p.err("Unterminated string")
}
func parsedDigit(c uint16) bool { return c >= '0' && c <= '9' }
func (p *parsedReader) number() (ParsedJSON, error) {
	start := p.at
	p.take('-')
	if !parsedDigit(p.peek()) {
		return ParsedJSON{}, p.err("No number after minus sign")
	}
	if p.take('0') {
		if parsedDigit(p.peek()) {
			return ParsedJSON{}, p.err("Unexpected number")
		}
	} else {
		for parsedDigit(p.peek()) {
			p.at += 2
		}
	}
	if p.take('.') {
		if !parsedDigit(p.peek()) {
			return ParsedJSON{}, p.err("Unterminated fractional number")
		}
		for parsedDigit(p.peek()) {
			p.at += 2
		}
	}
	if p.take('e') || p.take('E') {
		if !p.take('+') {
			p.take('-')
		}
		if !parsedDigit(p.peek()) {
			return ParsedJSON{}, p.err("Exponent part is missing a number")
		}
		for parsedDigit(p.peek()) {
			p.at += 2
		}
	}
	var buf []byte
	for i := start; i < p.at; i += 2 {
		buf = append(buf, p.text[i+1])
	}
	n, e := strconv.ParseFloat(string(buf), 64)
	if e != nil && !errors.Is(e, strconv.ErrRange) {
		return ParsedJSON{}, e
	}
	return ParsedJSON{Scalar: Number(n)}, nil
}
func (p *parsedReader) value(depth int) (ParsedJSON, error) {
	p.ws()
	if p.at >= len(p.text) {
		return ParsedJSON{}, p.err("Unexpected end of JSON input")
	}
	switch c := p.peek(); c {
	case '"':
		t, e := p.string()
		return ParsedJSON{Scalar: TextValue(t)}, e
	case 'n', 't', 'f':
		lit := "null"
		v := Null()
		if c == 't' {
			lit = "true"
			v = Boolean(true)
		}
		if c == 'f' {
			lit = "false"
			v = Boolean(false)
		}
		for i := 0; i < len(lit); i++ {
			if !p.take(uint16(lit[i])) {
				return ParsedJSON{}, p.err("Unexpected token")
			}
		}
		return ParsedJSON{Scalar: v}, nil
	case '[', '{':
		if depth >= 1000 {
			return ParsedJSON{}, p.err("Maximum call stack size exceeded")
		}
		p.at += 2
		p.ws()
		if c == '[' {
			var items []ParsedJSON
			if !p.take(']') {
				for {
					next, e := p.value(depth + 1)
					if e != nil {
						return ParsedJSON{}, e
					}
					items = append(items, next)
					p.ws()
					if p.take(']') {
						break
					}
					if !p.take(',') {
						return ParsedJSON{}, p.err("Expected ',' or ']' after array element")
					}
				}
			}
			return ParsedJSON{Array: &items}, nil
		}
		o := &parsedJSONObject{fields: make(map[Text]ParsedJSON)}
		if !p.take('}') {
			first := true
			for {
				p.ws()
				if p.peek() != '"' {
					if first {
						return ParsedJSON{}, p.err("Expected property name or '}'")
					}
					return ParsedJSON{}, p.err("Expected double-quoted property name")
				}
				first = false
				key, e := p.string()
				if e != nil {
					return ParsedJSON{}, e
				}
				p.ws()
				if !p.take(':') {
					return ParsedJSON{}, p.err("Expected ':' after property name")
				}
				next, e := p.value(depth + 1)
				if e != nil {
					return ParsedJSON{}, e
				}
				if _, has := o.fields[key]; !has {
					o.names = append(o.names, key)
				}
				o.fields[key] = next
				p.ws()
				if p.take('}') {
					break
				}
				if !p.take(',') {
					return ParsedJSON{}, p.err("Expected ',' or '}' after property value")
				}
			}
		}
		return ParsedJSON{Object: o}, nil
	}
	if p.peek() == '-' || parsedDigit(p.peek()) {
		return p.number()
	}
	return ParsedJSON{}, p.err("Unexpected token")
}

func parseJSONText(text Text) (ParsedJSON, error) {
	p := parsedReader{text: text}
	v, e := p.value(0)
	if e != nil {
		return ParsedJSON{}, e
	}
	p.ws()
	if p.at != len(text) {
		return ParsedJSON{}, p.err("Unexpected non-whitespace character after JSON")
	}
	return v, nil
}

func jsonSyntaxLocation(text Text, offset int) (line, column int) {
	line, column = 1, 1
	for i := 0; i < offset*2; i += 2 {
		switch text.unit(i) {
		case '\r':
			if i+2 < offset*2 && text.unit(i+2) == '\n' {
				i += 2
			}
			line++
			column = 1
		case '\n':
			line++
			column = 1
		default:
			column++
		}
	}
	return
}

func (e *parseIssue) located(text Text, what, place string) Text {
	line, column := jsonSyntaxLocation(text, e.at)
	return asciiText(what + place + " at position " + strconv.Itoa(e.at) + " (line " + strconv.Itoa(line) + " column " + strconv.Itoa(column) + ")")
}

func (e *parseIssue) syntaxMessage(text Text) Text {
	if e.why == "Unexpected end of JSON input" {
		return asciiText(e.why)
	}
	if e.why == "Unexpected non-whitespace character after JSON" {
		return e.located(text, e.why, "")
	}
	if e.why != "Unexpected token" {
		return e.located(text, e.why, " in JSON")
	}
	total := len(text) / 2
	if e.at >= total {
		return asciiText("Unexpected end of JSON input")
	}
	unit := text.unit(e.at * 2)
	if unit == '"' {
		return e.located(text, "Unexpected string", " in JSON")
	}
	if unit == '-' || parsedDigit(unit) {
		return e.located(text, "Unexpected number", " in JSON")
	}
	for _, s := range []string{"NaN", "Infinity", "undefined", "[object Object]"} {
		if text == asciiText(s) {
			return asciiText("\"" + s + "\" is not valid JSON")
		}
	}
	from, to := 0, total
	before, after := "", ""
	const context = 10
	if total >= 2*context+1 {
		if e.at < context {
			to = e.at + context
			after = "..."
		} else if e.at < total-context {
			from, to = e.at-context, e.at+context
			before, after = "...", "..."
		} else {
			from = e.at - context
			before = "..."
		}
	}
	return asciiText("Unexpected token '") + text[2*e.at:2*(e.at+1)] +
		asciiText("', "+before+"\"") + text[2*from:2*to] + asciiText("\""+after+" is not valid JSON")
}

// ParseTypedJSON parses JSON data without revivers or JavaScript coercion.
// Errors follow the pinned ScriptC JSON grammar/depth/UTF-16 location rules.
func ParseTypedJSON(input Text) (ParsedJSON, *Thrown) {
	value, err := parseJSONText(input)
	if err == nil {
		return value, nil
	}
	issue, ok := err.(*parseIssue)
	if !ok {
		return ParsedJSON{}, ThrowError(NewSyntaxErrorMessage(asciiText("Unexpected number in JSON")))
	}
	if issue.why == "Maximum call stack size exceeded" {
		return ParsedJSON{}, ThrowError(NewRangeErrorMessage(asciiText(issue.why)))
	}
	return ParsedJSON{}, ThrowError(NewSyntaxErrorMessage(issue.syntaxMessage(input)))
}
