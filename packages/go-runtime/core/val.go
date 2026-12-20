package core

const (
	UndefinedTag uint8 = iota
	NullTag
	NumberTag
	BooleanTag
	TextTag
	ErrorTag
	jsonViewTag
)

// Val is a tagged value slice for scalar any/unknown and supported exceptions.
// Numbers, booleans and the two unit values carry no heap-backed payload.
type Val struct {
	Tag uint8
	Num float64
	Ptr any
}

func Undefined() Val { return Val{} }
func Null() Val      { return Val{Tag: NullTag} }
func Number(n float64) Val {
	return Val{Tag: NumberTag, Num: n}
}
func Boolean(b bool) Val {
	var n float64
	if b {
		n = 1
	}
	return Val{Tag: BooleanTag, Num: n}
}
func TextValue(s Text) Val      { return Val{Tag: TextTag, Ptr: s} }
func ErrorValue(e *JSError) Val { return Val{Tag: ErrorTag, Ptr: e} }

func (v Val) NarrowError() *JSError {
	if v.Tag != ErrorTag {
		panic("scriptgo: invalid Error catch narrowing")
	}
	return v.Ptr.(*JSError)
}

func (v Val) NarrowNumber() float64 {
	if v.Tag != NumberTag {
		panic("scriptgo: invalid numeric catch narrowing")
	}
	return v.Num
}

func (v Val) NarrowBoolean() bool {
	if v.Tag != BooleanTag {
		panic("scriptgo: invalid boolean catch narrowing")
	}
	return v.Num != 0
}

func (v Val) NarrowText() Text {
	if v.Tag != TextTag {
		panic("scriptgo: invalid string catch narrowing")
	}
	return v.Ptr.(Text)
}

func (v Val) Nullish() bool { return v.Tag == UndefinedTag || v.Tag == NullTag }
func (v Val) Truthy() bool {
	switch v.Tag {
	case UndefinedTag, NullTag:
		return false
	case NumberTag:
		return NumberTruth(v.Num)
	case BooleanTag:
		return v.Num != 0
	case TextTag:
		return v.NarrowText() != ""
	case ErrorTag, jsonViewTag:
		return true
	default:
		panic("scriptgo: invalid scalar value tag")
	}
}

func ScalarEqual(a, b Val) bool {
	if a.Tag != b.Tag {
		return false
	}
	switch a.Tag {
	case UndefinedTag, NullTag:
		return true
	case NumberTag, BooleanTag:
		return a.Num == b.Num
	case TextTag:
		return a.NarrowText() == b.NarrowText()
	case ErrorTag:
		return a.NarrowError() == b.NarrowError()
	default:
		panic("scriptgo: invalid scalar equality tag")
	}
}
