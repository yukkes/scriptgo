package rt

import "testing"

func TestNumberToStringIntegers(t *testing.T) {
	for x, want := range map[float64]string{
		1: "1", 7: "7", 42: "42", 100: "100", 123456789: "123456789",
		999999999999999: "999999999999999", 1e15: "1000000000000000", 1e21: "1e+21",
		9007199254740992: "9007199254740992", -5: "-5", 0.5: "0.5", 1e-7: "1e-7",
	} {
		if got := NumberToString(x); got != want {
			t.Errorf("NumberToString(%v) = %q, want %q", x, got, want)
		}
	}
}
