package rt

import (
	"fmt"
	"math/bits"
	"reflect"
	"sort"
	"strings"
)

// holeBits tracks unset indices (holes) in an Array[T]'s dense Items slice.
// Bit i is 1 iff index i is a hole. Bits 0..63 live inline in w0 so arrays
// up to length 64 need no slice allocation. When count reaches 0, the array
// drops its *holeBits pointer back to nil so dense arrays pay only a nil check.
type holeBits struct {
	w0    uint64
	words []uint64 // word w holds bits 64*(w+1) .. 64*(w+2)-1
	count int
}

func (h *holeBits) has(i int) bool {
	if h == nil || i < 0 {
		return false
	}
	if i < 64 {
		return h.w0&(uint64(1)<<uint(i)) != 0
	}
	w := (i >> 6) - 1
	if w >= len(h.words) {
		return false
	}
	return h.words[w]&(uint64(1)<<(uint(i)&63)) != 0
}

func (h *holeBits) mark(i int) {
	if i < 64 {
		bit := uint64(1) << uint(i)
		if h.w0&bit == 0 {
			h.w0 |= bit
			h.count++
		}
		return
	}
	w := (i >> 6) - 1
	if w >= len(h.words) {
		grown := make([]uint64, w+1)
		copy(grown, h.words)
		h.words = grown
	}
	bit := uint64(1) << (uint(i) & 63)
	if h.words[w]&bit == 0 {
		h.words[w] |= bit
		h.count++
	}
}

func (h *holeBits) markRange(lo, hi int) {
	if lo >= hi {
		return
	}
	if lo < 64 {
		end := hi
		if end > 64 {
			end = 64
		}
		mask := (^uint64(0) << uint(lo)) & (^uint64(0) >> (64 - uint(end)))
		h.count += bits.OnesCount64(mask &^ h.w0)
		h.w0 |= mask
		if hi <= 64 {
			return
		}
		lo = 64
	}
	firstW := (lo >> 6) - 1
	lastW := ((hi - 1) >> 6) - 1
	if lastW >= len(h.words) {
		grown := make([]uint64, lastW+1)
		copy(grown, h.words)
		h.words = grown
	}
	loBit := uint(lo) & 63
	hiInLast := uint(hi - (lastW+1)*64)
	if firstW == lastW {
		mask := (^uint64(0) << loBit) & (^uint64(0) >> (64 - hiInLast))
		h.count += bits.OnesCount64(mask &^ h.words[firstW])
		h.words[firstW] |= mask
		return
	}
	firstMask := ^uint64(0) << loBit
	h.count += bits.OnesCount64(firstMask &^ h.words[firstW])
	h.words[firstW] |= firstMask
	for w := firstW + 1; w < lastW; w++ {
		h.count += bits.OnesCount64(^h.words[w])
		h.words[w] = ^uint64(0)
	}
	lastMask := ^uint64(0) >> (64 - hiInLast)
	h.count += bits.OnesCount64(lastMask &^ h.words[lastW])
	h.words[lastW] |= lastMask
}

// clear unsets hole bit i and reports whether no holes remain.
func (h *holeBits) clear(i int) bool {
	if h == nil || i < 0 {
		return true
	}
	if i < 64 {
		bit := uint64(1) << uint(i)
		if h.w0&bit != 0 {
			h.w0 &^= bit
			h.count--
		}
		return h.count == 0
	}
	w := (i >> 6) - 1
	if w >= len(h.words) {
		return h.count == 0
	}
	bit := uint64(1) << (uint(i) & 63)
	if h.words[w]&bit != 0 {
		h.words[w] &^= bit
		h.count--
	}
	return h.count == 0
}

