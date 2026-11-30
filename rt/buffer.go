package rt

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

// Bytes is the shared zero-copy []byte representation for both Uint8Array and
// Node.js Buffer. Go libraries (x/image, crypto, zlib, net/http, wazero) can
// read and write Data directly without copying.
type Bytes struct {
	Data     []byte
	IsBuffer bool
}

// BytesFromSlice wraps a Go []byte without copying.
func BytesFromSlice(data []byte, isBuf bool) *Bytes {
	if data == nil {
		data = []byte{}
	}
	return &Bytes{Data: data, IsBuffer: isBuf}
}

// NewUint8Array constructs a Uint8Array from a length, *Bytes, or *Array[float64].
func NewUint8Array(arg ...Value) *Bytes {
	if len(arg) == 0 {
		return &Bytes{Data: []byte{}}
	}
	switch x := arg[0].(type) {
	case float64:
		n := int(x)
		if n < 0 {
			n = 0
		}
		return &Bytes{Data: make([]byte, n)}
	case *Bytes:
		start := 0
		if len(arg) > 1 {
			start = int(ToNumber(arg[1]))
		}
		end := len(x.Data)
		if len(arg) > 2 {
			end = start + int(ToNumber(arg[2]))
		}
		if start < 0 {
			start = 0
		}
		if end > len(x.Data) {
			end = len(x.Data)
		}
		if start > end {
			start = end
		}
		return &Bytes{Data: append([]byte(nil), x.Data[start:end]...)}
	case *Array[float64]:
		out := make([]byte, len(x.Items))
		for i, v := range x.Items {
			out[i] = byte(ToInt32(v))
		}
		return &Bytes{Data: out}
	case arrayLike:
		items := x.inspectValues()
		out := make([]byte, len(items))
		for i, v := range items {
			out[i] = byte(ToInt32(ToNumber(v)))
		}
		return &Bytes{Data: out}
	}
	return &Bytes{Data: []byte{}}
}

// BufferFrom is Buffer.from(input, encoding?).
func BufferFrom(src Value, encoding ...string) *Bytes {
	enc := "utf8"
	if len(encoding) > 0 && encoding[0] != "" {
		enc = strings.ToLower(encoding[0])
	}
	switch x := src.(type) {
	case string:
		return &Bytes{Data: decodeStringBytes(x, enc), IsBuffer: true}
	case *Bytes:
		return &Bytes{Data: append([]byte(nil), x.Data...), IsBuffer: true}
	case *Array[float64]:
		out := make([]byte, len(x.Items))
		for i, v := range x.Items {
			out[i] = byte(ToInt32(v))
		}
		return &Bytes{Data: out, IsBuffer: true}
	case arrayLike:
		items := x.inspectValues()
		out := make([]byte, len(items))
		for i, v := range items {
			out[i] = byte(ToInt32(ToNumber(v)))
		}
		return &Bytes{Data: out, IsBuffer: true}
	}
	Throw(NewTypeError("Buffer.from: unsupported input"))
	return nil
}

func decodeStringBytes(s, enc string) []byte {
	switch enc {
	case "utf8", "utf-8":
		return []byte(s)
	case "hex":
		// Node parses valid hex pairs up to first invalid pair.
		n := len(s) &^ 1
		b, err := hex.DecodeString(s[:n])
		if err != nil {
			return []byte{}
		}
		return b
	case "base64":
		cleaned := strings.TrimSpace(s)
		if rem := len(cleaned) % 4; rem != 0 {
			cleaned += strings.Repeat("=", 4-rem)
		}
		b, err := base64.StdEncoding.DecodeString(cleaned)
		if err != nil {
			b, _ = base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "="))
		}
		return b
	case "base64url":
		b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(strings.TrimSpace(s), "="))
		if err != nil {
			return []byte{}
		}
		return b
	case "latin1", "binary", "ascii":
		out := make([]byte, len([]rune(s)))
		for i, r := range []rune(s) {
			out[i] = byte(r)
		}
		return out
	default:
		return []byte(s)
	}
}

