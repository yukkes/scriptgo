package core

import "testing"

func TestJoinTextUsesRawUTF16AndRetainsEmptyFields(t *testing.T) {
	const (
		a    Text = "\x00a"
		lone Text = "\xd8\x00"
		sep  Text = "\x00|"
	)
	for _, tc := range []struct {
		parts []Text
		want  Text
	}{
		{nil, ""},
		{[]Text{lone}, lone},
		{[]Text{a, "", lone, ""}, a + sep + sep + lone + sep},
	} {
		if got := JoinText(sep, tc.parts...); got != tc.want {
			t.Errorf("JoinText raw code units = %x, want %x", string(got), string(tc.want))
		}
	}
}
