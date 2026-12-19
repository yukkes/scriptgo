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

// NumberMap supports the non-iterating part of the Map contract. Enumeration
// is deliberately absent until the backend can provide ordered live cursors.
type NumberMap[V any] struct{ items map[uint64]V }

func NewNumberMap[V any]() *NumberMap[V] { return &NumberMap[V]{} }
func (m *NumberMap[V]) Size() float64    { return float64(len(m.items)) }
func (m *NumberMap[V]) Set(key float64, value V) *NumberMap[V] {
	if m.items == nil {
		m.items = make(map[uint64]V)
	}
	m.items[numberKey(key)] = value
	return m
}
func (m *NumberMap[V]) Get(key float64) (V, bool) {
	value, present := m.items[numberKey(key)]
	return value, present
}
func (m *NumberMap[V]) Has(key float64) bool {
	_, present := m.Get(key)
	return present
}
func (m *NumberMap[V]) Delete(key float64) bool {
	id := numberKey(key)
	if _, present := m.items[id]; !present {
		return false
	}
	delete(m.items, id)
	return true
}
func (m *NumberMap[V]) Clear() { clear(m.items) }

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
