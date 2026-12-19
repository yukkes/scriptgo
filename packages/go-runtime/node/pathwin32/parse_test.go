package pathwin32

import (
	"testing"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

func TestParseWin32PreservesDriveUNCAndLocalSpelling(t *testing.T) {
	for _, row := range []struct {
		input string
		want  [5]string
	}{
		{"", [5]string{}},
		{"C:", [5]string{"C:", "C:", "", "", ""}},
		{"C:/mix\\f.é", [5]string{"C:/", "C:/mix", "f.é", ".é", "f"}},
		{"x\\a:b.", [5]string{"", "x", "a:b.", ".", "a:b"}},
		{"\\\\server\\share", [5]string{"\\\\server\\share", "\\\\server\\share", "", "", ""}},
		{"\\\\server\\share\\a\\b.c", [5]string{"\\\\server\\share\\", "\\\\server\\share\\a", "b.c", ".c", "b"}},
	} {
		got := Parse(core.TextFromUTF8([]byte(row.input)))
		for i, part := range got {
			if part.UTF8() != row.want[i] {
				t.Errorf("Parse(%q) field %d = %q, want %q", row.input, i, part.UTF8(), row.want[i])
			}
		}
	}
}

func TestFormatWin32UsesBackslashWithoutNormalizing(t *testing.T) {
	p := Parse(core.TextFromUTF8([]byte("C:/a/file.txt")))
	if got := Format(p[0], p[1], p[2], p[4], p[3]).UTF8(); got != "C:/a\\file.txt" {
		t.Errorf("format = %q", got)
	}
	const hi = text("\xd8\x01")
	if got := Format("", "", "", hi, hi); got != hi+dot+hi {
		t.Errorf("format did not preserve UTF-16: %x", got)
	}
}
