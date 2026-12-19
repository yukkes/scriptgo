package core

import "math"

type orderedEntry[K comparable, V any] struct {
	key   K
	value V
	live  bool
}

// orderedMap preserves insertion order. A live cursor can outlast deletion or
// clear, so indexes remain stable until every active cursor has exited.
type orderedMap[K comparable, V any] struct {
	lookup  map[K]int
	entries []orderedEntry[K, V]
	active  int
}

func (m *orderedMap[K, V]) Size() float64 { return float64(len(m.lookup)) }
func (m *orderedMap[K, V]) Set(key K, value V) *orderedMap[K, V] {
	if m.lookup == nil {
		m.lookup = make(map[K]int)
	}
	k := key
	if i, present := m.lookup[k]; present {
		m.entries[i].value = value
		return m
	}
	m.lookup[k] = len(m.entries)
	m.entries = append(m.entries, orderedEntry[K, V]{key: k, value: value, live: true})
	return m
}
func (m *orderedMap[K, V]) Get(key K) (V, bool) {
	if i, present := m.lookup[key]; present {
		return m.entries[i].value, true
	}
	var zero V
	return zero, false
}
func (m *orderedMap[K, V]) Has(key K) bool {
	_, present := m.lookup[key]
	return present
}
func (m *orderedMap[K, V]) Delete(key K) bool {
	k := key
	i, present := m.lookup[k]
	if !present {
		return false
	}
	delete(m.lookup, k)
	m.entries[i] = orderedEntry[K, V]{}
	m.compact()
	return true
}
func (m *orderedMap[K, V]) Clear() {
	clear(m.lookup)
	clear(m.entries)
	if m.active == 0 {
		m.entries = m.entries[:0]
	}
}
func (m *orderedMap[K, V]) compact() {
	if m.active != 0 || len(m.entries) < 64 || len(m.lookup) > len(m.entries)/2 {
		return
	}
	out := m.entries[:0]
	for _, slot := range m.entries {
		if slot.live {
			m.lookup[slot.key] = len(out)
			out = append(out, slot)
		}
	}
	clear(m.entries[len(out):])
	m.entries = out
}
func (m *orderedMap[K, V]) IterEnter() { m.active++ }
func (m *orderedMap[K, V]) IterExit() {
	if m.active == 0 {
		panic("scriptgo: collection cursor exit without entry")
	}
	m.active--
	m.compact()
}
func (m *orderedMap[K, V]) IterStart() float64 { return 0 }
func (m *orderedMap[K, V]) IterCount() float64 { return float64(len(m.entries)) }
func (m *orderedMap[K, V]) IterLive(i float64) bool {
	return i >= 0 && i < float64(len(m.entries)) && math.Trunc(i) == i && m.entries[int(i)].live
}
func (m *orderedMap[K, V]) IterKey(i float64) K {
	if !m.IterLive(i) {
		panic("scriptgo: collection cursor does not name a live key")
	}
	return m.entries[int(i)].key
}
func (m *orderedMap[K, V]) IterValue(i float64) V {
	if !m.IterLive(i) {
		panic("scriptgo: collection cursor does not name a live value")
	}
	return m.entries[int(i)].value
}
