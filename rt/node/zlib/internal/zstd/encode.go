// Not part of the Go distribution: a minimal zstd frame writer for
// scriptgo's zlib.zstdCompressSync.

package zstd

import "encoding/binary"

// maxRawBlock is the largest block size zstd allows (128 KiB).
const maxRawBlock = 128 << 10

// Encode returns src as one zstd frame (RFC 8878) of raw and RLE blocks,
// with the content size and a content checksum. Any zstd decoder reads it;
// it does not shrink the data.
func Encode(src []byte) []byte {
	out := make([]byte, 0, len(src)+len(src)/maxRawBlock*3+20)
	out = binary.LittleEndian.AppendUint32(out, 0xFD2FB528)
	// Frame header: single segment, checksum, content size field sized
	// by the content size.
	n := uint64(len(src))
	switch {
	case n < 256:
		out = append(out, 0<<6|1<<5|1<<2, byte(n))
	case n < 65536+256:
		out = append(out, 1<<6|1<<5|1<<2)
		out = binary.LittleEndian.AppendUint16(out, uint16(n-256))
	case n <= 0xFFFFFFFF:
		out = append(out, 2<<6|1<<5|1<<2)
		out = binary.LittleEndian.AppendUint32(out, uint32(n))
	default:
		out = append(out, 3<<6|1<<5|1<<2)
		out = binary.LittleEndian.AppendUint64(out, n)
	}
	rest := src
	for first := true; first || len(rest) > 0; first = false {
		b := rest[:min(len(rest), maxRawBlock)]
		rest = rest[len(b):]
		last := uint32(0)
		if len(rest) == 0 {
			last = 1
		}
		if len(b) > 1 && allSame(b) {
			h := last | 1<<1 | uint32(len(b))<<3
			out = append(out, byte(h), byte(h>>8), byte(h>>16), b[0])
			continue
		}
		h := last | uint32(len(b))<<3
		out = append(out, byte(h), byte(h>>8), byte(h>>16))
		out = append(out, b...)
	}
	var xh xxhash64
	xh.reset()
	xh.update(src)
	return binary.LittleEndian.AppendUint32(out, uint32(xh.digest()))
}

func allSame(b []byte) bool {
	for _, c := range b[1:] {
		if c != b[0] {
			return false
		}
	}
	return true
}
