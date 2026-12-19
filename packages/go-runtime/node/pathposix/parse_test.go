package pathposix

import (
	"testing"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

func TestParseDoesNotNormalizeOrConflateExtname(t *testing.T) {
	for _, row := range []struct {
		input string
		want  [5]string
	}{
		{"", [5]string{}},
		{"///", [5]string{"/", "/", "", "", ""}},
		{"/..", [5]string{"/", "/", "..", ".", "."}},
		{"//..", [5]string{"/", "/", "..", "", ".."}},
		{"///..", [5]string{"/", "//", "..", "", ".."}},
		{"a///b//", [5]string{"", "a//", "b", "", "b"}},
		{"x/.git", [5]string{"", "x", ".git", "", ".git"}},
		{"é/😀.txt", [5]string{"", "é", "😀.txt", ".txt", "😀"}},
	} {
		got := Parse(core.TextFromUTF8([]byte(row.input)))
		for i, part := range got {
			if part.UTF8() != row.want[i] {
				t.Errorf("Parse(%q) field %d = %q, want %q", row.input, i, part.UTF8(), row.want[i])
			}
		}
	}
	const lone = text("\xd8\x01")
	if got := Parse(lone + dot + lone); got != [5]text{"", "", lone + dot + lone, dot + lone, lone} {
		t.Errorf("Parse did not preserve lone surrogate units: %x", got)
	}
}

func TestFormatTypedStringDefaults(t *testing.T) {
	p := Parse(core.TextFromUTF8([]byte("/home//x.y")))
	if got := Format(p[0], p[1], p[2], p[4], p[3]).UTF8(); got != "/home//x.y" {
		t.Errorf("round trip = %q", got)
	}
	const stem = text("\x00s")
	const ext = text("\x00e")
	if Format(slash, "", "", stem, ext) != slash+stem+dot+ext ||
		Format("", stem, ext, stem, ext) != stem+slash+ext ||
		Format("", "", "", "", ext) != dot+ext {
		t.Fatal("format did not preserve root, base and dot defaults")
	}
}
