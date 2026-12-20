// Adapted from the ScriptC runtime comparator sort (Apache-2.0).
// Keep the pinned Node TimSort argument order, even for inconsistent comparators.

package core

const arraySortMinGallop = 7

type arraySortRun struct{ base, size int }

type arrayTimSort[T any] struct {
	values    []T
	temp      []T
	less      func(T, T) (bool, *Thrown)
	failure   *Thrown
	minGallop int
	runs      [85]arraySortRun
	count     int
}

func sortArraySnapshot[T any](values []T, less func(T, T) (bool, *Thrown)) *Thrown {
	if len(values) < 2 {
		return nil
	}
	s := arrayTimSort[T]{values: values, less: less, minGallop: arraySortMinGallop}
	n, remainder := len(values), 0
	for n >= 64 {
		remainder |= n & 1
		n >>= 1
	}
	minRun := n + remainder
	for low := 0; low < len(values); {
		length := s.countRun(low, len(values))
		if s.failure != nil {
			return s.failure
		}
		if length < minRun {
			forced := min(minRun, len(values)-low)
			s.binaryInsertion(low, low+length, low+forced)
			if s.failure != nil {
				return s.failure
			}
			length = forced
		}
		s.runs[s.count] = arraySortRun{low, length}
		s.count++
		s.collapse(false)
		if s.failure != nil {
			return s.failure
		}
		low += length
	}
	s.collapse(true)
	return s.failure
}

func (s *arrayTimSort[T]) lt(a, b T) bool {
	if s.failure != nil {
		return false
	}
	var less bool
	less, s.failure = s.less(a, b)
	return less
}

func (s *arrayTimSort[T]) countRun(low, high int) int {
	first := low + 1
	if first == high {
		return 1
	}
	a := s.values
	descending := s.lt(a[first], a[low])
	last := first + 1
	for s.failure == nil && last < high {
		less := s.lt(a[last], a[last-1])
		if s.failure != nil || less != descending {
			break
		}
		last++
	}
	if s.failure == nil && descending {
		for l, r := low, last-1; l < r; l, r = l+1, r-1 {
			a[l], a[r] = a[r], a[l]
		}
	}
	return last - low
}

func (s *arrayTimSort[T]) binaryInsertion(low, start, high int) {
	a := s.values
	if low == start {
		start++
	}
	for ; start < high; start++ {
		pivot := a[start]
		l, r := low, start
		for l < r {
			m := l + (r-l)/2
			less := s.lt(pivot, a[m])
			if s.failure != nil {
				return
			}
			if less {
				r = m
			} else {
				l = m + 1
			}
		}
		copy(a[l+1:start+1], a[l:start])
		a[l] = pivot
	}
}

// For an upper bound comparison, do not reverse or repeat comparator calls.
// A comparator may report inconsistent values, throw, or inspect its inputs.
func (s *arrayTimSort[T]) gallop(a []T, key T, hint int, upper bool) int {
	before := func(v T) bool {
		if upper {
			return !s.lt(key, v)
		}
		return s.lt(v, key)
	}
	right := before(a[hint])
	if s.failure != nil {
		return 0
	}
	old, step := 0, 1
	var l, r int
	if right {
		bound := len(a) - hint
		for step < bound {
			keep := before(a[hint+step])
			if s.failure != nil {
				return 0
			}
			if !keep {
				break
			}
			old, step = step, 2*step+1
		}
		l, r = hint+old, hint+min(step, bound)
	} else {
		bound := hint + 1
		for step < bound {
			keep := before(a[hint-step])
			if s.failure != nil {
				return 0
			}
			if keep {
				break
			}
			old, step = step, 2*step+1
		}
		l, r = hint-min(step, bound), hint-old
	}
	l++
	for l < r {
		m := l + (r-l)/2
		keep := before(a[m])
		if s.failure != nil {
			return 0
		}
		if keep {
			l = m + 1
		} else {
			r = m
		}
	}
	return r
}

func (s *arrayTimSort[T]) copyTemp(src []T) []T {
	if cap(s.temp) < len(src) {
		s.temp = make([]T, len(s.values)/2)
	}
	tmp := s.temp[:len(src)]
	copy(tmp, src)
	return tmp
}

