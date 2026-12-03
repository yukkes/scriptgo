package nodezlib

import "scriptgo/rt"

// ConstantsT is zlib.constants (the flush, level and zstd parameter keys).
type ConstantsT struct {
	Z_NO_FLUSH                        float64
	Z_SYNC_FLUSH                      float64
	Z_FULL_FLUSH                      float64
	Z_FINISH                          float64
	Z_NO_COMPRESSION                  float64
	Z_BEST_SPEED                      float64
	Z_BEST_COMPRESSION                float64
	Z_DEFAULT_COMPRESSION             float64
	ZSTD_c_compressionLevel           float64
	ZSTD_c_windowLog                  float64
	ZSTD_c_hashLog                    float64
	ZSTD_c_chainLog                   float64
	ZSTD_c_searchLog                  float64
	ZSTD_c_minMatch                   float64
	ZSTD_c_targetLength               float64
	ZSTD_c_strategy                   float64
	ZSTD_c_enableLongDistanceMatching float64
	ZSTD_c_contentSizeFlag            float64
	ZSTD_c_checksumFlag               float64
	ZSTD_c_dictIDFlag                 float64
	ZSTD_c_nbWorkers                  float64
	ZSTD_d_windowLogMax               float64
}

// Constants is zlib.constants.
var Constants = &ConstantsT{
	Z_NO_FLUSH:                        0,
	Z_SYNC_FLUSH:                      2,
	Z_FULL_FLUSH:                      3,
	Z_FINISH:                          4,
	Z_NO_COMPRESSION:                  0,
	Z_BEST_SPEED:                      1,
	Z_BEST_COMPRESSION:                9,
	Z_DEFAULT_COMPRESSION:             -1,
	ZSTD_c_compressionLevel:           100,
	ZSTD_c_windowLog:                  101,
	ZSTD_c_hashLog:                    102,
	ZSTD_c_chainLog:                   103,
	ZSTD_c_searchLog:                  104,
	ZSTD_c_minMatch:                   105,
	ZSTD_c_targetLength:               106,
	ZSTD_c_strategy:                   107,
	ZSTD_c_enableLongDistanceMatching: 160,
	ZSTD_c_contentSizeFlag:            200,
	ZSTD_c_checksumFlag:               201,
	ZSTD_c_dictIDFlag:                 202,
	ZSTD_c_nbWorkers:                  400,
	ZSTD_d_windowLogMax:               100,
}

func (c *ConstantsT) GetField(name string) (rt.Value, bool) {
	switch name {
	case "Z_NO_FLUSH":
		return c.Z_NO_FLUSH, true
	case "Z_SYNC_FLUSH":
		return c.Z_SYNC_FLUSH, true
	case "Z_FULL_FLUSH":
		return c.Z_FULL_FLUSH, true
	case "Z_FINISH":
		return c.Z_FINISH, true
	case "Z_NO_COMPRESSION":
		return c.Z_NO_COMPRESSION, true
	case "Z_BEST_SPEED":
		return c.Z_BEST_SPEED, true
	case "Z_BEST_COMPRESSION":
		return c.Z_BEST_COMPRESSION, true
	case "Z_DEFAULT_COMPRESSION":
		return c.Z_DEFAULT_COMPRESSION, true
	case "ZSTD_c_compressionLevel":
		return c.ZSTD_c_compressionLevel, true
	case "ZSTD_c_windowLog":
		return c.ZSTD_c_windowLog, true
	case "ZSTD_c_hashLog":
		return c.ZSTD_c_hashLog, true
	case "ZSTD_c_chainLog":
		return c.ZSTD_c_chainLog, true
	case "ZSTD_c_searchLog":
		return c.ZSTD_c_searchLog, true
	case "ZSTD_c_minMatch":
		return c.ZSTD_c_minMatch, true
	case "ZSTD_c_targetLength":
		return c.ZSTD_c_targetLength, true
	case "ZSTD_c_strategy":
		return c.ZSTD_c_strategy, true
	case "ZSTD_c_enableLongDistanceMatching":
		return c.ZSTD_c_enableLongDistanceMatching, true
	case "ZSTD_c_contentSizeFlag":
		return c.ZSTD_c_contentSizeFlag, true
	case "ZSTD_c_checksumFlag":
		return c.ZSTD_c_checksumFlag, true
	case "ZSTD_c_dictIDFlag":
		return c.ZSTD_c_dictIDFlag, true
	case "ZSTD_c_nbWorkers":
		return c.ZSTD_c_nbWorkers, true
	case "ZSTD_d_windowLogMax":
		return c.ZSTD_d_windowLogMax, true
	}
	return nil, false
}

func (c *ConstantsT) SetField(string, rt.Value) bool { return false }

func init() {
	rt.RegisterBuiltinModule("zlib", func() rt.Value {
		return rt.NewObject(
			"gzipSync", GzipSync, "gunzipSync", GunzipSync, "deflateSync", DeflateSync, "inflateSync", InflateSync,
			"deflateRawSync", DeflateRawSync, "inflateRawSync", InflateRawSync, "crc32", Crc32,
			"zstdCompressSync", ZstdCompressSync, "zstdDecompressSync", ZstdDecompressSync, "constants", Constants,
		)
	})
}
