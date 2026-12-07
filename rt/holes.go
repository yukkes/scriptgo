package rt

import (
	"fmt"
	"math/bits"
	"sort"
	"strings"
)

// holeBits tracks unset indices (holes) in an Array[T]'s dense Items slice.
// Bit i is 1 iff index i is a hole. When count reaches 0, the array drops its
// *holeBits pointer back to nil so dense arrays pay only a nil check.
type holeBits struct {
	words []uint64
	count int
}

func (h *holeBits) has(i int) bool {
	if h == nil || i < 0 {
		return false
	}
	w := i >> 6
	if w >= len(h.words) {
		return false
	}
	return h.words[w]&(uint64(1)<<(uint(i)&63)) != 0
}

func (h *holeBits) mark(i int) {
	w := i >> 6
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
	lastW := (hi - 1) >> 6
	if lastW >= len(h.words) {
		grown := make([]uint64, lastW+1)
		copy(grown, h.words)
		h.words = grown
	}
	w := lo >> 6
	loBit := uint(lo) & 63
	if w == lastW {
		mask := (^uint64(0) << loBit) & (^uint64(0) >> (64 - uint(hi-w*64)))
		h.count += bits.OnesCount64(mask &^ h.words[w])
		h.words[w] |= mask
		return
	}
	firstMask := ^uint64(0) << loBit
	h.count += bits.OnesCount64(firstMask &^ h.words[w])
	h.words[w] |= firstMask
	for w++; w < lastW; w++ {
		h.count += bits.OnesCount64(^h.words[w])
		h.words[w] = ^uint64(0)
	}
	lastMask := ^uint64(0) >> (64 - uint(hi-lastW*64))
	h.count += bits.OnesCount64(lastMask &^ h.words[lastW])
	h.words[lastW] |= lastMask
}

// clear unsets hole bit i and reports whether no holes remain.
func (h *holeBits) clear(i int) bool {
	if h == nil || i < 0 {
		return true
	}
	w := i >> 6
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
	maxLen := len(h.words) * 64
	if hi > maxLen {
		hi = maxLen
	}
	if lo >= hi {
		return h.count == 0
	}
	lastW := (hi - 1) >> 6
	w := lo >> 6
	loBit := uint(lo) & 63
	if w == lastW {
		mask := (^uint64(0) << loBit) & (^uint64(0) >> (64 - uint(hi-w*64)))
		h.count -= bits.OnesCount64(h.words[w] & mask)
		h.words[w] &^= mask
		return h.count == 0
	}
	firstMask := ^uint64(0) << loBit
	h.count -= bits.OnesCount64(h.words[w] & firstMask)
	h.words[w] &^= firstMask
	for w++; w < lastW; w++ {
		h.count -= bits.OnesCount64(h.words[w])
		h.words[w] = 0
	}
	lastMask := ^uint64(0) >> (64 - uint(hi-lastW*64))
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
		h.words = nil
		h.count = 0
		return true
	}
	if len(h.words)*64 <= n {
		return h.count == 0
	}
	h.clearRange(n, len(h.words)*64)
	need := (n + 63) >> 6
	if need < len(h.words) {
		h.words = h.words[:need]
	}
	return h.count == 0
}

func (h *holeBits) clone() *holeBits {
	if h == nil || h.count == 0 {
		return nil
	}
	w := make([]uint64, len(h.words))
	copy(w, h.words)
	return &holeBits{words: w, count: h.count}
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

func arrayOwnIndexKeys(ga goArray) []string {
	if prefixLen, tail, isSparse := ga.sparseKeys(); isSparse {
		h := *ga.holeSlot()
		var ks []string
		for i := 0; i < prefixLen; i++ {
			if h != nil && h.has(i) {
				continue
			}
			ks = append(ks, NumberToString(float64(i)))
		}
		sort.Ints(tail)
		for _, k := range tail {
			ks = append(ks, NumberToString(float64(k)))
		}
		return ks
	}
	n := arrayLenDyn(ga)
	h := *ga.holeSlot()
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
	prefixLen, tail, isSparse := ga.sparseKeys()
	h := *ga.holeSlot()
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
		for i := 0; i < prefixLen; i++ {
			if h != nil && h.has(i) {
				emptyRun++
				continue
			}
			flushEmpty()
			parts = append(parts, inspect(arrayAtDyn(ga, i), depth+1))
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
	if isNilPointer(v) {
		return nil, false
	}
	vals, ok := asArrayValues(v)
	if !ok {
		return nil, false
	}
	h := *ga.holeSlot()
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
