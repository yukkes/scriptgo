package pathwin32

import (
	"github.com/yukkes/scriptgo/packages/go-runtime/core"
	"testing"
)

func TestNormalizeAndJoinNodeForms(t *testing.T) {
	for _, entry := range []struct{ input, want string }{
		{"", "."},
		{".", "."},
		{"..", ".."},
		{"a/../", ".\\"},
		{"a/../../b", "..\\b"},
		{"a/./b//", "a\\b\\"},
		{"c:", "c:."},
		{"D:foo/../bar", "D:bar"},
		{"C:/a/../b", "C:\\b"},
		{"/a/../b", "\\b"},
		{"//server/share/a/..", "\\\\server\\share\\"},
		{"//server/share", "\\\\server\\share\\"},
		{"///server/share", "\\server\\share"},
		{"//?/C:/alpha/../beta", "\\\\?\\C:\\beta"},
		{"//./COM1", "\\\\.\\COM1"},
		{"C:/😀/é", "C:\\😀\\é"},
	} {
		if got := Normalize(core.TextFromUTF8([]byte(entry.input))).UTF8(); got != entry.want {
			t.Errorf("Normalize(%q) = %q, want %q", entry.input, got, entry.want)
		}
	}
	for _, entry := range []struct {
		input []string
		want  string
	}{
		{[]string{}, "."},
		{[]string{"", ""}, "."},
		{[]string{"//server", "share", "a", "..", "😀"}, "\\\\server\\share\\😀"},
		{[]string{"C:/a", "b", "..", "c/"}, "C:\\a\\c\\"},
		{[]string{"//", "server", "share"}, "\\server\\share"},
		{[]string{"ordinary", "a", "b", "..", "c"}, "ordinary\\a\\c"},
	} {
		args := make([]text, len(entry.input))
		for i, s := range entry.input {
			args[i] = core.TextFromUTF8([]byte(s))
		}
		if got := Join(args...).UTF8(); got != entry.want {
			t.Errorf("Join(%q) = %q, want %q", entry.input, got, entry.want)
		}
	}
	const lone text = "\xd8\x01"
	if got := Join("\x00x", lone); got != "\x00x"+backslash+lone {
		t.Errorf("Join code units = %x", string(got))
	}
}
