package core

import "testing"

func TestCheckedJSONQuoteUsesResultUTF16Units(t *testing.T) {
	quoteCases := []struct {
		input Text
		units uint64
	}{
		{"", 2},
		{asciiText("plain"), 7},
		{asciiText("\"\\\b\f\n\r\t"), 16},
		{Text("\x00\x00\xd8\x00"), 14},
		{Text("\xd8\x00\xdc\x00"), 4},
		{Text("\xdc\x00\xd8\x00\xdc\x00"), 10},
	}
	for _, tc := range quoteCases {
		got, thrown := jsonQuoteWithLimit(tc.input, tc.units)
		if thrown != nil || got != JSONQuote(tc.input) || uint64(got.Length()) != tc.units {
			t.Errorf("quote limit %d rejected or changed exact output", tc.units)
		}
		got, thrown = jsonQuoteWithLimit(tc.input, tc.units-1)
		if got != "" || !IsCaughtError(thrown, ErrorClassRangeError) ||
			thrown.Value.NarrowError().Message() != asciiText("Invalid string length") {
			t.Errorf("length beyond %d did not return required RangeError", tc.units-1)
		}
	}
}
