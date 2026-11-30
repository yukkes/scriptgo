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

// ConstantsNS is buffer.constants.
type ConstantsNS struct {
	MAX_LENGTH        float64
	MAX_STRING_LENGTH float64
}

// Constants mirrors Node 24 on 64-bit platforms.
var Constants = &ConstantsNS{MAX_LENGTH: 9007199254740991, MAX_STRING_LENGTH: 536870888}

func (c *ConstantsNS) GetField(name string) (rt.Value, bool) {
	switch name {
	case "MAX_LENGTH":
		return c.MAX_LENGTH, true
	case "MAX_STRING_LENGTH":
		return c.MAX_STRING_LENGTH, true
	}
	return nil, false
}
func (c *ConstantsNS) SetField(string, rt.Value) bool { return false }

// Blob is the global Blob re-exported by node:buffer.
var Blob = rt.NewBlob