// BufferAlloc is Buffer.alloc(size, fill?).
func BufferAlloc(size float64, fill ...Value) *Bytes {
	n := int(size)
	if n < 0 {
		n = 0
	}
	b := make([]byte, n)
	if len(fill) > 0 && !IsUndefined(fill[0]) && n > 0 {
		var pat []byte
		switch f := fill[0].(type) {
		case float64:
			pat = []byte{byte(ToInt32(f))}
		case string:
			pat = []byte(f)
		case *Bytes:
			pat = f.Data
		}
		if len(pat) > 0 {
			for i := 0; i < n; i++ {
				b[i] = pat[i%len(pat)]
			}
		}
	}
	return &Bytes{Data: b, IsBuffer: true}
}

// BufferConcat is Buffer.concat(list, totalLength?).
func BufferConcat(list *Array[*Bytes], totalLength ...float64) *Bytes {
	total := 0
	for _, b := range list.Items {
		if b != nil {
			total += len(b.Data)
		}
	}
	if len(totalLength) > 0 {
		total = int(totalLength[0])
		if total < 0 {
			total = 0
		}
	}
	out := make([]byte, total)
	pos := 0
	for _, b := range list.Items {
		if b == nil || pos >= total {
			continue
		}
		n := copy(out[pos:], b.Data)
		pos += n
	}
	return &Bytes{Data: out, IsBuffer: true}
}

// BufferByteLength is Buffer.byteLength(str, encoding?).
func BufferByteLength(v Value, encoding ...string) float64 {
	if b, ok := v.(*Bytes); ok {
		return float64(len(b.Data))
	}
	enc := "utf8"
	if len(encoding) > 0 && encoding[0] != "" {
		enc = strings.ToLower(encoding[0])
	}
	return float64(len(decodeStringBytes(ToString(v), enc)))
}

// BufferIsBuffer is Buffer.isBuffer(v).
func BufferIsBuffer(v Value) bool {
	b, ok := v.(*Bytes)
	return ok && b.IsBuffer
}

// Length / ByteLength return the byte length.
func (b *Bytes) Length() float64     { return float64(len(b.Data)) }
func (b *Bytes) ByteLength() float64 { return float64(len(b.Data)) }

// At reads byte i.
func (b *Bytes) At(i float64) float64 {
	n := int(i)
	if float64(n) != i || n < 0 || n >= len(b.Data) {
		return 0
	}
	return float64(b.Data[n])
}

// Set writes byte i.
func (b *Bytes) Set(i, v float64) {
	n := int(i)
	if n >= 0 && n < len(b.Data) {
		b.Data[n] = byte(ToInt32(v))
	}
}

// Subarray returns a view sharing the underlying byte slice.
func (b *Bytes) Subarray(args ...float64) *Bytes {
	start, end := sliceBounds(len(b.Data), args)
	return &Bytes{Data: b.Data[start:end], IsBuffer: b.IsBuffer}
}

// Slice returns a copied slice.
func (b *Bytes) Slice(args ...float64) *Bytes {
	start, end := sliceBounds(len(b.Data), args)
	return &Bytes{Data: append([]byte(nil), b.Data[start:end]...), IsBuffer: b.IsBuffer}
}

// Equals is Buffer.prototype.equals.
func (b *Bytes) Equals(other *Bytes) bool {
	if other == nil {
		return false
	}
	return bytes.Equal(b.Data, other.Data)
}

func (b *Bytes) ReadUInt8(offset ...float64) float64 {
	i := 0
	if len(offset) > 0 {
		i = int(offset[0])
	}
	if i < 0 || i >= len(b.Data) {
		Throw(NewError("Index out of range"))
	}
	return float64(b.Data[i])
}

func (b *Bytes) ReadUInt16BE(offset ...float64) float64 {
	i := 0
	if len(offset) > 0 {
		i = int(offset[0])
	}
	if i < 0 || i+2 > len(b.Data) {
		Throw(NewError("Index out of range"))
	}
	return float64(binary.BigEndian.Uint16(b.Data[i : i+2]))
}

func (b *Bytes) ReadUInt16LE(offset ...float64) float64 {
	i := 0
	if len(offset) > 0 {
		i = int(offset[0])
	}
	if i < 0 || i+2 > len(b.Data) {
		Throw(NewError("Index out of range"))
	}
	return float64(binary.LittleEndian.Uint16(b.Data[i : i+2]))
}

func (b *Bytes) ReadUInt32BE(offset ...float64) float64 {
	i := 0
	if len(offset) > 0 {
		i = int(offset[0])
	}
	if i < 0 || i+4 > len(b.Data) {
		Throw(NewError("Index out of range"))
	}
	return float64(binary.BigEndian.Uint32(b.Data[i : i+4]))
}

