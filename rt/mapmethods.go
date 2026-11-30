package rt

// Dynamic method dispatch for Map and Set values held as rt.Value (for
// example behind ReadonlyMap-typed or any-typed references).

func argOr(args []Value, i int) Value {
	if i < len(args) {
		return args[i]
	}
	return Undefined
}

func (m *OrderedMap[K, V]) HasMethod(name string) bool {
	switch name {
	case "get", "has", "set", "delete", "keys", "values", "entries", "forEach", "clear":
		return true
	}
	return false
}

func (m *OrderedMap[K, V]) CallMethod(name string, args ...Value) (Value, bool) {
	switch name {
	case "get":
		k := As[K](argOr(args, 0))
		if !m.Has(k) {
			return Undefined, true
		}
		return Value(m.Get(k)), true
	case "has":
		return m.Has(As[K](argOr(args, 0))), true
	case "set":
		return m.Set(As[K](argOr(args, 0)), As[V](argOr(args, 1))), true
	case "delete":
		return m.Delete(As[K](argOr(args, 0))), true
	case "keys":
		return NewArray(ToValues(m.KeysArray().Items)...), true
	case "values":
		return NewArray(ToValues(m.ValuesArray().Items)...), true
	case "entries":
		var out []Value
		m.Entries(func(k K, v V) bool {
			out = append(out, NewArray[Value](k, v))
			return true
		})
		return NewArray(out...), true
	case "forEach":
		fn := argOr(args, 0)
		m.Entries(func(k K, v V) bool {
			CallDynamic(fn, v, k, m)
			return true
		})
		return Undefined, true
	case "clear":
		m.Clear()
		return Undefined, true
	}
	return nil, false
}

func (m *OrderedMap[K, V]) GetField(name string) (Value, bool) {
	if name == "size" {
		return m.Size(), true
	}
	return nil, false
}

func (m *OrderedMap[K, V]) SetField(string, Value) bool { return false }

func (s *OrderedSet[T]) HasMethod(name string) bool {
	switch name {
	case "has", "add", "delete", "values", "keys", "forEach", "clear":
		return true
	}
	return false
}

func (s *OrderedSet[T]) CallMethod(name string, args ...Value) (Value, bool) {
	switch name {
	case "has":
		return s.Has(As[T](argOr(args, 0))), true
	case "add":
		return s.Add(As[T](argOr(args, 0))), true
	case "delete":
		return s.Delete(As[T](argOr(args, 0))), true
	case "values", "keys":
		return NewArray(ToValues(s.Values())...), true
	case "forEach":
		fn := argOr(args, 0)
		for _, v := range s.Values() {
			CallDynamic(fn, v, v, s)
		}
		return Undefined, true
	case "clear":
		s.m.Clear()
		return Undefined, true
	}
	return nil, false
}

func (s *OrderedSet[T]) GetField(name string) (Value, bool) {
	if name == "size" {
		return s.Size(), true
	}
	return nil, false
}

func (s *OrderedSet[T]) SetField(string, Value) bool { return false }
