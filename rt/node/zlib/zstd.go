package nodezlib

import (
	"sync"

	"github.com/klauspost/compress/zstd"

	"scriptgo/rt"
)

// zstdParam is options.params[key] as a number, or def.
func zstdParam(opts []rt.Value, key float64, def int) int {
	if len(opts) == 0 || rt.IsNullish(opts[0]) {
		return def
	}
	params := rt.GetProp(opts[0], "params")
	if rt.IsNullish(params) {
		return def
	}
	v := rt.GetProp(params, rt.NumberToString(key))
	if rt.IsNullish(v) {
		return def
	}
	return int(rt.ToNumber(v))
}

type zstdEncoderKey struct {
	level    int
	checksum bool
}

// Encoders are built on first use per level and shared; EncodeAll is safe
// for concurrent use.
var zstdEncoders sync.Map // zstdEncoderKey -> *zstd.Encoder

func zstdEncoder(k zstdEncoderKey) *zstd.Encoder {
	if e, ok := zstdEncoders.Load(k); ok {
		return e.(*zstd.Encoder)
	}
	opts := []zstd.EOption{
		zstd.WithEncoderLevel(zstd.EncoderLevelFromZstd(k.level)),
		zstd.WithEncoderCRC(k.checksum),
		zstd.WithEncoderConcurrency(1),
		zstd.WithLowerEncoderMem(true),
	}
	// libzstd's window for levels up to 3 is 2 MiB (windowLog 21); the
	// library's default 8 MiB costs memory and makes frames some decoders
	// with a window limit refuse.
	if k.level <= 3 {
		opts = append(opts, zstd.WithWindowSize(1<<21))
	}
	e, err := zstd.NewWriter(nil, opts...)
	if err != nil {
		rt.Throw(rt.NewError("zstd: " + err.Error()))
	}
	actual, _ := zstdEncoders.LoadOrStore(k, e)
	return actual.(*zstd.Encoder)
}

// ZstdCompressSync is zlib.zstdCompressSync(data, options?): options.params
// takes ZSTD_c_compressionLevel (default 3, as libzstd) and
// ZSTD_c_checksumFlag (default off).
func ZstdCompressSync(data rt.Value, opts ...rt.Value) *rt.Bytes {
	level := zstdParam(opts, Constants.ZSTD_c_compressionLevel, 3)
	if level == 0 {
		level = 3 // 0 means the default level
	}
	k := zstdEncoderKey{level: level, checksum: zstdParam(opts, Constants.ZSTD_c_checksumFlag, 0) != 0}
	src := toBytes(data)
	return rt.BytesFromSlice(zstdEncoder(k).EncodeAll(src, make([]byte, 0, len(src)/2+64)), true)
}

var zstdDecoder = sync.OnceValue(func() *zstd.Decoder {
	d, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(1<<31))
	if err != nil {
		panic(err)
	}
	return d
})

// ZstdDecompressSync is zlib.zstdDecompressSync(data, options?).
func ZstdDecompressSync(data rt.Value, _ ...rt.Value) *rt.Bytes {
	out, err := zstdDecoder().DecodeAll(toBytes(data), nil)
	if err != nil {
		e := rt.NewError("zstd decompression failed: " + err.Error())
		e.Code = "ERR_ZSTD_INVALID_INPUT"
		rt.Throw(e)
	}
	return rt.BytesFromSlice(out, true)
}