func (s *arrayTimSort[T]) mergeLow(base, lenA, baseB, lenB int) {
	a := s.values
	tmp := s.copyTemp(a[base : base+lenA])
	dest, ia, ib := base, 0, baseB
	g := s.minGallop
	a[dest] = a[ib]
	dest, ib, lenB = dest+1, ib+1, lenB-1
	for lenB > 0 && lenA > 1 {
		wa, wb := 0, 0
		for wa < g && wb < g && lenA > 1 && lenB > 0 {
			less := s.lt(a[ib], tmp[ia])
			if s.failure != nil {
				return
			}
			if less {
				a[dest] = a[ib]
				ib, lenB = ib+1, lenB-1
				wa, wb = 0, wb+1
			} else {
				a[dest] = tmp[ia]
				ia, lenA = ia+1, lenA-1
				wa, wb = wa+1, 0
			}
			dest++
		}
		if lenB == 0 || lenA == 1 {
			break
		}
		g++
		for first := true; first || wa >= arraySortMinGallop || wb >= arraySortMinGallop; first = false {
			g = max(1, g-1)
			s.minGallop = g
			wa = s.gallop(tmp[ia:ia+lenA], a[ib], 0, true)
			if s.failure != nil {
				return
			}
			copy(a[dest:dest+wa], tmp[ia:ia+wa])
			dest, ia, lenA = dest+wa, ia+wa, lenA-wa
			if lenA <= 1 {
				goto remaining
			}
			a[dest] = a[ib]
			dest, ib, lenB = dest+1, ib+1, lenB-1
			if lenB == 0 {
				goto remaining
			}
			wb = s.gallop(a[ib:ib+lenB], tmp[ia], 0, false)
			if s.failure != nil {
				return
			}
			copy(a[dest:dest+wb], a[ib:ib+wb])
			dest, ib, lenB = dest+wb, ib+wb, lenB-wb
			if lenB == 0 {
				goto remaining
			}
			a[dest] = tmp[ia]
			dest, ia, lenA = dest+1, ia+1, lenA-1
			if lenA == 1 {
				goto remaining
			}
		}
		g++
		s.minGallop = g
	}
remaining:
	if lenB > 0 && lenA == 1 {
		copy(a[dest:dest+lenB], a[ib:ib+lenB])
		a[dest+lenB] = tmp[ia]
	} else if lenA > 0 {
		copy(a[dest:dest+lenA], tmp[ia:ia+lenA])
	}
}

func (s *arrayTimSort[T]) mergeHigh(base, lenA, baseB, lenB int) {
	a := s.values
	tmp := s.copyTemp(a[baseB : baseB+lenB])
	dest, ia, ib := baseB+lenB, base+lenA, lenB
	g := s.minGallop
	dest, ia, lenA = dest-1, ia-1, lenA-1
	a[dest] = a[ia]
	for lenA > 0 && lenB > 1 {
		wa, wb := 0, 0
		for wa < g && wb < g && lenA > 0 && lenB > 1 {
			less := s.lt(tmp[ib-1], a[ia-1])
			if s.failure != nil {
				return
			}
			dest--
			if less {
				ia, lenA = ia-1, lenA-1
				a[dest] = a[ia]
				wa, wb = wa+1, 0
			} else {
				ib, lenB = ib-1, lenB-1
				a[dest] = tmp[ib]
				wa, wb = 0, wb+1
			}
		}
		if lenA == 0 || lenB == 1 {
			break
		}
		g++
		for first := true; first || wa >= arraySortMinGallop || wb >= arraySortMinGallop; first = false {
			g = max(1, g-1)
			s.minGallop = g
			k := s.gallop(a[base:base+lenA], tmp[ib-1], lenA-1, true)
			if s.failure != nil {
				return
			}
			wa = lenA - k
			dest, ia, lenA = dest-wa, ia-wa, lenA-wa
			copy(a[dest:dest+wa], a[ia:ia+wa])
			if lenA == 0 {
				goto remaining
			}
			dest, ib, lenB = dest-1, ib-1, lenB-1
			a[dest] = tmp[ib]
			if lenB == 1 {
				goto remaining
			}
			k = s.gallop(tmp[:lenB], a[ia-1], lenB-1, false)
			if s.failure != nil {
				return
			}
			wb = lenB - k
			dest, ib, lenB = dest-wb, ib-wb, lenB-wb
			copy(a[dest:dest+wb], tmp[ib:ib+wb])
			if lenB <= 1 {
				goto remaining
			}
			dest, ia, lenA = dest-1, ia-1, lenA-1
			a[dest] = a[ia]
			if lenA == 0 {
				goto remaining
			}
		}
		g++
		s.minGallop = g
	}
remaining:
	if lenA > 0 && lenB == 1 {
		dest, ia = dest-lenA, ia-lenA
		copy(a[dest:dest+lenA], a[ia:ia+lenA])
		a[dest-1] = tmp[ib-1]
	} else if lenB > 0 {
		copy(a[dest-lenB:dest], tmp[ib-lenB:ib])
	}
}

func (s *arrayTimSort[T]) mergeAt(i int) {
	a := s.values
	left, right := s.runs[i], s.runs[i+1]
	s.runs[i].size += right.size
	if i+3 == s.count {
		s.runs[i+1] = s.runs[i+2]
	}
	s.count--
	k := s.gallop(a[left.base:left.base+left.size], a[right.base], 0, true)
	if s.failure != nil {
		return
	}
	left.base, left.size = left.base+k, left.size-k
	if left.size == 0 {
		return
	}
	right.size = s.gallop(a[right.base:right.base+right.size], a[left.base+left.size-1], right.size-1, false)
	if s.failure != nil || right.size == 0 {
		return
	}
	if left.size <= right.size {
		s.mergeLow(left.base, left.size, right.base, right.size)
	} else {
		s.mergeHigh(left.base, left.size, right.base, right.size)
	}
}

func (s *arrayTimSort[T]) invariant(i int) bool {
	return i < 2 || s.runs[i-2].size > s.runs[i-1].size+s.runs[i].size
}

func (s *arrayTimSort[T]) collapse(force bool) {
	for s.count > 1 && s.failure == nil {
		i := s.count - 2
		if force || !s.invariant(i+1) || !s.invariant(i) {
			if i > 0 && s.runs[i-1].size < s.runs[i+1].size {
				i--
			}
		} else if s.runs[i].size > s.runs[i+1].size {
			break
		}
		s.mergeAt(i)
	}
}
