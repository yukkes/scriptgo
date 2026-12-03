// Package zlib implements Node.js node:zlib.
package nodezlib

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"hash/crc32"
	"io"

	"scriptgo/rt"
)

func toBytes(v rt.Value) []byte {
	switch x := v.(type) {
	case string:
		return []byte(x)
	case *rt.Bytes:
		return x.Data
	default:
		return []byte(rt.ToString(v))
	}
}

func GzipSync(data rt.Value) *rt.Bytes {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, err := w.Write(toBytes(data))
	rt.Must0(err)
	rt.Must0(w.Close())
	return rt.BytesFromSlice(buf.Bytes(), true)
}

func GunzipSync(data rt.Value) *rt.Bytes {
	r, err := gzip.NewReader(bytes.NewReader(toBytes(data)))
	rt.Must0(err)
	defer r.Close()
	out, err := io.ReadAll(r)
	rt.Must0(err)
	return rt.BytesFromSlice(out, true)
}

func DeflateSync(data rt.Value) *rt.Bytes {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	_, err := w.Write(toBytes(data))
	rt.Must0(err)
	rt.Must0(w.Close())
	return rt.BytesFromSlice(buf.Bytes(), true)
}

func InflateSync(data rt.Value) *rt.Bytes {
	r, err := zlib.NewReader(bytes.NewReader(toBytes(data)))
	rt.Must0(err)
	defer r.Close()
	out, err := io.ReadAll(r)
	rt.Must0(err)
	return rt.BytesFromSlice(out, true)
}

// DeflateRawSync is zlib.deflateRawSync: raw DEFLATE without a zlib header.
func DeflateRawSync(data rt.Value, _ ...rt.Value) *rt.Bytes {
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.DefaultCompression)
	rt.Must0(err)
	_, err = w.Write(toBytes(data))
	rt.Must0(err)
	rt.Must0(w.Close())
	return rt.BytesFromSlice(buf.Bytes(), true)
}

// InflateRawSync is zlib.inflateRawSync.
func InflateRawSync(data rt.Value, _ ...rt.Value) *rt.Bytes {
	out, err := io.ReadAll(flate.NewReader(bytes.NewReader(toBytes(data))))
	rt.Must0(err)
	return rt.BytesFromSlice(out, true)
}

// Crc32 is zlib.crc32(data, value?).
func Crc32(data rt.Value, value ...float64) float64 {
	var init uint32
	if len(value) > 0 {
		init = uint32(value[0])
	}
	return float64(crc32.Update(init, crc32.IEEETable, toBytes(data)))
}

// ZstdDecompressSync is zlib.zstdDecompressSync(data, options?).
func ZstdDecompressSync(_ rt.Value, _ ...rt.Value) *rt.Bytes {
	rt.Throw(rt.NewError("zlib.zstdDecompressSync is not supported"))
	return rt.BytesFromSlice(nil, true)
}
