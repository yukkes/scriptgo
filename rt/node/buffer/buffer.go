// Package nodebuffer implements Node.js node:buffer.
package nodebuffer

import "scriptgo/rt"

type bufferNS struct{}

// Buffer provides the static Buffer.* methods via `import { Buffer } from "node:buffer"`.
var Buffer = &bufferNS{}

func (*bufferNS) From(src rt.Value, encoding ...string) *rt.Bytes {
	return rt.BufferFrom(src, encoding...)
}
func (*bufferNS) Alloc(size float64, fill ...rt.Value) *rt.Bytes {
	return rt.BufferAlloc(size, fill...)
}
func (*bufferNS) AllocUnsafe(size float64) *rt.Bytes {
	return rt.BufferAlloc(size)
}
func (*bufferNS) Concat(list *rt.Array[*rt.Bytes], totalLength ...float64) *rt.Bytes {
	return rt.BufferConcat(list, totalLength...)
}
func (*bufferNS) ByteLength(v rt.Value, encoding ...string) float64 {
	return rt.BufferByteLength(v, encoding...)
}
func (*bufferNS) IsBuffer(v rt.Value) bool {
	return rt.BufferIsBuffer(v)
}

func (*bufferNS) HasMethod(name string) bool {
	switch name {
	case "from", "alloc", "allocUnsafe", "concat", "byteLength", "isBuffer":
		return true
	}
	return false
}

func (b *bufferNS) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "from":
		if len(args) == 0 {
			return rt.BufferFrom(rt.Undefined), true
		}
		if len(args) > 1 && !rt.IsNullish(args[1]) {
			return b.From(args[0], rt.ToString(args[1])), true
		}
		return b.From(args[0]), true
	case "alloc":
		if len(args) == 0 {
			return b.Alloc(0), true
		}
		return b.Alloc(rt.ToNumber(args[0]), args[1:]...), true
	case "allocUnsafe":
		if len(args) == 0 {
			return b.AllocUnsafe(0), true
		}
		return b.AllocUnsafe(rt.ToNumber(args[0])), true
	case "concat":
		if len(args) == 0 {
			return rt.BufferConcat(rt.NewArray[*rt.Bytes]()), true
		}
		arr := rt.AsArray[*rt.Bytes](args[0], func(v rt.Value) *rt.Bytes {
			if bs, ok := v.(*rt.Bytes); ok {
				return bs
			}
			return rt.BufferFrom(v)
		})
		if len(args) > 1 && !rt.IsNullish(args[1]) {
			return b.Concat(arr, rt.ToNumber(args[1])), true
		}
		return b.Concat(arr), true
	case "byteLength":
		if len(args) == 0 {
			return 0.0, true
		}
		if len(args) > 1 && !rt.IsNullish(args[1]) {
			return b.ByteLength(args[0], rt.ToString(args[1])), true
		}
		return b.ByteLength(args[0]), true
	case "isBuffer":
		if len(args) == 0 {
			return false, true
		}
		return b.IsBuffer(args[0]), true
	}
	return nil, false
}

// ConstantsT is buffer.constants.
type ConstantsT struct {
	MAX_LENGTH        float64
	MAX_STRING_LENGTH float64
}

// Constants is buffer.constants (V8 limits on 64-bit platforms).
var Constants = &ConstantsT{MAX_LENGTH: 9007199254740991, MAX_STRING_LENGTH: 536870888}

func (c *ConstantsT) GetField(name string) (rt.Value, bool) {
	switch name {
	case "MAX_LENGTH":
		return c.MAX_LENGTH, true
	case "MAX_STRING_LENGTH":
		return c.MAX_STRING_LENGTH, true
	}
	return nil, false
}
func (c *ConstantsT) SetField(string, rt.Value) bool { return false }
