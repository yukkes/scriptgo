package assertstrict

import (
	"reflect"

	"scriptgo/rt"
)

func Ok(val rt.Value, msg ...rt.Value) {
	if !rt.Truthy(val) {
		m := "The expression evaluated to a falsy value"
		if len(msg) > 0 && !rt.IsNullish(msg[0]) {
			m = rt.ToString(msg[0])
		}
		rt.Throw(rt.NewError("AssertionError: " + m))
	}
}

func StrictEqual(actual, expected rt.Value, msg ...rt.Value) {
	if !rt.StrictEquals(actual, expected) {
		m := "Expected values to be strictly equal"
		if len(msg) > 0 && !rt.IsNullish(msg[0]) {
			m = rt.ToString(msg[0])
		}
		rt.Throw(rt.NewError("AssertionError: " + m))
	}
}

func Equal(actual, expected rt.Value, msg ...rt.Value) {
	StrictEqual(actual, expected, msg...)
}

func NotStrictEqual(actual, expected rt.Value, msg ...rt.Value) {
	if rt.StrictEquals(actual, expected) {
		m := "Expected values not to be strictly equal"
		if len(msg) > 0 && !rt.IsNullish(msg[0]) {
			m = rt.ToString(msg[0])
		}
		rt.Throw(rt.NewError("AssertionError: " + m))
	}
}

func DeepStrictEqual(actual, expected rt.Value, msg ...rt.Value) {
	if !reflect.DeepEqual(actual, expected) {
		m := "Expected values to be deeply equal"
		if len(msg) > 0 && !rt.IsNullish(msg[0]) {
			m = rt.ToString(msg[0])
		}
		rt.Throw(rt.NewError("AssertionError: " + m))
	}
}

func Fail(msg ...rt.Value) {
	m := "Failed"
	if len(msg) > 0 && !rt.IsNullish(msg[0]) {
		m = rt.ToString(msg[0])
	}
	rt.Throw(rt.NewError("AssertionError: " + m))
}
