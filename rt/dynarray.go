package rt

import (
	"reflect"
	"sort"
)

// Dynamic method calls and indexing on arrays held as rt.Value (an erased or
// npm-typed array): a.map(fn), a.filter(fn), a.join(","), ...
//
// All dynamic logic lives in non-generic functions operating via reflect on
// Array[T].Items (field 0) so it is NOT monomorphized per element type T.

type goArray interface {
	isGoArray()
	ensureDense() // Array[T].Items (arrayItemsField) is read directly below: a sparse array goes dense first
	arrayBasePtr() *arrayBase
}

var arrayMethods = map[string]bool{
	"map": true, "filter": true, "forEach": true, "find": true, "findIndex": true,
	"findLast": true, "findLastIndex": true, "some": true, "every": true, "includes": true,
	"indexOf": true, "join": true, "slice": true, "push": true, "pop": true, "shift": true,
	"unshift": true, "concat": true, "reduce": true, "sort": true, "reverse": true, "at": true,
	"flatMap": true, "flat": true, "keys": true, "values": true, "entries": true, "splice": true,
	"fill": true, "toString": true,
}

func goArraySlice(v Value) (reflect.Value, bool) {
	ga, ok := v.(goArray)
	if !ok {
		return reflect.Value{}, false
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || rv.IsNil() {
		return reflect.Value{}, false
	}
	ga.ensureDense()
	return rv.Elem().Field(arrayItemsField), true
}

//go:noinline
func asArrayValues(v Value) ([]Value, bool) {
	if a, ok := v.(*Array[Value]); ok {
		if a == nil {
			return nil, true
		}
		a.dense()
		if a.Items == nil {
			return []Value{}, true // non-nil: see below
		}
		if a.holes == nil {
			return a.Items, true
		}
		out := make([]Value, len(a.Items))
		for i, x := range a.Items {
			if a.holes.has(i) {
				out[i] = Undefined
			} else {
				out[i] = x
			}
		}
		return out, true
	}
	if ma, ok := v.(*MatchArray); ok {
		if ma == nil {
			return nil, true
		}
		return ma.Items, true
	}
	ga, ok := v.(goArray)
	if !ok {
		return nil, false
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || rv.IsNil() {
		return nil, true
	}
	ga.ensureDense()
	s := rv.Elem().Field(arrayItemsField)
	n := s.Len()
	if n == 0 {
		// Non-nil: vals == nil means "a nil array" (AsArray) or "not read
		// yet" (arrayViewOf, sameElements); an empty array's views would
		// lose their identity. A zero-length slice does not allocate.
		return []Value{}, true
	}
	h := ga.arrayBasePtr().holes
	out := make([]Value, n)
	if h == nil {
		for i := 0; i < n; i++ {
			out[i] = s.Index(i).Interface()
		}
	} else {
		for i := 0; i < n; i++ {
			if h.has(i) {
				out[i] = Undefined
			} else {
				out[i] = s.Index(i).Interface()
			}
		}
	}
	return out, true
}

//go:noinline
func arrayLenDyn(v Value) int {
	if ra, ok := v.(ReadonlyArray); ok {
		if isNilPointer(v) {
			return 0
		}
		return int(ra.Length())
	}
	if ma, ok := v.(*MatchArray); ok {
		if ma == nil {
			return 0
		}
		return len(ma.Items)
	}
	s, ok := goArraySlice(v)
	if !ok {
		return 0
	}
	return s.Len()
}

//go:noinline
func arrayAtDyn(v Value, i int) Value {
	if ra, ok := v.(ReadonlyArray); ok {
		if isNilPointer(v) {
			return Undefined
		}
		return ra.AtValue(float64(i))
	}
	if ma, ok := v.(*MatchArray); ok {
		if ma == nil || i < 0 || i >= len(ma.Items) {
			return Undefined
		}
		return ma.Items[i]
	}
	s, ok := goArraySlice(v)
	if !ok || i < 0 || i >= s.Len() {
		return Undefined
	}
	return s.Index(i).Interface()
}

//go:noinline
func arrayJoinDyn(v Value, sep string) string {
	vals, ok := asArrayValues(v)
	if !ok {
		return ""
	}
	parts := make([]string, len(vals))
	for i, x := range vals {
		if IsNullish(x) {
			parts[i] = ""
		} else {
			parts[i] = ToString(x)
		}
	}
	return strJoin(parts, sep)
}

//go:noinline
func arrayGetIndex(v Value, k Value) Value {
	f := ToNumber(k)
	n := int(f)
	if float64(n) != f || n < 0 {
		return Undefined
	}
	if ra, ok := v.(ReadonlyArray); ok {
		if isNilPointer(v) {
			return Undefined
		}
		return ra.AtValue(f)
	}
	s, ok := goArraySlice(v)
	if !ok || n >= s.Len() {
		return Undefined
	}
	return s.Index(n).Interface()
}

//go:noinline
func arraySetIndex(v Value, k Value, val Value) {
	if a, ok := v.(*Array[Value]); ok {
		if a == nil {
			return
		}
		f := ToNumber(k)
		if n := int(f); float64(n) == f && n >= 0 {
			a.Set(f, val)
		}
		return
	}
	ga, ok := v.(goArray)
	if !ok {
		return
	}
	s, ok := goArraySlice(v)
	if !ok {
		return
	}
	elemType := s.Type().Elem()
	rv := reflect.ValueOf(val)
	var elem reflect.Value
	if rv.IsValid() && rv.Type().AssignableTo(elemType) {
		elem = rv.Convert(elemType)
	} else {
		return
	}
	n := int(ToNumber(k))
	if n < 0 {
		return
	}
	oldLen := s.Len()
	hs := &ga.arrayBasePtr().holes
	if n < oldLen {
		s.Index(n).Set(elem)
		if *hs != nil && (*hs).clear(n) {
			*hs = nil
		}
		return
	}
	if n > oldLen {
		if *hs == nil {
			*hs = &holeBits{}
		}
		(*hs).markRange(oldLen, n)
	}
	for s.Len() <= n {
		s = reflect.Append(s, reflect.Zero(elemType))
	}
	s.Index(n).Set(elem)
	reflect.ValueOf(v).Elem().Field(arrayItemsField).Set(s)
}

//go:noinline
func adoptArrayReflect(v Value, target reflect.Type) (reflect.Value, bool) {
	if target.Kind() != reflect.Pointer {
		return reflect.Value{}, false
	}
	if _, ok := reflect.Zero(target).Interface().(goArray); !ok {
		return reflect.Value{}, false
	}
	if !IsArray(v) {
		return reflect.Value{}, false
	}
	items := IterValues(v)
	// A view of an array of the target type is that array (array views).
	for o, step := viewOriginOf(v), 0; o != nil && step < 8; o, step = viewOriginOf(o), step+1 {
		if !sameElements(o, nil, items) {
			break
		}
		if reflect.TypeOf(o) == target {
			expandoAdopt(v, o)
			return reflect.ValueOf(o), true
		}
	}
	out := reflect.New(target.Elem())
	sliceField := out.Elem().Field(arrayItemsField)
	sliceType := sliceField.Type()
	elemType := sliceType.Elem()
	sl := reflect.MakeSlice(sliceType, len(items), len(items))
	for i, x := range items {
		sl.Index(i).Set(asValueReflect(x, elemType))
	}
	sliceField.Set(sl)
	expandoShare(v, out.Interface())
	noteArrayView(out.Interface(), v)
	return out, true
}

//go:noinline
func arrayCallMethod(a Value, name string, args []Value) (Value, bool) {
	ga, ok := a.(goArray)
	if !ok {
		return nil, false
	}
	itemsF, ok := goArraySlice(a)
	if !ok {
		return nil, false
	}
	arrType := reflect.TypeOf(a).Elem()
	sliceType := itemsF.Type()
	elemType := sliceType.Elem()
	n := itemsF.Len()
	hs := &ga.arrayBasePtr().holes
	isHole := func(i int) bool { return *hs != nil && (*hs).has(i) }
	at := func(i int) Value {
		if isHole(i) {
			return Undefined
		}
		return itemsF.Index(i).Interface()
	}
	call := func(fn Value, v Value, i int) Value { return CallDynamic(fn, v, float64(i), a) }
	newSame := func(sl reflect.Value, h *holeBits) Value {
		res := reflect.New(arrType)
		res.Elem().Field(arrayItemsField).Set(sl)
		if h != nil {
			res.Interface().(goArray).arrayBasePtr().holes = h
		}
		return res.Interface()
	}

	switch name {
	case "map":
		fn := argOr(args, 0)
		out := make([]Value, n)
		var outHoles *holeBits
		for i := 0; i < n; i++ {
			if isHole(i) {
				if outHoles == nil {
					outHoles = &holeBits{}
				}
				outHoles.mark(i)
				continue
			}
			out[i] = call(fn, at(i), i)
		}
		return &Array[Value]{arrayBase: arrayBase{holes: outHoles}, Items: out}, true
	case "flatMap":
		fn := argOr(args, 0)
		var out []Value
		for i := 0; i < n; i++ {
			if isHole(i) {
				continue
			}
			r := call(fn, at(i), i)
			if vals, ok := asArrayValues(r); ok {
				out = append(out, vals...)
			} else {
				out = append(out, r)
			}
		}
		return &Array[Value]{Items: out}, true
	case "flat":
		var out []Value
		for i := 0; i < n; i++ {
			if isHole(i) {
				continue
			}
			v := at(i)
			if vals, ok := presentArrayValues(v); ok {
				out = append(out, vals...)
			} else {
				out = append(out, v)
			}
		}
		return &Array[Value]{Items: out}, true
	case "filter":
		fn := argOr(args, 0)
		out := reflect.MakeSlice(sliceType, 0, 0)
		for i := 0; i < n; i++ {
			if isHole(i) {
				continue
			}
			el := itemsF.Index(i)
			if Truthy(call(fn, el.Interface(), i)) {
				out = reflect.Append(out, el)
			}
		}
		return newSame(out, nil), true
	case "forEach":
		fn := argOr(args, 0)
		for i := 0; i < n; i++ {
			if isHole(i) {
				continue
			}
			call(fn, at(i), i)
		}
		return Undefined, true
	case "find", "findIndex":
		fn := argOr(args, 0)
		for i := 0; i < n; i++ {
			v := at(i)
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
		fn := argOr(args, 0)
		for i := n - 1; i >= 0; i-- {
			v := at(i)
			if Truthy(call(fn, v, i)) {
				if name == "findLast" {
					return v, true
				}
				return float64(i), true
			}
		}
		if name == "findLast" {
			return Undefined, true
		}
		return -1.0, true
	case "some", "every":
		fn := argOr(args, 0)
		for i := 0; i < n; i++ {
			if isHole(i) {
				continue
			}
			t := Truthy(call(fn, at(i), i))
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
		for i := 0; i < n; i++ {
			if name == "indexOf" && isHole(i) {
				continue
			}
			v := at(i)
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
		sep := ","
		if len(args) > 0 && !IsNullish(args[0]) {
			sep = ToString(args[0])
		}
		return arrayJoinDyn(a, sep), true
	case "toString":
		return arrayJoinDyn(a, ","), true
	case "slice":
		var bounds []float64
		for _, x := range args {
			if IsNullish(x) {
				break
			}
			bounds = append(bounds, ToNumber(x))
		}
		start, end := sliceBounds(n, bounds)
		out := reflect.MakeSlice(sliceType, end-start, end-start)
		reflect.Copy(out, itemsF.Slice(start, end))
		return newSame(out, (*hs).slice(start, end)), true
	case "push":
		sl := itemsF
		for _, x := range args {
			sl = reflect.Append(sl, asValueReflect(x, elemType))
		}
		itemsF.Set(sl)
		return float64(sl.Len()), true
	case "unshift":
		*hs = nil
		if len(args) > 0 {
			next := reflect.MakeSlice(sliceType, len(args)+n, len(args)+n)
			for i, x := range args {
				next.Index(i).Set(asValueReflect(x, elemType))
			}
			reflect.Copy(next.Slice(len(args), len(args)+n), itemsF)
			itemsF.Set(next)
		}
		return float64(itemsF.Len()), true
	case "pop", "shift":
		if n == 0 {
			return Undefined, true
		}
		var v Value
		if name == "pop" {
			v = at(n - 1)
			itemsF.Set(itemsF.Slice(0, n-1))
			if *hs != nil && (*hs).clear(n-1) {
				*hs = nil
			}
		} else {
			v = at(0)
			itemsF.Set(itemsF.Slice(1, n))
			*hs = nil
		}
		return v, true
	case "concat":
		vals, _ := asArrayValues(a)
		out := append([]Value(nil), vals...)
		for _, x := range args {
			if xs, ok := asArrayValues(x); ok {
				out = append(out, xs...)
			} else {
				out = append(out, x)
			}
		}
		return &Array[Value]{Items: out}, true
	case "reduce":
		fn := argOr(args, 0)
		i := 0
		var acc Value
		if len(args) > 1 {
			acc = args[1]
		} else {
			for i < n && isHole(i) {
				i++
			}
			if i >= n {
				Throw(NewTypeError("Reduce of empty array with no initial value"))
			}
			acc = at(i)
			i++
		}
		for ; i < n; i++ {
			if isHole(i) {
				continue
			}
			acc = CallDynamic(fn, acc, at(i), float64(i), a)
		}
		return acc, true
	case "sort":
		fn := argOr(args, 0)
		idx := make([]int, n)
		for i := range idx {
			idx[i] = i
		}
		vals := make([]Value, n)
		for i := 0; i < n; i++ {
			vals[i] = at(i)
		}
		if !IsNullish(fn) {
			sort.SliceStable(idx, func(i, j int) bool {
				return ToNumber(CallDynamic(fn, vals[idx[i]], vals[idx[j]])) < 0
			})
		} else {
			sort.SliceStable(idx, func(i, j int) bool {
				return ToString(vals[idx[i]]) < ToString(vals[idx[j]])
			})
		}
		next := reflect.MakeSlice(sliceType, n, n)
		for i, orig := range idx {
			next.Index(i).Set(itemsF.Index(orig))
		}
		itemsF.Set(next)
		*hs = nil
		return a, true
	case "reverse":
		tmp := reflect.New(elemType).Elem()
		for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
			tmp.Set(itemsF.Index(i))
			itemsF.Index(i).Set(itemsF.Index(j))
			itemsF.Index(j).Set(tmp)
		}
		*hs = nil
		return a, true
	case "at":
		idx := int(ToNumber(argOr(args, 0)))
		if idx < 0 {
			idx += n
		}
		if idx < 0 || idx >= n {
			return Undefined, true
		}
		return at(idx), true
	case "keys":
		out := make([]float64, n)
		for i := 0; i < n; i++ {
			out[i] = float64(i)
		}
		return &Iter[float64]{Items: out}, true
	case "values":
		vals, _ := asArrayValues(a)
		return &Iter[Value]{Items: vals}, true
	case "entries":
		out := make([]*Array[Value], n)
		for i := 0; i < n; i++ {
			out[i] = NewArray[Value](float64(i), at(i))
		}
		return &Iter[*Array[Value]]{Items: out}, true
	case "splice":
		startF := ToNumber(argOr(args, 0))
		s := int(startF)
		if startF < 0 {
			s = n + int(startF)
		}
		if s < 0 {
			s = 0
		}
		if s > n {
			s = n
		}
		dc := n - s
		if len(args) > 1 {
			dc = int(ToNumber(args[1]))
			if dc < 0 {
				dc = 0
			}
			if dc > n-s {
				dc = n - s
			}
		}
		removed := reflect.MakeSlice(sliceType, dc, dc)
		reflect.Copy(removed, itemsF.Slice(s, s+dc))
		insCount := 0
		if len(args) > 2 {
			insCount = len(args) - 2
		}
		next := reflect.MakeSlice(sliceType, 0, n-dc+insCount)
		next = reflect.AppendSlice(next, itemsF.Slice(0, s))
		for i := 2; i < len(args); i++ {
			next = reflect.Append(next, asValueReflect(args[i], elemType))
		}
		next = reflect.AppendSlice(next, itemsF.Slice(s+dc, n))
		itemsF.Set(next)
		*hs = nil
		return newSame(removed, nil), true
	case "fill":
		var bounds []float64
		for _, x := range args[min(1, len(args)):] {
			bounds = append(bounds, ToNumber(x))
		}
		start, end := sliceBounds(n, bounds)
		fv := asValueReflect(argOr(args, 0), elemType)
		for i := start; i < end; i++ {
			itemsF.Index(i).Set(fv)
		}
		if *hs != nil && (*hs).clearRange(start, end) {
			*hs = nil
		}
		return a, true
	}
	return nil, false
}

func isNaNValue(v Value) bool {
	f, ok := v.(float64)
	return ok && f != f
}
