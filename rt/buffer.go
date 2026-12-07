package rt

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"strings"
	"unicode/utf8"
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
		x.dense()
		out := make([]byte, len(x.Items))
		for i, v := range x.Items {
			out[i] = byte(ToInt32(v))
		}
		return &Bytes{Data: out}
	case goArray, *MatchArray:
		items, _ := asArrayValues(x)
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
		x.dense()
		out := make([]byte, len(x.Items))
		for i, v := range x.Items {
			out[i] = byte(ToInt32(v))
		}
		return &Bytes{Data: out, IsBuffer: true}
	case goArray, *MatchArray:
		items, _ := asArrayValues(x)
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
		return []byte(UTF8(s))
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
		return []byte(UTF8(s))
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
	for _, b := range list.Dense() {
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
		return DecodeUTF8(b.Data)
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
		return DecodeUTF8(b.Data)
	}
}

// JSString formats Buffer/Uint8Array for String(b).
func (b *Bytes) JSString() string {
	if b == nil {
		return "undefined"
	}
	if b.IsBuffer {
		return DecodeUTF8(b.Data)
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
	start, end := fillRange(len(b.Data), bounds)
	v := byte(ToInt32(val))
	for i := start; i < end; i++ {
		b.Data[i] = v
	}
	return b
}

// fillRange is the [start, end) of fill(value, start?, end?) on n elements:
// negative bounds count from the end, both are clamped to 0..n.
func fillRange(n int, bounds []float64) (int, int) {
	at := func(x float64) int {
		i := int(x)
		if i < 0 {
			i += n
		}
		return min(max(i, 0), n)
	}
	start, end := 0, n
	if len(bounds) > 0 {
		start = at(bounds[0])
	}
	if len(bounds) > 1 {
		end = at(bounds[1])
	}
	return start, end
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
	return &Bytes{Data: []byte(UTF8(s)), IsBuffer: false}
}

func (*TextEncoder) GetField(name string) (Value, bool) {
	if name == "encoding" {
		return "utf-8", true
	}
	return nil, false
}
func (*TextEncoder) SetField(string, Value) bool { return false }
func (*TextEncoder) HasMethod(name string) bool  { return name == "encode" }
func (e *TextEncoder) CallMethod(name string, args ...Value) (Value, bool) {
	if name == "encode" {
		s := ""
		if len(args) > 0 && !IsUndefined(args[0]) {
			s = ToString(args[0])
		}
		return e.Encode(s), true
	}
	return nil, false
}

// TextDecoder is the Web/Node TextDecoder.
type TextDecoder struct {
	Encoding string
	pending  []byte
}

func (d *TextDecoder) GetField(name string) (Value, bool) {
	if name == "encoding" {
		return d.Encoding, true
	}
	return nil, false
}
func (*TextDecoder) SetField(string, Value) bool { return false }
func (*TextDecoder) HasMethod(name string) bool  { return name == "decode" }
func (d *TextDecoder) CallMethod(name string, args ...Value) (Value, bool) {
	if name == "decode" {
		return d.Decode(args...), true
	}
	return nil, false
}

func NewTextDecoder(label ...string) *TextDecoder {
	enc := "utf-8"
	if len(label) > 0 && label[0] != "" {
		enc = strings.ToLower(label[0])
	}
	return &TextDecoder{Encoding: enc}
}

// Decode is decoder.decode(input?, { stream? }). With stream: true an
// incomplete UTF-8 sequence at the end is kept for the next call.
func (d *TextDecoder) Decode(args ...Value) string {
	var data []byte
	stream := false
	if len(args) > 0 {
		if b, ok := args[0].(*Bytes); ok && b != nil {
			data = b.Data
		}
	}
	if len(args) > 1 && !IsNullish(args[1]) {
		stream = Truthy(GetProp(args[1], "stream"))
	}
	if len(d.pending) > 0 {
		data = append(append([]byte(nil), d.pending...), data...)
		d.pending = nil
	}
	if stream && (d.Encoding == "" || d.Encoding == "utf-8" || d.Encoding == "utf8") {
		// Hold back a trailing incomplete UTF-8 sequence.
		cut := len(data)
		for i := len(data) - 1; i >= 0 && i >= len(data)-3; i-- {
			c := data[i]
			if c&0xC0 == 0x80 {
				continue
			}
			need := 1
			switch {
			case c&0xE0 == 0xC0:
				need = 2
			case c&0xF0 == 0xE0:
				need = 3
			case c&0xF8 == 0xF0:
				need = 4
			}
			if len(data)-i < need {
				cut = i
			}
			break
		}
		d.pending = append([]byte(nil), data[cut:]...)
		data = data[:cut]
	}
	return BytesFromSlice(data, true).ToString(d.Encoding)
}

// Write is buf.write(string[, offset[, length]][, encoding]): it writes the
// encoded string at offset, at most length bytes and never part of a UTF-8
// character, and returns the number of bytes written.
func (b *Bytes) Write(s string, args ...Value) float64 {
	enc, nums := "utf8", []int{}
	for _, a := range args {
		if str, ok := a.(string); ok {
			enc = strings.ToLower(str)
			break
		}
		if IsNullish(a) {
			continue
		}
		nums = append(nums, int(ToNumber(a)))
	}
	offset := 0
	if len(nums) > 0 {
		offset = nums[0]
	}
	if offset < 0 || offset > len(b.Data) {
		Throw(NewRangeError(`The value of "offset" is out of range.`))
	}
	room := len(b.Data) - offset
	if len(nums) > 1 && nums[1] < room {
		room = max(nums[1], 0)
	}
	data := decodeStringBytes(s, enc)
	if len(data) > room {
		data = data[:room]
		if enc == "utf8" || enc == "utf-8" {
			for len(data) > 0 && !utf8.Valid(data) {
				data = data[:len(data)-1]
			}
		}
	}
	return float64(copy(b.Data[offset:], data))
}

// SetFrom is typedArray.set(source, offset?): it copies an array or typed
// array into this one at offset.
func (b *Bytes) SetFrom(src Value, offset ...float64) {
	off := 0
	if len(offset) > 0 {
		off = int(offset[0])
	}
	var data []byte
	if sb, ok := src.(*Bytes); ok {
		data = sb.Data
	} else {
		for _, v := range IterValues(src) {
			data = append(data, byte(ToInt32(ToNumber(v))))
		}
	}
	if off < 0 || off+len(data) > len(b.Data) {
		Throw(NewRangeError("offset is out of bounds"))
	}
	copy(b.Data[off:], data)
}

// Signed writes and reads: the two's-complement bytes of the unsigned ones.
func (b *Bytes) WriteInt8(val float64, offset ...float64) float64 {
	return b.WriteUInt8(float64(uint8(int8(int64(val)))), offset...)
}
func (b *Bytes) WriteInt16LE(val float64, offset ...float64) float64 {
	return b.WriteUInt16LE(float64(uint16(int16(int64(val)))), offset...)
}
func (b *Bytes) WriteInt16BE(val float64, offset ...float64) float64 {
	return b.WriteUInt16BE(float64(uint16(int16(int64(val)))), offset...)
}
func (b *Bytes) WriteInt32LE(val float64, offset ...float64) float64 {
	return b.WriteUInt32LE(float64(uint32(int32(int64(val)))), offset...)
}
func (b *Bytes) WriteInt32BE(val float64, offset ...float64) float64 {
	return b.WriteUInt32BE(float64(uint32(int32(int64(val)))), offset...)
}
func (b *Bytes) ReadInt8(offset ...float64) float64 {
	return float64(int8(uint8(b.ReadUInt8(offset...))))
}
func (b *Bytes) ReadInt16LE(offset ...float64) float64 {
	return float64(int16(uint16(b.ReadUInt16LE(offset...))))
}
func (b *Bytes) ReadInt16BE(offset ...float64) float64 {
	return float64(int16(uint16(b.ReadUInt16BE(offset...))))
}
func (b *Bytes) ReadInt32LE(offset ...float64) float64 {
	return float64(int32(uint32(b.ReadUInt32LE(offset...))))
}
func (b *Bytes) ReadInt32BE(offset ...float64) float64 {
	return float64(int32(uint32(b.ReadUInt32BE(offset...))))
}

func (b *Bytes) bytes8(offset []float64) []byte {
	i := 0
	if len(offset) > 0 {
		i = int(offset[0])
	}
	if i < 0 || i+8 > len(b.Data) {
		Throw(NewError("Index out of range"))
	}
	return b.Data[i : i+8]
}

// ReadBigUInt64LE and the others read and write 64-bit integers as bigints.
func (b *Bytes) ReadBigUInt64LE(offset ...float64) *BigInt {
	return &BigInt{V: new(big.Int).SetUint64(binary.LittleEndian.Uint64(b.bytes8(offset)))}
}
func (b *Bytes) ReadBigUInt64BE(offset ...float64) *BigInt {
	return &BigInt{V: new(big.Int).SetUint64(binary.BigEndian.Uint64(b.bytes8(offset)))}
}
func (b *Bytes) ReadBigInt64LE(offset ...float64) *BigInt {
	return &BigInt{V: big.NewInt(int64(binary.LittleEndian.Uint64(b.bytes8(offset))))}
}
func (b *Bytes) ReadBigInt64BE(offset ...float64) *BigInt {
	return &BigInt{V: big.NewInt(int64(binary.BigEndian.Uint64(b.bytes8(offset))))}
}

func bigToUint64(v *BigInt) uint64 {
	// (two's complement modulo 2^64, as Node takes a value in range)
	m := new(big.Int).And(v.V, new(big.Int).SetUint64(math.MaxUint64))
	return m.Uint64()
}

func (b *Bytes) WriteBigUInt64LE(v *BigInt, offset ...float64) float64 {
	binary.LittleEndian.PutUint64(b.bytes8(offset), bigToUint64(v))
	return b.offsetAfter(offset, 8)
}
func (b *Bytes) WriteBigUInt64BE(v *BigInt, offset ...float64) float64 {
	binary.BigEndian.PutUint64(b.bytes8(offset), bigToUint64(v))
	return b.offsetAfter(offset, 8)
}
func (b *Bytes) WriteBigInt64LE(v *BigInt, offset ...float64) float64 {
	return b.WriteBigUInt64LE(v, offset...)
}
func (b *Bytes) WriteBigInt64BE(v *BigInt, offset ...float64) float64 {
	return b.WriteBigUInt64BE(v, offset...)
}

func (b *Bytes) offsetAfter(offset []float64, n int) float64 {
	if len(offset) > 0 {
		return offset[0] + float64(n)
	}
	return float64(n)
}
