package core

// TextMap keys are immutable UTF-16 code units. No UTF-8 projection or
// normalization is applied to lookup, deletion, or iteration.
type TextMap[V any] struct{ orderedMap[Text, V] }

func NewTextMap[V any]() *TextMap[V] { return &TextMap[V]{} }
func (m *TextMap[V]) Set(key Text, value V) *TextMap[V] {
	m.orderedMap.Set(key, value)
	return m
}

type TextSet struct{ keys TextMap[struct{}] }

func NewTextSet() *TextSet              { return &TextSet{} }
func (s *TextSet) Size() float64        { return s.keys.Size() }
func (s *TextSet) Has(key Text) bool    { return s.keys.Has(key) }
func (s *TextSet) Delete(key Text) bool { return s.keys.Delete(key) }
func (s *TextSet) Clear()               { s.keys.Clear() }
func (s *TextSet) Add(key Text) *TextSet {
	s.keys.Set(key, struct{}{})
	return s
}
func (s *TextSet) IterEnter()              { s.keys.IterEnter() }
func (s *TextSet) IterExit()               { s.keys.IterExit() }
func (s *TextSet) IterStart() float64      { return s.keys.IterStart() }
func (s *TextSet) IterCount() float64      { return s.keys.IterCount() }
func (s *TextSet) IterLive(i float64) bool { return s.keys.IterLive(i) }
func (s *TextSet) IterKey(i float64) Text  { return s.keys.IterKey(i) }

// TextSetFromDense inserts in seed order without retaining the array.
func TextSetFromDense(seed *Array[Text]) *TextSet {
	out := NewTextSet()
	seed.eachDense(func(key Text) { out.Add(key) })
	return out
}