func (b *Bytes) ReadUInt32LE(offset ...float64) float64 {
	i := 0
	if len(offset) > 0 {
		i = int(offset[0])
	}
	if i < 0 || i+4 > len(b.Data) {
		Throw(NewError("Index out of range"))
	}
	return float64(binary.LittleEndian.Uint32(b.Data[i : i+4]))
}

// ToString encodes the bytes using utf8 (default), hex, base64, base64url, latin1, or ascii.
func (b *Bytes) ToString(encoding ...string) string {
	enc := "utf8"
	if len(encoding) > 0 && encoding[0] != "" {
		enc = strings.ToLower(encoding[0])
	}
	switch enc {
	case "utf8", "utf-8":
		return string(b.Data)
	case "hex":
		return hex.EncodeToString(b.Data)
	case "base64":
		return base64.StdEncoding.EncodeToString(b.Data)
	case "base64url":
		return base64.RawURLEncoding.EncodeToString(b.Data)
	case "latin1", "binary":
		runes := make([]rune, len(b.Data))
		for i, c := range b.Data {
			runes[i] = rune(c)
		}
		return string(runes)
	case "ascii":
		out := make([]byte, len(b.Data))
		for i, c := range b.Data {
			out[i] = c & 0x7f
		}
		return string(out)
	default:
		return string(b.Data)
	}
}

// JSString formats Buffer/Uint8Array for String(b).
func (b *Bytes) JSString() string {
	if b.IsBuffer {
		return string(b.Data)
	}
	parts := make([]string, len(b.Data))
	for i, c := range b.Data {
		parts[i] = NumberToString(float64(c))
	}
	return strings.Join(parts, ",")
}

// InspectBytes formats Buffer/Uint8Array like Node's console.log.
func (b *Bytes) InspectBytes() string {
	if b.IsBuffer {
		if len(b.Data) == 0 {
			return "<Buffer >"
		}
		parts := make([]string, len(b.Data))
		for i, c := range b.Data {
			parts[i] = fmt.Sprintf("%02x", c)
		}
		return "<Buffer " + strings.Join(parts, " ") + ">"
	}
	if len(b.Data) == 0 {
		return "Uint8Array(0) []"
	}
	parts := make([]string, len(b.Data))
	for i, c := range b.Data {
		parts[i] = fmt.Sprintf("%d", c)
	}
	return fmt.Sprintf("Uint8Array(%d) [ %s ]", len(b.Data), strings.Join(parts, ", "))
}

func (b *Bytes) WriteUInt8(val float64, offset ...float64) float64 {
	i := 0
	if len(offset) > 0 {
		i = int(offset[0])
	}
	if i >= 0 && i < len(b.Data) {
		b.Data[i] = byte(val)
	}
	return float64(i + 1)
}

func (b *Bytes) WriteUInt16LE(val float64, offset ...float64) float64 {
	i := 0
	if len(offset) > 0 {
		i = int(offset[0])
	}
	if i >= 0 && i+2 <= len(b.Data) {
		binary.LittleEndian.PutUint16(b.Data[i:i+2], uint16(val))
	}
	return float64(i + 2)
}

func (b *Bytes) WriteUInt16BE(val float64, offset ...float64) float64 {
	i := 0
	if len(offset) > 0 {
		i = int(offset[0])
	}
	if i >= 0 && i+2 <= len(b.Data) {
		binary.BigEndian.PutUint16(b.Data[i:i+2], uint16(val))
	}
	return float64(i + 2)
}

func (b *Bytes) WriteUInt32BE(val float64, offset ...float64) float64 {
	i := 0
	if len(offset) > 0 {
		i = int(offset[0])
	}
	if i >= 0 && i+4 <= len(b.Data) {
		binary.BigEndian.PutUint32(b.Data[i:i+4], uint32(val))
	}
	return float64(i + 4)
}

func (b *Bytes) WriteUInt32LE(val float64, offset ...float64) float64 {
	i := 0
	if len(offset) > 0 {
		i = int(offset[0])
	}
	if i >= 0 && i+4 <= len(b.Data) {
		binary.LittleEndian.PutUint32(b.Data[i:i+4], uint32(val))
	}
	return float64(i + 4)
}

