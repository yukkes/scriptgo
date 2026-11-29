// Package zlib implements Node.js node:zlib.
package nodezlib

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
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
