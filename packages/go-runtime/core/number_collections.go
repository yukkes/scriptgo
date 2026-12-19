package core

import "math"

// Normalize non-reflexive NaN and the two signed zero representations before
// using a numeric key. Go's map equality alone would lose a NaN insertion.
func numberKey(n float64) uint64 {
	switch {
	case n == 0:
		return 0
	case math.IsNaN(n):
		return 0x7ff8000000000000
	default:
		return math.Float64bits(n)
	}
}

type numberEntry[V any] struct {
	key   uint64
	value V
	live  bool
}

// NumberMap preserves insertion order. A live cursor can outlast deletion or
// clear, so indexes remain stable until every active cursor has exited.
type NumberMap[V any] struct {
	lookup  map[uint64]int
	entries []numberEntry[V]
	active  int
}

func NewNumberMap[V any]() *NumberMap[V] { return &NumberMap[V]{} }
func (m *NumberMap[V]) Size() float64    { return float64(len(m.lookup)) }
func (m *NumberMap[V]) Set(key float64, value V) *NumberMap[V] {
	if m.lookup == nil {
		m.lookup = make(map[uint64]int)
	}
	k := numberKey(key)
	if i, present := m.lookup[k]; present {
		m.entries[i].value = value
		return m
	}
	m.lookup[k] = len(m.entries)
	m.entries = append(m.entries, numberEntry[V]{key: k, value: value, live: true})
	return m
}
func (m *NumberMap[V]) Get(key float64) (V, bool) {
	if i, present := m.lookup[numberKey(key)]; present {
		return m.entries[i].value, true
	}
	var zero V
	return zero, false
}
func (m *NumberMap[V]) Has(key float64) bool {
	_, present := m.lookup[numberKey(key)]
	return present
}
func (m *NumberMap[V]) Delete(key float64) bool {
	k := numberKey(key)
	i, present := m.lookup[k]
	if !present {
		return false
	}
	delete(m.lookup, k)
	m.entries[i] = numberEntry[V]{}
	m.compact()
	return true
}
func (m *NumberMap[V]) Clear() {
	clear(m.lookup)
	clear(m.entries)
	if m.active == 0 {
		m.entries = m.entries[:0]
	}
}
func (m *NumberMap[V]) compact() {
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
func (m *NumberMap[V]) IterEnter() { m.active++ }
func (m *NumberMap[V]) IterExit() {
	if m.active == 0 {
		panic("scriptgo: collection cursor exit without entry")
	}
	m.active--
	m.compact()
}
func (m *NumberMap[V]) IterStart() float64 { return 0 }
func (m *NumberMap[V]) IterCount() float64 { return float64(len(m.entries)) }
func (m *NumberMap[V]) IterLive(i float64) bool {
	return i >= 0 && i < float64(len(m.entries)) && math.Trunc(i) == i && m.entries[int(i)].live
}
func (m *NumberMap[V]) IterKey(i float64) float64 {
	if !m.IterLive(i) {
		panic("scriptgo: collection cursor does not name a live key")
	}
	return math.Float64frombits(m.entries[int(i)].key)
}
func (m *NumberMap[V]) IterValue(i float64) V {
	if !m.IterLive(i) {
		panic("scriptgo: collection cursor does not name a live value")
	}
	return m.entries[int(i)].value
}

type NumberSet struct{ keys NumberMap[struct{}] }

func NewNumberSet() *NumberSet               { return &NumberSet{} }
func (s *NumberSet) Size() float64           { return s.keys.Size() }
func (s *NumberSet) Has(key float64) bool    { return s.keys.Has(key) }
func (s *NumberSet) Delete(key float64) bool { return s.keys.Delete(key) }
func (s *NumberSet) Clear()                  { s.keys.Clear() }
func (s *NumberSet) Add(key float64) *NumberSet {
	s.keys.Set(key, struct{}{})
	return s
}
func (s *NumberSet) IterEnter()                { s.keys.IterEnter() }
func (s *NumberSet) IterExit()                 { s.keys.IterExit() }
func (s *NumberSet) IterStart() float64        { return s.keys.IterStart() }
func (s *NumberSet) IterCount() float64        { return s.keys.IterCount() }
func (s *NumberSet) IterLive(i float64) bool   { return s.keys.IterLive(i) }
func (s *NumberSet) IterKey(i float64) float64 { return s.keys.IterKey(i) }
