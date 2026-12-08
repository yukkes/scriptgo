package rt

import (
	"encoding/binary"
	"sync/atomic"
)

// ArrayBuffer / SharedArrayBuffer / DataView / Int32Array support.
type SharedArrayBuffer struct {
	Data []byte
}

func NewSharedArrayBuffer(byteLength float64) *SharedArrayBuffer {
	n := int(byteLength)
	if n < 0 {
		n = 0
	}
	return &SharedArrayBuffer{Data: make([]byte, n)}
}

func (s *SharedArrayBuffer) ByteLength() float64 { return float64(len(s.Data)) }

type Int32Array struct {
	buf  []byte
	data []int32
}

func NewInt32Array(src Value) *Int32Array {
	switch x := src.(type) {
	case *SharedArrayBuffer:
		return &Int32Array{buf: x.Data, data: make([]int32, len(x.Data)/4)}
	case *Bytes:
		return &Int32Array{buf: x.Data, data: make([]int32, len(x.Data)/4)}
	case float64:
		n := int(x)
		if n < 0 {
			n = 0
		}
		return &Int32Array{buf: make([]byte, n*4), data: make([]int32, n)}
	}
	return &Int32Array{}
}

func (a *Int32Array) Length() float64 { return float64(len(a.data)) }
func (a *Int32Array) At(i float64) float64 {
	idx := int(i)
	if idx < 0 || idx >= len(a.data) {
		return 0
	}
	return float64(atomic.LoadInt32(&a.data[idx]))
}
func (a *Int32Array) Set(i float64, v float64) {
	idx := int(i)
	if idx >= 0 && idx < len(a.data) {
		iv := int32(v)
		atomic.StoreInt32(&a.data[idx], iv)
		if idx*4+4 <= len(a.buf) {
			binary.LittleEndian.PutUint32(a.buf[idx*4:], uint32(iv))
		}
	}
}

func AtomicsStore(arr *Int32Array, idx float64, val float64) float64 {
	if arr != nil {
		arr.Set(idx, val)
	}
	return val
}

func AtomicsLoad(arr *Int32Array, idx float64) float64 {
	if arr != nil {
		return arr.At(idx)
	}
	return 0
}

type DataView struct {
	Data       []byte
	ByteOffset int
	ByteLength int
}

func NewDataView(buf Value, byteOffset ...float64) *DataView {
	var data []byte
	switch b := buf.(type) {
	case *Bytes:
		data = b.Data
	case *SharedArrayBuffer:
		data = b.Data
	}
	off := 0
	if len(byteOffset) > 0 {
		off = int(byteOffset[0])
	}
	length := len(data) - off
	if len(byteOffset) > 1 {
		length = int(byteOffset[1])
	}
	if off < 0 {
		off = 0
	}
	if length < 0 || off+length > len(data) {
		length = len(data) - off
	}
	return &DataView{Data: data, ByteOffset: off, ByteLength: length}
}

func (d *DataView) GetUint8(offset float64) float64 {
	i := d.ByteOffset + int(offset)
	if i < 0 || i >= len(d.Data) {
		return 0
	}
	return float64(d.Data[i])
}

func (d *DataView) GetUint16(offset float64, littleEndian ...bool) float64 {
	i := d.ByteOffset + int(offset)
	if i < 0 || i+2 > len(d.Data) {
		return 0
	}
	if len(littleEndian) > 0 && littleEndian[0] {
		return float64(binary.LittleEndian.Uint16(d.Data[i:]))
	}
	return float64(binary.BigEndian.Uint16(d.Data[i:]))
}

func (d *DataView) GetUint32(offset float64, littleEndian ...bool) float64 {
	i := d.ByteOffset + int(offset)
	if i < 0 || i+4 > len(d.Data) {
		return 0
	}
	if len(littleEndian) > 0 && littleEndian[0] {
		return float64(binary.LittleEndian.Uint32(d.Data[i:]))
	}
	return float64(binary.BigEndian.Uint32(d.Data[i:]))
}

func (d *DataView) GetInt32(offset float64, littleEndian ...bool) float64 {
	i := d.ByteOffset + int(offset)
	if i < 0 || i+4 > len(d.Data) {
		return 0
	}
	if len(littleEndian) > 0 && littleEndian[0] {
		return float64(int32(binary.LittleEndian.Uint32(d.Data[i:])))
	}
	return float64(int32(binary.BigEndian.Uint32(d.Data[i:])))
}

func (d *DataView) SetUint32(offset float64, val float64, littleEndian ...bool) {
	i := d.ByteOffset + int(offset)
	if i < 0 || i+4 > len(d.Data) {
		return
	}
	if len(littleEndian) > 0 && littleEndian[0] {
		binary.LittleEndian.PutUint32(d.Data[i:], uint32(val))
	} else {
		binary.BigEndian.PutUint32(d.Data[i:], uint32(val))
	}
}