// clearRange unsets hole bits in [lo, hi) and reports whether no holes remain.
func (h *holeBits) clearRange(lo, hi int) bool {
	if h == nil {
		return true
	}
	if lo >= hi {
		return h.count == 0
	}
	if lo < 64 {
		end := hi
		if end > 64 {
			end = 64
		}
		mask := (^uint64(0) << uint(lo)) & (^uint64(0) >> (64 - uint(end)))
		h.count -= bits.OnesCount64(h.w0 & mask)
		h.w0 &^= mask
		if hi <= 64 {
			return h.count == 0
		}
		lo = 64
	}
	maxLen := (len(h.words) + 1) * 64
	if hi > maxLen {
		hi = maxLen
	}
	if lo >= hi {
		return h.count == 0
	}
	firstW := (lo >> 6) - 1
	lastW := ((hi - 1) >> 6) - 1
	loBit := uint(lo) & 63
	hiInLast := uint(hi - (lastW+1)*64)
	if firstW == lastW {
		mask := (^uint64(0) << loBit) & (^uint64(0) >> (64 - hiInLast))
		h.count -= bits.OnesCount64(h.words[firstW] & mask)
		h.words[firstW] &^= mask
		return h.count == 0
	}
	firstMask := ^uint64(0) << loBit
	h.count -= bits.OnesCount64(h.words[firstW] & firstMask)
	h.words[firstW] &^= firstMask
	for w := firstW + 1; w < lastW; w++ {
		h.count -= bits.OnesCount64(h.words[w])
		h.words[w] = 0
	}
	lastMask := ^uint64(0) >> (64 - hiInLast)
	h.count -= bits.OnesCount64(h.words[lastW] & lastMask)
	h.words[lastW] &^= lastMask
	return h.count == 0
}

// truncate clears all hole bits >= n and reports whether no holes remain.
func (h *holeBits) truncate(n int) bool {
	if h == nil {
		return true
	}
	if n <= 0 {
		h.w0 = 0
		h.words = nil
		h.count = 0
		return true
	}
	maxLen := (len(h.words) + 1) * 64
	if n < maxLen {
		h.clearRange(n, maxLen)
	}
	if n <= 64 {
		h.words = nil
	} else {
		need := (n - 1) >> 6
		if need < len(h.words) {
			h.words = h.words[:need]
		}
	}
	return h.count == 0
}

func (h *holeBits) clone() *holeBits {
	if h == nil || h.count == 0 {
		return nil
	}
	var w []uint64
	if len(h.words) > 0 {
		w = make([]uint64, len(h.words))
		copy(w, h.words)
	}
	return &holeBits{w0: h.w0, words: w, count: h.count}
}

func (h *holeBits) slice(start, end int) *holeBits {
	if h == nil || h.count == 0 || start >= end {
		return nil
	}
	var out *holeBits
	for i := start; i < end; i++ {
		if h.has(i) {
			if out == nil {
				out = &holeBits{}
			}
			out.mark(i - start)
		}
	}
	return out
}

func arrayPrefixLen(ga goArray) int {
	rv := reflect.ValueOf(ga)
	if !rv.IsValid() || rv.IsNil() {
		return 0
	}
	return rv.Elem().Field(arrayItemsField).Len()
}

func arrayHasIndex(ga goArray, i int) bool {
	if i < 0 {
		return false
	}
	b := ga.arrayBasePtr()
	if b == nil {
		return false
	}
	prefixLen := arrayPrefixLen(ga)
	if i < prefixLen {
		return b.holes == nil || !b.holes.has(i)
	}
	if b.sparse != nil && i < b.sparse.length {
		_, ok := b.sparse.m[i]
		return ok
	}
	return false
}

func arrayDeleteIndex(ga goArray, i int) {
	if i < 0 {
		return
	}
	b := ga.arrayBasePtr()
	if b == nil {
		return
	}
	rv := reflect.ValueOf(ga)
	if !rv.IsValid() || rv.IsNil() {
		return
	}
	s := rv.Elem().Field(arrayItemsField)
	if i < s.Len() {
		s.Index(i).SetZero()
		if b.holes == nil {
			b.holes = &holeBits{}
		}
		b.holes.mark(i)
		return
	}
	if b.sparse != nil {
		delete(b.sparse.m, i)
	}
}

