package rt

import (
	"math"
	"math/big"
	"strings"
)

// BigInt represents a JavaScript bigint value backed by *big.Int.
type BigInt struct {
	V *big.Int
}

func NewBigInt(s string) *BigInt {
	s = strings.TrimSuffix(strings.ReplaceAll(strings.TrimSpace(s), "_", ""), "n")
	v, ok := new(big.Int).SetString(s, 0)
	if !ok {
		Throw(NewSyntaxError("Cannot convert " + s + " to a BigInt"))
	}
	return &BigInt{V: v}
}

func BigIntFrom(v Value) *BigInt {
	switch x := v.(type) {
	case *BigInt:
		return &BigInt{V: new(big.Int).Set(x.V)}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x {
			Throw(NewRangeError("The number cannot be converted to a BigInt because it is not an integer"))
		}
		f := new(big.Float).SetFloat64(x)
		i, _ := f.Int(nil)
		return &BigInt{V: i}
	case bool:
		if x {
			return &BigInt{V: big.NewInt(1)}
		}
		return &BigInt{V: big.NewInt(0)}
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return &BigInt{V: big.NewInt(0)}
		}
		return NewBigInt(s)
	default:
		return NewBigInt(ToString(v))
	}
}

func (a *BigInt) JSString() string { return a.V.String() }
func (a *BigInt) ToNumber() float64 {
	f, _ := new(big.Float).SetInt(a.V).Float64()
	return f
}
func (a *BigInt) Add(b *BigInt) *BigInt { return &BigInt{V: new(big.Int).Add(a.V, b.V)} }
func (a *BigInt) Sub(b *BigInt) *BigInt { return &BigInt{V: new(big.Int).Sub(a.V, b.V)} }
func (a *BigInt) Mul(b *BigInt) *BigInt { return &BigInt{V: new(big.Int).Mul(a.V, b.V)} }
func (a *BigInt) Div(b *BigInt) *BigInt {
	if b.V.Sign() == 0 {
		Throw(NewRangeError("Division by zero"))
	}
	return &BigInt{V: new(big.Int).Quo(a.V, b.V)}
}
func (a *BigInt) Mod(b *BigInt) *BigInt {
	if b.V.Sign() == 0 {
		Throw(NewRangeError("Division by zero"))
	}
	return &BigInt{V: new(big.Int).Rem(a.V, b.V)}
}
func (a *BigInt) Pow(b *BigInt) *BigInt {
	if b.V.Sign() < 0 {
		Throw(NewRangeError("Exponent must be positive"))
	}
	return &BigInt{V: new(big.Int).Exp(a.V, b.V, nil)}
}
func (a *BigInt) Neg() *BigInt             { return &BigInt{V: new(big.Int).Neg(a.V)} }
func (a *BigInt) BitAnd(b *BigInt) *BigInt { return &BigInt{V: new(big.Int).And(a.V, b.V)} }
func (a *BigInt) BitOr(b *BigInt) *BigInt  { return &BigInt{V: new(big.Int).Or(a.V, b.V)} }
func (a *BigInt) BitXor(b *BigInt) *BigInt { return &BigInt{V: new(big.Int).Xor(a.V, b.V)} }
func (a *BigInt) Lsh(b *BigInt) *BigInt    { return &BigInt{V: new(big.Int).Lsh(a.V, uint(b.V.Uint64()))} }
func (a *BigInt) Rsh(b *BigInt) *BigInt    { return &BigInt{V: new(big.Int).Rsh(a.V, uint(b.V.Uint64()))} }
func (a *BigInt) Cmp(b *BigInt) int        { return a.V.Cmp(b.V) }
func (a *BigInt) Eq(b *BigInt) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.V.Cmp(b.V) == 0
}
