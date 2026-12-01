package rt

// Dynamic method calls on arrays held as rt.Value (an erased or npm-typed
// array): a.map(fn), a.filter(fn), a.join(","), ...

var arrayMethods = map[string]bool{
	"map": true, "filter": true, "forEach": true, "find": true, "findIndex": true,
	"findLast": true, "findLastIndex": true, "some": true, "every": true, "includes": true,
	"indexOf": true, "join": true, "slice": true, "push": true, "pop": true, "shift": true,
	"unshift": true, "concat": true, "reduce": true, "sort": true, "reverse": true, "at": true,
	"flatMap": true, "flat": true, "keys": true, "values": true, "entries": true, "splice": true,
	"fill": true, "toString": true,
}

func (a *Array[T]) HasMethod(name string) bool { return arrayMethods[name] }

func (a *Array[T]) callback(args []Value) Value { return argOr(args, 0) }

func (a *Array[T]) CallMethod(name string, args ...Value) (Value, bool) {
	if a == nil {
		return nil, false
	}
	items := a.Items
	call := func(fn Value, v T, i int) Value { return CallDynamic(fn, v, float64(i), a) }
	switch name {
	case "map":
		fn := a.callback(args)
		out := make([]Value, len(items))
		for i, v := range items {
			out[i] = call(fn, v, i)
		}
		return &Array[Value]{Items: out}, true
	case "flatMap":
		fn := a.callback(args)
		var out []Value
		for i, v := range items {
			r := call(fn, v, i)
			if al, ok := r.(arrayLike); ok {
				out = append(out, al.inspectValues()...)
			} else {
				out = append(out, r)
			}
		}
		return &Array[Value]{Items: out}, true
	case "flat":
		var out []Value
		for _, v := range items {
			if al, ok := any(v).(arrayLike); ok {
				out = append(out, al.inspectValues()...)
			} else {
				out = append(out, v)
			}
		}
		return &Array[Value]{Items: out}, true
	case "filter":
		fn := a.callback(args)
		out := []T{}
		for i, v := range items {
			if Truthy(call(fn, v, i)) {
				out = append(out, v)
			}
		}
		return &Array[T]{Items: out}, true
	case "forEach":
		fn := a.callback(args)
		for i, v := range items {
			call(fn, v, i)
		}
		return Undefined, true
	case "find", "findIndex":
		fn := a.callback(args)
		for i, v := range items {
			if Truthy(call(fn, v, i)) {
				if name == "find" {
					return v, true
				}
				return float64(i), true
			}
		}
		if name == "find" {
			return Undefined, true
		}
		return -1.0, true
	case "findLast", "findLastIndex":
		fn := a.callback(args)
		for i := len(items) - 1; i >= 0; i-- {
			if Truthy(call(fn, items[i], i)) {
				if name == "findLast" {
					return items[i], true
				}
				return float64(i), true
			}
		}
		if name == "findLast" {
			return Undefined, true
		}
		return -1.0, true
	case "some", "every":
		fn := a.callback(args)
		for i, v := range items {
			t := Truthy(call(fn, v, i))
			if name == "some" && t {
				return true, true
			}
			if name == "every" && !t {
				return false, true
			}
		}
		return name == "every", true
	case "includes", "indexOf":
		x := argOr(args, 0)
		for i, v := range items {
			if StrictEquals(v, x) || (name == "includes" && isNaNValue(v) && isNaNValue(x)) {
				if name == "includes" {
					return true, true
				}
				return float64(i), true
			}
		}
		if name == "includes" {
			return false, true
		}
		return -1.0, true
	case "join":
		if len(args) > 0 && !IsNullish(args[0]) {
			return a.Join(ToString(args[0])), true
		}
		return a.Join(), true
	case "toString":
		return a.Join(), true
	case "slice":
		var bounds []float64
		for _, x := range args {
			if IsNullish(x) {
				break
			}
			bounds = append(bounds, ToNumber(x))
		}
		return a.Slice(bounds...), true
	case "push":
		for _, x := range args {
			a.Push(As[T](x))
		}
		return float64(len(a.Items)), true
	case "unshift":
		vs := make([]T, len(args))
		for i, x := range args {
			vs[i] = As[T](x)
		}
		return a.Unshift(vs...), true
	case "pop", "shift":
		if len(a.Items) == 0 {
			return Undefined, true
		}
		var v T
		if name == "pop" {
			v = a.Items[len(a.Items)-1]
			a.Items = a.Items[:len(a.Items)-1]
		} else {
			v = a.Items[0]
			a.Items = a.Items[1:]
		}
		return v, true
	case "concat":
		out := append([]Value(nil), a.inspectValues()...)
		for _, x := range args {
			if al, ok := x.(arrayLike); ok {
				out = append(out, al.inspectValues()...)
			} else {
				out = append(out, x)
			}
		}
		return &Array[Value]{Items: out}, true
	case "reduce":
		fn := a.callback(args)
		i := 0
		var acc Value
		if len(args) > 1 {
			acc = args[1]
		} else {
			if len(items) == 0 {
				Throw(NewTypeError("Reduce of empty array with no initial value"))
			}
			acc = items[0]
			i = 1
		}
		for ; i < len(items); i++ {
			acc = CallDynamic(fn, acc, items[i], float64(i), a)
		}
		return acc, true
	case "sort":
		if fn := argOr(args, 0); !IsNullish(fn) {
			return a.Sort(func(x, y T) float64 { return ToNumber(CallDynamic(fn, x, y)) }), true
		}
		return a.Sort(), true
	case "reverse":
		return a.Reverse(), true
	case "at":
		n := int(ToNumber(argOr(args, 0)))
		if n < 0 {
			n += len(items)
		}
		if n < 0 || n >= len(items) {
			return Undefined, true
		}
		return items[n], true
	case "keys":
		out := make([]float64, len(items))
		for i := range items {
			out[i] = float64(i)
		}
		return &Iter[float64]{Items: out}, true
	case "values":
		return &Iter[T]{Items: append([]T(nil), items...)}, true
	case "entries":
		out := make([]*Array[Value], len(items))
		for i, v := range items {
			out[i] = NewArray[Value](float64(i), v)
		}
		return &Iter[*Array[Value]]{Items: out}, true
	case "splice":
		start := ToNumber(argOr(args, 0))
		hasCount := len(args) > 1
		count := 0.0
		if hasCount {
			count = ToNumber(args[1])
		}
		var ins []T
		if len(args) > 2 {
			for _, x := range args[2:] {
				ins = append(ins, As[T](x))
			}
		}
		return a.Splice(start, hasCount, count, ins...), true
	case "fill":
		var bounds []float64
		for _, x := range args[min(1, len(args)):] {
			bounds = append(bounds, ToNumber(x))
		}
		return a.Fill(As[T](argOr(args, 0)), bounds...), true
	}
	return nil, false
}

func isNaNValue(v Value) bool {
	f, ok := v.(float64)
	return ok && f != f
}
