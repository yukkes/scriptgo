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

// NumberMap feeds canonical numeric keys to the shared insertion-order
// implementation. IEEE NaN and signed zeros use the JavaScript key rules.
type NumberMap[V any] struct{ orderedMap[uint64, V] }

func NewNumberMap[V any]() *NumberMap[V] { return &NumberMap[V]{} }
func (m *NumberMap[V]) Set(key float64, value V) *NumberMap[V] {
	m.orderedMap.Set(numberKey(key), value)
	return m
}
func (m *NumberMap[V]) Get(key float64) (V, bool) { return m.orderedMap.Get(numberKey(key)) }
func (m *NumberMap[V]) Has(key float64) bool      { return m.orderedMap.Has(numberKey(key)) }
func (m *NumberMap[V]) Delete(key float64) bool   { return m.orderedMap.Delete(numberKey(key)) }
func (m *NumberMap[V]) IterKey(i float64) float64 {
	return math.Float64frombits(m.orderedMap.IterKey(i))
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

// NumberSetFromDense inserts in seed order without retaining the array.
func NumberSetFromDense(seed *Array[float64]) *NumberSet {
	out := NewNumberSet()
	seed.eachDense(func(key float64) { out.Add(key) })
	return out
}
