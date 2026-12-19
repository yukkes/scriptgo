package pathwin32

import (
	"testing"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

func TestLexicalDriveAndUNC(t *testing.T) {
	cases := []struct {
		path, suffix         string
		absolute             bool
		dir, extension, base string
	}{
		{`C:leaf.txt`, `.txt`, false, `C:`, `.txt`, `leaf`},
		{`C:/leaf.txt`, `leaf.txt`, true, `C:/`, `.txt`, `leaf.txt`},
		{`\\server\share`, "", true, `\\server\share`, "", `share`},
		{`\\server\share\file`, "", true, `\\server\share\`, "", `file`},
		{`\\?\C:\leaf`, "", true, `\\?\C:\`, "", `leaf`},
		{`\mnt/..`, "..", true, `\mnt`, "", ".."},
		{`x\.profile`, "", false, "x", "", ".profile"},
		{`x\file\`, "afile", false, "x", "", `file\`},
		{`é:\leaf`, "", false, "é:", "", "leaf"},
		{"", "", false, ".", "", ""},
	}
	for _, tc := range cases {
		s := core.TextFromUTF8([]byte(tc.path))
		suffix := core.TextFromUTF8([]byte(tc.suffix))
		if got := IsAbsolute(s); got != tc.absolute {
			t.Errorf("absolute(%q) = %v, want %v", tc.path, got, tc.absolute)
		}
		for _, r := range []struct {
			label string
			got   text
			want  string
		}{
			{"dirname", Dirname(s), tc.dir},
			{"extname", Extname(s), tc.extension},
			{"basename", Basename(s, suffix), tc.base},
		} {
			if got := r.got.UTF8(); got != r.want {
				t.Errorf("%s(%q) = %q, want %q", r.label, tc.path, got, r.want)
			}
		}
	}
}

func TestWin32LexicalOperationsPreserveSurrogates(t *testing.T) {
	const lone text = "\xd8\x00"
	path := text("\x00C\x00:\x00/") + lone + text("\x00.\x00t")
	if got := Basename(path, text("\x00.\x00t")); got != lone {
		t.Fatalf("basename code units = %x, want %x", string(got), string(lone))
	}
}