func (b *Bytes) Fill(val float64, bounds ...float64) *Bytes {
	n := len(b.Data)
	start, end := 0, n
	if len(bounds) > 0 {
		start = int(bounds[0])
		if start < 0 {
			start += n
		}
		if start < 0 {
			start = 0
		}
		if start > n {
			start = n
		}
	}
	if len(bounds) > 1 {
		end = int(bounds[1])
		if end < 0 {
			end += n
		}
		if end < 0 {
			end = 0
		}
		if end > n {
			end = n
		}
	}
	v := byte(ToInt32(val))
	for i := start; i < end; i++ {
		b.Data[i] = v
	}
	return b
}

func (b *Bytes) IndexOf(val Value, byteOffset ...float64) float64 {
	start := 0
	if len(byteOffset) > 0 {
		start = int(byteOffset[0])
		if start < 0 {
			start += len(b.Data)
		}
		if start < 0 {
			start = 0
		}
	}
	if start > len(b.Data) {
		return -1
	}
	var needle []byte
	switch x := val.(type) {
	case float64:
		needle = []byte{byte(ToInt32(x))}
	case string:
		needle = []byte(x)
	case *Bytes:
		needle = x.Data
	default:
		return -1
	}
	idx := bytes.Index(b.Data[start:], needle)
	if idx < 0 {
		return -1
	}
	return float64(start + idx)
}

// TextEncoder is the Web/Node TextEncoder.
type TextEncoder struct{}

func NewTextEncoder() *TextEncoder { return &TextEncoder{} }

func (e *TextEncoder) Encode(s string) *Bytes {
	return &Bytes{Data: []byte(s), IsBuffer: false}
}

// TextDecoder is the Web/Node TextDecoder, including streaming decode.
type TextDecoder struct {
	Encoding  string
	Fatal     bool
	IgnoreBOM bool
	pending   []byte
	sawData   bool
}

// NewTextDecoder is new TextDecoder(label?, { fatal?, ignoreBOM? }).
func NewTextDecoder(args ...Value) *TextDecoder {
	enc := "utf-8"
	if len(args) > 0 && !IsNullish(args[0]) {
		if l := ToString(args[0]); l != "" {
			enc = strings.ToLower(l)
		}
	}
	if enc == "utf8" {
		enc = "utf-8"
	}
	d := &TextDecoder{Encoding: enc}
	if len(args) > 1 && !IsNullish(args[1]) {
		d.Fatal = Truthy(GetProp(args[1], "fatal"))
		d.IgnoreBOM = Truthy(GetProp(args[1], "ignoreBOM"))
	}
	return d
}

// Decode is decoder.decode(input?, { stream? }). With stream: true an
// incomplete trailing UTF-8 sequence is kept for the next call.
func (d *TextDecoder) Decode(args ...Value) string {
	var data []byte
	if len(args) > 0 && !IsNullish(args[0]) {
		switch x := args[0].(type) {
		case *Bytes:
			data = x.Data
		case string:
			data = []byte(x)
		}
	}
	stream := len(args) > 1 && !IsNullish(args[1]) && Truthy(GetProp(args[1], "stream"))
	if d.Encoding != "utf-8" {
		return BytesFromSlice(data, true).ToString(d.Encoding)
	}
	buf := append(d.pending, data...)
	d.pending = nil
	if stream {
		// Keep an incomplete trailing sequence (at most 3 bytes).
		cut := len(buf)
		for i := len(buf) - 1; i >= 0 && i >= len(buf)-3; i-- {
			b := buf[i]
			if b&0xC0 == 0x80 {
				continue
			}
			if b >= 0xC0 {
				need := 2
				if b >= 0xF0 {
					need = 4
				} else if b >= 0xE0 {
					need = 3
				}
				if len(buf)-i < need {
					cut = i
				}
			}
			break
		}
		d.pending = append([]byte(nil), buf[cut:]...)
		buf = buf[:cut]
	}
	if !d.IgnoreBOM && !d.sawData && len(buf) >= 3 && buf[0] == 0xEF && buf[1] == 0xBB && buf[2] == 0xBF {
		buf = buf[3:]
	}
	if len(buf) > 0 {
		d.sawData = true
	}
	if !stream {
		d.sawData = false
	}
	return BytesFromSlice(buf, true).ToString("utf-8")
}