func (d *DataView) SetBigUint64(offset float64, val *BigInt, littleEndian ...bool) {
	i := d.ByteOffset + int(offset)
	if i < 0 || i+8 > len(d.Data) || val == nil {
		return
	}
	u := val.V.Uint64()
	if len(littleEndian) > 0 && littleEndian[0] {
		binary.LittleEndian.PutUint64(d.Data[i:], u)
	} else {
		binary.BigEndian.PutUint64(d.Data[i:], u)
	}
}

// Uint16Array is a minimal JS Uint16Array.
type Uint16Array struct {
	Data []uint16
}

func NewUint16Array(arg ...Value) *Uint16Array {
	if len(arg) == 0 {
		return &Uint16Array{}
	}
	if n, ok := arg[0].(float64); ok {
		sz := int(n)
		if sz < 0 {
			sz = 0
		}
		return &Uint16Array{Data: make([]uint16, sz)}
	}
	raw := IterValues(arg[0])
	out := make([]uint16, len(raw))
	for i, v := range raw {
		out[i] = uint16(ToNumber(v))
	}
	return &Uint16Array{Data: out}
}

func (u *Uint16Array) Length() float64 { return float64(len(u.Data)) }
func (u *Uint16Array) At(i float64) float64 {
	idx := int(i)
	if idx < 0 || idx >= len(u.Data) {
		return 0
	}
	return float64(u.Data[idx])
}
func (u *Uint16Array) Set(i float64, v float64) {
	idx := int(i)
	if idx >= 0 && idx < len(u.Data) {
		u.Data[idx] = uint16(v)
	}
}

// Blob is a minimal Web/Node Blob container.
type Blob struct {
	Data []byte
	Type string
	Size float64
}

func NewBlob(parts ...Value) *Blob {
	var data []byte
	if len(parts) > 0 && !IsNullish(parts[0]) {
		for _, p := range IterValues(parts[0]) {
			switch x := p.(type) {
			case string:
				data = append(data, x...)
			case *Bytes:
				if x != nil {
					data = append(data, x.Data...)
				}
			case *Blob:
				if x != nil {
					data = append(data, x.Data...)
				}
			default:
				data = append(data, ToString(p)...)
			}
		}
	}
	typ := ""
	if len(parts) > 1 && !IsNullish(parts[1]) {
		if t := GetProp(parts[1], "type"); !IsNullish(t) {
			typ = ToString(t)
		}
	}
	return &Blob{Data: data, Type: typ, Size: float64(len(data))}
}

func (b *Blob) Text() *Promise[string] { return PromiseResolve(DecodeUTF8(b.Data)) }
func (b *Blob) ArrayBuffer() *Promise[*Bytes] {
	return PromiseResolve(BytesFromSlice(append([]byte(nil), b.Data...), false))
}
func (b *Blob) Bytes() *Promise[*Bytes] { return b.ArrayBuffer() }

// Float32Array is a minimal JS Float32Array.
type Float32Array struct {
	Data []float32
}

func NewFloat32Array(arg ...Value) *Float32Array {
	if len(arg) == 0 {
		return &Float32Array{}
	}
	if n, ok := arg[0].(float64); ok {
		sz := int(n)
		if sz < 0 {
			sz = 0
		}
		return &Float32Array{Data: make([]float32, sz)}
	}
	raw := IterValues(arg[0])
	out := make([]float32, len(raw))
	for i, v := range raw {
		out[i] = float32(ToNumber(v))
	}
	return &Float32Array{Data: out}
}

func (f *Float32Array) Length() float64 { return float64(len(f.Data)) }
func (f *Float32Array) At(i float64) float64 {
	idx := int(i)
	if idx < 0 || idx >= len(f.Data) {
		return 0
	}
	return float64(f.Data[idx])
}
func (f *Float32Array) Set(i float64, v float64) {
	idx := int(i)
	if idx >= 0 && idx < len(f.Data) {
		f.Data[idx] = float32(v)
	}
}

// Fill is fill(value, start?, end?).
func (f *Float32Array) Fill(v float64, bounds ...float64) *Float32Array {
	start, end := fillRange(len(f.Data), bounds)
	fv := float32(v)
	for i := start; i < end; i++ {
		f.Data[i] = fv
	}
	return f
}

// IsArrayBufferView is ArrayBuffer.isView(v): typed arrays and DataViews.
func IsArrayBufferView(v Value) bool {
	switch v.(type) {
	case *Bytes, *Int32Array, *Float32Array, *Uint16Array, *DataView:
		return true
	}
	return false
}
