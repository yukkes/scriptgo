package rt

import (
	"math"
	"sort"
)

// Members of built-in globals (Math.random, JSON.parse) a program replaces
// at run time: vi.spyOn(Math, "random"), mock.method(JSON, "parse", fn).
// The converter routes the calls of a spied member through GlobalOverride
// and gives the global, where it is used as a value, as GlobalObject. A
// program without such code uses neither.

var globalOverrides = map[string]Value{}

// GlobalOverride is what the program put in place of the member key
// ("Math.random"), or nil.
func GlobalOverride(key string) Value { return globalOverrides[key] }

func num(args []Value, i int) float64 {
	if i < len(args) {
		return ToNumber(args[i])
	}
	return math.NaN()
}

func nums(args []Value) []float64 {
	out := make([]float64, len(args))
	for i, a := range args {
		out[i] = ToNumber(a)
	}
	return out
}

func unaryMath(f func(float64) float64) func(args ...Value) Value {
	return func(args ...Value) Value { return f(num(args, 0)) }
}

// globalMembers are the built-in implementations, as function values (built
// on first use: a program that never spies does not link them).
func globalMembers() map[string]map[string]func(args ...Value) Value {
	return map[string]map[string]func(args ...Value) Value{
		"Math": {
			"random": func(args ...Value) Value { return MathRandom() },
			"floor":  unaryMath(math.Floor),
			"ceil":   unaryMath(math.Ceil),
			"abs":    unaryMath(math.Abs),
			"sqrt":   unaryMath(math.Sqrt),
			"trunc":  unaryMath(math.Trunc),
			"round":  unaryMath(MathRound),
			"sign":   unaryMath(MathSign),
			"max":    func(args ...Value) Value { return MathMax(nums(args)...) },
			"min":    func(args ...Value) Value { return MathMin(nums(args)...) },
			"pow":    func(args ...Value) Value { return math.Pow(num(args, 0), num(args, 1)) },
		},
		"JSON": {
			"parse": func(args ...Value) Value {
				var s Value = Undefined
				if len(args) > 0 {
					s = args[0]
				}
				return JSONParse(ToString(s))
			},
			"stringify": func(args ...Value) Value {
				if len(args) == 0 {
					return Undefined
				}
				return JSONStringify(args[0], args[1:]...)
			},
		},
		"Date": {
			"now": func(args ...Value) Value { return DateNow() },
		},
		"AbortSignal": {
			"timeout": func(args ...Value) Value { return AbortSignalTimeout(num(args, 0)) },
			"any": func(args ...Value) Value {
				if len(args) == 0 {
					return AbortSignalAny(Undefined)
				}
				return AbortSignalAny(args[0])
			},
			"abort": func(args ...Value) Value { return AbortSignalAbort(args...) },
		},
	}
}

var globalObjects = map[string]*Object{}

// GlobalObject is the global name (Math, JSON) as an object: each member
// reads the replacement the program put in its place, else the built-in,
// and assigning it replaces the member for every call.
func GlobalObject(name string) *Object {
	if o := globalObjects[name]; o != nil {
		return o
	}
	o := NewObject()
	if name == "Date" || name == "AbortSignal" {
		// A constructor: its name, as instanceof checks read it.
		o.Put("name", name)
	}
	all := globalMembers()[name]
	var members []string
	for m := range all {
		members = append(members, m)
	}
	sort.Strings(members)
	for _, member := range members {
		key, impl := name+"."+member, all[member]
		o.DefineAccessor(member, func() Value {
			if v := globalOverrides[key]; v != nil {
				return v
			}
			return impl
		}, func(v Value) { globalOverrides[key] = v })
	}
	globalObjects[name] = o
	return o
}

var globalThisSpied bool

// GlobalThisSpied is globalThis in a program that replaces one of its
// timer functions (vi.spyOn(globalThis, "setTimeout")): the functions are
// accessors there, reading the replacement or the built-in.
func GlobalThisSpied() *Object {
	if globalThisSpied {
		return GlobalThis
	}
	globalThisSpied = true
	fn := func(args []Value, i int) func() {
		if i < len(args) {
			f := args[i]
			rest := []Value{}
			if len(args) > i+2 {
				rest = args[i+2:]
			}
			return func() { CallDynamic(f, rest...) }
		}
		return func() {}
	}
	delay := func(args []Value) []float64 {
		if len(args) > 1 && args[1] != Undefined {
			return []float64{ToNumber(args[1])}
		}
		return nil
	}
	id := func(args []Value) float64 { return num(args, 0) }
	members := map[string]func(args ...Value) Value{
		"setTimeout":  func(args ...Value) Value { return SetTimeout(fn(args, 0), delay(args)...) },
		"setInterval": func(args ...Value) Value { return SetInterval(fn(args, 0), delay(args)...) },
		"setImmediate": func(args ...Value) Value {
			if len(args) == 0 {
				return SetImmediate(func() {})
			}
			f, rest := args[0], args[1:]
			return SetImmediate(func() { CallDynamic(f, rest...) })
		},
		"clearTimeout":   func(args ...Value) Value { ClearTimeout(id(args)); return Undefined },
		"clearInterval":  func(args ...Value) Value { ClearInterval(id(args)); return Undefined },
		"clearImmediate": func(args ...Value) Value { ClearImmediate(id(args)); return Undefined },
	}
	names := make([]string, 0, len(members))
	for m := range members {
		names = append(names, m)
	}
	sort.Strings(names)
	for _, m := range names {
		key, impl := "globalThis."+m, members[m]
		GlobalThis.DefineAccessor(m, func() Value {
			if v := globalOverrides[key]; v != nil {
				return v
			}
			return impl
		}, func(v Value) { globalOverrides[key] = v })
	}
	return GlobalThis
}
