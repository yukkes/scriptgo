package zstd

import (
	"bytes"
	"io"
	"testing"
)

func TestEncodeRoundTrip(t *testing.T) {
	big := bytes.Repeat([]byte("compress me "), 40000)
	for _, src := range [][]byte{nil, []byte("x"), bytes.Repeat([]byte("a"), 300), []byte("hello world"), big, append(big, bytes.Repeat([]byte{0}, maxRawBlock*2)...)} {
		got, err := io.ReadAll(NewReader(bytes.NewReader(Encode(src))))
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("len %d: err %v, round trip differs", len(src), err)
		}
	}
}
