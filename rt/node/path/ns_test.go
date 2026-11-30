package path

import "testing"

func TestWin32(t *testing.T) {
	cases := []struct{ got, want string }{
		{Win32.Join("C:\\a", "b", "..", "c"), "C:\\a\\c"},
		{Win32.Normalize("C:/x//y/./z/"), "C:\\x\\y\\z\\"},
		{Win32.Dirname("C:\\a\\b"), "C:\\a"},
		{Win32.Dirname("C:\\a"), "C:\\"},
		{Win32.Basename("C:\\a\\b.txt", ".txt"), "b"},
		{Win32.Resolve("C:\\a", "..\\b"), "C:\\b"},
		{Win32.Resolve("C:\\"), "C:\\"},
		{Win32.Relative("C:\\a\\b", "C:\\a\\c\\d"), "..\\c\\d"},
		{Posix.Normalize("/a/b/../c/"), "/a/c/"},
		{Posix.Join("a", "", "b"), "a/b"},
	}
	for i, c := range cases {
		if c.got != c.want {
			t.Errorf("case %d: got %q want %q", i, c.got, c.want)
		}
	}
	if !Win32.IsAbsolute("\\\\srv\\share\\x") || !Win32.IsAbsolute("C:\\") || Win32.IsAbsolute("C:x") {
		t.Error("isAbsolute")
	}
}