func arrayOwnIndexKeys(ga goArray) []string {
	b := ga.arrayBasePtr()
	if b == nil {
		return nil
	}
	if b.sparse != nil {
		prefixLen := arrayPrefixLen(ga)
		h := b.holes
		var ks []string
		for i := 0; i < prefixLen; i++ {
			if h != nil && h.has(i) {
				continue
			}
			ks = append(ks, NumberToString(float64(i)))
		}
		tail := make([]int, 0, len(b.sparse.m))
		for k := range b.sparse.m {
			tail = append(tail, k)
		}
		sort.Ints(tail)
		for _, k := range tail {
			ks = append(ks, NumberToString(float64(k)))
		}
		return ks
	}
	n := arrayLenDyn(ga)
	h := b.holes
	if h == nil || h.count == 0 {
		ks := make([]string, n)
		for i := 0; i < n; i++ {
			ks[i] = NumberToString(float64(i))
		}
		return ks
	}
	ks := make([]string, 0, n-h.count)
	for i := 0; i < n; i++ {
		if !h.has(i) {
			ks = append(ks, NumberToString(float64(i)))
		}
	}
	return ks
}

func formatEmptyRun(count int) string {
	if count == 1 {
		return "<1 empty item>"
	}
	return fmt.Sprintf("<%d empty items>", count)
}

func inspectArrayWithHoles(ga goArray, depth int) (string, bool) {
	b := ga.arrayBasePtr()
	if b == nil {
		return "", false
	}
	isSparse := b.sparse != nil
	h := b.holes
	if !isSparse && (h == nil || h.count == 0) {
		return "", false
	}
	n := arrayLenDyn(ga)
	if n == 0 {
		return "[]", true
	}
	if depth > 2 {
		return "[Array]", true
	}
	var parts []string
	emptyRun := 0
	flushEmpty := func() {
		if emptyRun > 0 {
			parts = append(parts, formatEmptyRun(emptyRun))
			emptyRun = 0
		}
	}
	if isSparse {
		prefixLen := arrayPrefixLen(ga)
		for i := 0; i < prefixLen; i++ {
			if h != nil && h.has(i) {
				emptyRun++
				continue
			}
			flushEmpty()
			parts = append(parts, inspect(arrayAtDyn(ga, i), depth+1))
		}
		tail := make([]int, 0, len(b.sparse.m))
		for k := range b.sparse.m {
			tail = append(tail, k)
		}
		sort.Ints(tail)
		pos := prefixLen
		for _, k := range tail {
			if k > pos {
				emptyRun += k - pos
			}
			flushEmpty()
			parts = append(parts, inspect(arrayAtDyn(ga, k), depth+1))
			pos = k + 1
		}
		if n > pos {
			emptyRun += n - pos
		}
		flushEmpty()
	} else {
		for i := 0; i < n; i++ {
			if h.has(i) {
				emptyRun++
				continue
			}
			flushEmpty()
			parts = append(parts, inspect(arrayAtDyn(ga, i), depth+1))
		}
		flushEmpty()
	}
	return "[ " + strings.Join(parts, ", ") + " ]", true
}

// presentArrayValues returns the non-hole values of an array (for Array.prototype.flat).
func presentArrayValues(v Value) ([]Value, bool) {
	ga, ok := v.(goArray)
	if !ok {
		return asArrayValues(v)
	}
	b := ga.arrayBasePtr()
	if b == nil {
		return nil, false
	}
	vals, ok := asArrayValues(v)
	if !ok {
		return nil, false
	}
	h := b.holes
	if h == nil || h.count == 0 {
		return vals, true
	}
	out := make([]Value, 0, len(vals)-h.count)
	for i, x := range vals {
		if !h.has(i) {
			out = append(out, x)
		}
	}
	return out, true
}
