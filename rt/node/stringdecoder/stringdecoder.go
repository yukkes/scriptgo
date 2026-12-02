package stringdecoder

import (
	"unicode/utf8"

	"scriptgo/rt"
)

// StringDecoder decodes Buffer/Uint8Array chunks into UTF-8 strings without
// splitting multi-byte UTF-8 sequences across chunks.
type StringDecoder struct {
	Encoding string
	pending  []byte
}

func NewStringDecoder(encoding ...string) *StringDecoder {
	enc := "utf8"
	if len(encoding) > 0 && encoding[0] != "" {
		enc = encoding[0]
	}
	return &StringDecoder{Encoding: enc}
}

func (d *StringDecoder) Write(buf rt.Value) string {
	var data []byte
	switch b := buf.(type) {
	case *rt.Bytes:
		if b != nil {
			data = b.Data
		}
	case string:
		data = []byte(b)
	}
	if len(d.pending) > 0 {
		combined := make([]byte, len(d.pending)+len(data))
		copy(combined, d.pending)
		copy(combined[len(d.pending):], data)
		data = combined
		d.pending = nil
	}
	if len(data) == 0 {
		return ""
	}
	// Hold back any incomplete trailing UTF-8 sequence (at most 3 bytes).
	end := len(data)
	for back := 1; back <= 3 && back <= len(data); back++ {
		idx := len(data) - back
		b := data[idx]
		if b < 0x80 {
			break
		}
		if b&0xC0 == 0xC0 { // lead byte
			if !utf8.FullRune(data[idx:]) {
				d.pending = append([]byte(nil), data[idx:]...)
				end = idx
			}
			break
		}
	}
	return rt.DecodeUTF8(data[:end])
}

func (d *StringDecoder) End(buf ...rt.Value) string {
	var out string
	if len(buf) > 0 && !rt.IsNullish(buf[0]) {
		out = d.Write(buf[0])
	}
	if len(d.pending) > 0 {
		// An incomplete character at the end is one U+FFFD.
		out += "\uFFFD"
		d.pending = nil
	}
	return out
}
