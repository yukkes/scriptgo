package rt

// Dynamic access to Map and Set values whose static type was erased (for
// example a ReadonlyMap held as rt.Value): m.get(k), m.keys(), m.size, ...

func argOr(args []Value, i int) Value {
	if i < len(args) {
		return args[i]
	}
	return Undefined
}

func (m *OrderedMap[K, V]) HasMethod(name string) bool {
	switch name {
	case "get", "set", "has", "delete", "clear", "keys", "values", "entries", "forEach":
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
		return m.GetValue(k), true
	case "set":
		m.Set(As[K](argOr(args, 0)), As[V](argOr(args, 1)))
		return m, true
	case "has":
		return m.Has(As[K](argOr(args, 0))), true
	case "delete":
		return m.Delete(As[K](argOr(args, 0))), true
	case "clear":
		m.Clear()
		return Undefined, true
	case "keys":
		return m.KeysIter(), true
	case "values":
		return m.ValuesIter(), true
	case "entries":
		return m.EntriesIter(), true
	case "forEach":
		fn := argOr(args, 0)
		m.Entries(func(k K, v V) bool {
			CallDynamic(fn, v, k, m)
			return true
		})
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
	case "add", "has", "delete", "clear", "keys", "values", "entries", "forEach":
		return true
	}
	return false
}

func (s *OrderedSet[T]) CallMethod(name string, args ...Value) (Value, bool) {
	switch name {
	case "add":
		s.Add(As[T](argOr(args, 0)))
		return s, true
	case "has":
		return s.Has(As[T](argOr(args, 0))), true
	case "delete":
		return s.Delete(As[T](argOr(args, 0))), true
	case "clear":
		s.Clear()
		return Undefined, true
	case "keys", "values":
		return s.ValuesIter(), true
	case "entries":
		var out []*Array[Value]
		for _, v := range s.Values() {
			out = append(out, NewArray[Value](v, v))
		}
		return &Iter[*Array[Value]]{Items: out}, true
	case "forEach":
		fn := argOr(args, 0)
		for _, v := range s.Values() {
			CallDynamic(fn, v, v, s)
		}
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
