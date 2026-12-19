package fsread

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

func TestReadTypedTextEncodings(t *testing.T) {
	d := t.TempDir()
	bytes := make([]byte, 256)
	for i := range bytes {
		bytes[i] = byte(i)
	}
	write := func(name string, data []byte) core.Text {
		file := filepath.Join(d, name)
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return core.TextFromUTF8([]byte(file))
	}
	bytesPath := write("all.bin", bytes)
	for _, dec := range []struct {
		name string
		fn   func(core.Text) (core.Text, bool)
		mask byte
	}{{"ASCII", ASCII, 0x7f}, {"Latin1", Latin1, 0xff}} {
		s, ok := dec.fn(bytesPath)
		if !ok || s.Length() != 256 {
			t.Fatalf("%s got length %v ok=%v", dec.name, s.Length(), ok)
		}
		for i, b := range bytes {
			if got := s.CharCodeAt(float64(i)); got != float64(b&dec.mask) {
				t.Fatalf("%s index %d got %v", dec.name, i, got)
			}
		}
	}
	widePath := write("wide.bin", []byte{0xff, 0xfe, 0x00, 0xd8, '!', 0, 0, 0xdc, 0xdd})
	wide, ok := UTF16LE(widePath)
	if !ok || wide != core.Text("\xfe\xff\xd8\x00\x00!\xdc\x00") {
		t.Fatalf("UTF16LE = %x, %v", wide, ok)
	}
	if empty, ok := UTF16LE(write("odd.bin", []byte{0xff})); !ok || empty != "" {
		t.Fatalf("UTF16LE odd byte = %x, %v", empty, ok)
	}
	for _, read := range []func(core.Text) (core.Text, bool){ASCII, Latin1, UTF16LE} {
		if _, ok := read(core.TextFromUTF8([]byte(filepath.Join(d, "missing.bin")))); ok {
			t.Fatal("missing file reported success")
		}
	}
}
