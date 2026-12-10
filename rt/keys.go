package rt

import (
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

// A JavaScript object lists its properties in insertion order. A generated
// struct lists its fields in one fixed order: the order of the object
// literal that builds its type (gen/emit), which is the insertion order of
// most objects of that type. An object whose properties were added in
// another order (by a spread, a later assignment, JSON.parse, an object
// literal written in another order) records it in its X_keys field, and
// InspectFields, which keys, entries, spread, JSON and inspection read,
// lists the properties in that order.

type keyEdge struct {
	name string
	idx  int // declared field index, or -1 for undeclared property
	next *Keys
}

// Keys is an immutable property order. Objects share one Keys until one of
// them adds a property, which transitions along the FieldOrder's shared trie.
type Keys struct {
	names       []string
	freshIdxs   []int16                   // while fresh (no string keys yet): touched field indices
	fresh       bool                      // the object is being constructed (KeyFresh): names grows in place
	inOrder     bool                      // while fresh: all touched keys so far are in field order
	complete    bool                      // names lists every own property of the object
	lastIdx     int                       // while fresh: highest field index touched so far
	decl        *FieldOrder               // owning FieldOrder for shared trie nodes (nil if unshared)
	presentMask [4]uint64                 // bit i set when declared field i (<256) is in names (shared trie & fresh nodes)
	edges       atomic.Pointer[[]keyEdge] // lock-free child transitions by appended property name
}

func (k *Keys) syncFreshNames(decl *FieldOrder) {
	if len(k.freshIdxs) == 0 {
		return
	}
	decl.init()
	for _, idx := range k.freshIdxs {
		k.names = append(k.names, decl.names[idx])
	}
	k.freshIdxs = k.freshIdxs[:0]
}

// fieldIdxEntry is an 8-byte pointer-free hash slot referencing f.Names[off:off+n].
type fieldIdxEntry struct {
	off uint32
	n   uint16
	idx int16 // declared field index, or -1 for empty slot
}

var emptyFieldIdxTab = []fieldIdxEntry{{idx: -1}}

// FieldOrder is the field order of a struct type. Generated code declares
// it as static data (Names separated by NUL) and it is indexed on first use.
type FieldOrder struct {
	Names      string
	Opts       string   // '1' at index i when declared field i is optional ('2': an rt.Value field whose undefined is present); "" if none
	GoIdx      []uint16 // optional: GoIdx[i] is the Go struct field offset from fieldBase for JS field i (nil => identity)
	once       sync.Once
	names      []string
	index      map[string]int
	idxTab     atomic.Pointer[[]fieldIdxEntry]
	numReq     int                       // count of non-hidden required declared fields
	lastReqIdx int                       // highest index of a non-hidden required field, or -1
	pres       atomic.Pointer[presTable] // field presence by offset (fieldpresence.go)
	fast       atomic.Pointer[fastTable] // fast field access by offset (structfast.go)
	trieMu     sync.Mutex
	trieRoot   Keys
	trieNodes  int
}

func (f *FieldOrder) goFieldIdx(fieldBase, i int) int {
	if i < len(f.GoIdx) {
		return fieldBase + int(f.GoIdx[i])
	}
	return fieldBase + i
}

func fieldIdxHash(s string) uint {
	n := len(s)
	if n == 0 {
		return 0
	}
	h := uint(n)*2654435761 ^ uint(s[0])*31 ^ uint(s[n-1])*131
	if n > 2 {
		h ^= uint(s[1])*17 ^ uint(s[n>>1])*65599
	}
	return h ^ (h >> 16)
}

// lookupIdx resolves a declared field name to its index via an immutable
// pointer-free open-addressing table built once in f.init(), with zero
// allocations on hits or misses.
func (f *FieldOrder) lookupIdx(name string) (int, bool) {
	tp := f.idxTab.Load()
	if tp == nil {
		f.init()
		tp = f.idxTab.Load()
		if tp == nil {
			i, ok := f.index[name]
			return i, ok
		}
	}
	tab := *tp
	mask := uint(len(tab) - 1)
	h := fieldIdxHash(name) & mask
	nl := len(name)
	names := f.Names
	for {
		e := tab[h]
		if e.idx < 0 {
			return 0, false
		}
		if int(e.n) == nl && names[e.off:e.off+uint32(e.n)] == name {
			return int(e.idx), true
		}
		h = (h + 1) & mask
	}
}

const (
	keyTrieMaxDepth = 32
	keyTrieMaxEdges = 32
	keyTrieMaxNodes = 4096
)

// NewFieldOrder builds the field order of a struct type.
func NewFieldOrder(names ...string) *FieldOrder {
	return &FieldOrder{Names: strings.Join(names, "\x00")}
}

func (f *FieldOrder) init() *FieldOrder {
	f.once.Do(func() {
		if f.Names != "" {
			f.names = strings.Split(f.Names, "\x00")
		}
		f.index = make(map[string]int, len(f.names))
		f.lastReqIdx = -1
		for i, n := range f.names {
			f.index[n] = i
			if !strings.HasPrefix(n, "\xfe") && !f.optional(i) {
				f.numReq++
				f.lastReqIdx = i
			}
		}
		f.trieRoot.decl = f
		f.trieRoot.complete = true
		if len(f.names) == 0 {
			f.idxTab.Store(&emptyFieldIdxTab)
		} else if len(f.names) <= 32767 && len(f.Names) <= 0x7fffffff {
			size := 8
			for size < len(f.names)*2 {
				size <<= 1
			}
			tab := make([]fieldIdxEntry, size)
			for i := range tab {
				tab[i].idx = -1
			}
			mask := uint(size - 1)
			off := 0
			fits := true
			for i, n := range f.names {
				if len(n) > 0xffff {
					fits = false
					break
				}
				h := fieldIdxHash(n) & mask
				for tab[h].idx >= 0 {
					h = (h + 1) & mask
				}
				tab[h] = fieldIdxEntry{off: uint32(off), n: uint16(len(n)), idx: int16(i)}
				off += len(n) + 1 // +1 for NUL separator in f.Names
			}
			if fits {
				f.idxTab.Store(&tab)
			}
		}
	})
	return f
}

// Ordered is a generated data struct: XKeys gives its key-order record and its
// type's field order.
type Ordered interface {
	XKeys() (**Keys, *FieldOrder)
}

func (k *Keys) has(name string) bool {
	for _, n := range k.names {
		if n == name {
			return true
		}
	}
	return false
}

func (k *Keys) step(name string) *Keys {
	ep := k.edges.Load()
	if ep == nil {
		return nil
	}
	for _, e := range *ep {
		if e.name == name {
			return e.next
		}
	}
	return nil
}

func (k *Keys) stepIdx(idx int) *Keys {
	ep := k.edges.Load()
	if ep == nil {
		return nil
	}
	for _, e := range *ep {
		if e.idx == idx {
			return e.next
		}
	}
	return nil
}

func isFieldOrder(names []string, decl *FieldOrder) bool {
	decl.init()
	last := -1
	for _, n := range names {
		i, ok := decl.index[n]
		if !ok {
			i = len(decl.names)
		}
		if i < last {
			return false
		}
		last = i
	}
	return true
}

func hasAllRequired(names []string, decl *FieldOrder) bool {
	decl.init()
	if decl.numReq == 0 {
		return true
	}
	reqSeen := 0
	for _, n := range names {
		if i, ok := decl.index[n]; ok && !strings.HasPrefix(n, "\xfe") && !decl.optional(i) {
			reqSeen++
		}
	}
	return reqSeen == decl.numReq
}

// addEdge returns the child Keys of parent with name appended, interning it in
// decl's shared transition trie when within bounds.
func (f *FieldOrder) addEdge(parent *Keys, name string) *Keys {
	if next := parent.step(name); next != nil {
		return next
	}
	if len(parent.names) >= keyTrieMaxDepth {
		names := make([]string, len(parent.names)+1)
		copy(names, parent.names)
		names[len(parent.names)] = name
		return &Keys{names: names, complete: parent.complete}
	}
	f.trieMu.Lock()
	defer f.trieMu.Unlock()
	if next := parent.step(name); next != nil {
		return next
	}
	var oldEdges []keyEdge
	if ep := parent.edges.Load(); ep != nil {
		oldEdges = *ep
	}
	names := make([]string, len(parent.names)+1)
	copy(names, parent.names)
	names[len(parent.names)] = name
	if len(oldEdges) >= keyTrieMaxEdges || f.trieNodes >= keyTrieMaxNodes {
		return &Keys{names: names, complete: parent.complete}
	}
	child := &Keys{names: names, complete: parent.complete, decl: f, presentMask: parent.presentMask}
	idx := -1
	if di, ok := f.index[name]; ok {
		idx = di
		if di < 256 {
			child.presentMask[di>>6] |= 1 << (uint(di) & 63)
		}
	}
	f.trieNodes++
	newEdges := make([]keyEdge, len(oldEdges)+1)
	copy(newEdges, oldEdges)
	newEdges[len(oldEdges)] = keyEdge{name: name, idx: idx, next: child}
	parent.edges.Store(&newEdges)
	return child
}

// internKeys returns a shared Keys for names (or nil if in field order).
func (f *FieldOrder) internKeys(names []string, complete bool) *Keys {
	if isFieldOrder(names, f) {
		return nil
	}
	return f.internKeysUnordered(names, complete)
}

func (f *FieldOrder) internKeysByIdx(idxs []int16) *Keys {
	if len(idxs) > keyTrieMaxDepth {
		names := make([]string, len(idxs))
		for i, idx := range idxs {
			names[i] = f.names[idx]
		}
		return &Keys{names: names, complete: true}
	}
	cur := &f.trieRoot
	for _, idx := range idxs {
		if cur.decl != f {
			names := make([]string, len(idxs))
			for i, di := range idxs {
				names[i] = f.names[di]
			}
			return &Keys{names: names, complete: true}
		}
		if next := cur.stepIdx(int(idx)); next != nil {
			cur = next
		} else {
			cur = f.addEdge(cur, f.names[idx])
		}
	}
	return cur
}

func (f *FieldOrder) internKeysUnordered(names []string, complete bool) *Keys {
	if !complete || len(names) > keyTrieMaxDepth {
		return &Keys{names: append([]string(nil), names...), complete: complete}
	}
	cur := &f.trieRoot
	for _, n := range names {
		if cur.decl != f {
			// Fell out of trie due to bounds: finish with unshared copy.
			return &Keys{names: append([]string(nil), names...), complete: true}
		}
		if next := cur.step(n); next != nil {
			cur = next
		} else {
			cur = f.addEdge(cur, n)
		}
	}
	return cur
}

// normalKeys is names as a Keys, or nil when they are in field order (the
// undeclared ones last), which needs no record.
func normalKeys(names []string, decl *FieldOrder) *Keys {
	if isFieldOrder(names, decl) {
		return nil
	}
	return &Keys{names: append([]string(nil), names...)}
}

func presentKeys(s Value) []string {
	if ins, ok := s.(Inspectable); ok {
		_, names, _ := ins.InspectFields()
		return names
	}
	if ord, ok := s.(Ordered); ok {
		return presentNamesInto(ord, nil)
	}
	return nil
}

func restHasDefined(rest *Object) bool {
	if rest == nil || len(rest.keys) == 0 {
		return false
	}
	for _, k := range rest.keys {
		if rest.Get(k) != Undefined {
			return true
		}
	}
	return false
}

// KeyTouchHi is KeyTouchAt with a direct pointer to the struct's X_keys, X_hi
// high-water mark, and X_rest. When no keys are out of order, no undeclared
// properties exist, idx is after the last required field, and idx > *hi,
// field idx is guaranteed to be a new in-order property with zero scanning.
//
//go:noinline
func KeyTouchHi(keys **Keys, hi *uint16, rest *Object, s Ordered, idx, lastReq int) {
	if *keys == nil && rest == nil && idx > lastReq && int(*hi) < idx {
		*hi = uint16(idx)
		return
	}
	KeyTouchAt(s, idx)
}

// KeyTouchAt is KeyTouch when the caller knows the declared field index in
// s's FieldOrder, avoiding string map lookup on every assignment.
//
//go:noinline
func KeyTouchAt(s Ordered, idx int) {
	keys, decl := s.XKeys()
	if k := *keys; k != nil {
		if k.fresh {
			if idx >= 0 && idx < 256 {
				word := idx >> 6
				bit := uint64(1) << (uint(idx) & 63)
				if (k.presentMask[word] & bit) != 0 {
					return
				}
				k.presentMask[word] |= bit
			} else {
				k.syncFreshNames(decl)
				if decl.names == nil {
					decl.init()
				}
				if k.has(decl.names[idx]) {
					return
				}
			}
			if idx < k.lastIdx {
				k.inOrder = false
			} else {
				k.lastIdx = idx
			}
			if len(k.names) == 0 && idx < 32768 {
				k.freshIdxs = append(k.freshIdxs, int16(idx))
				return
			}
			k.syncFreshNames(decl)
			if decl.names == nil {
				decl.init()
			}
			k.names = append(k.names, decl.names[idx])
			return
		}
		if k.decl == decl {
			if idx >= 0 && idx < 256 {
				if (k.presentMask[idx>>6] & (1 << (uint(idx) & 63))) != 0 {
					return
				}
			} else if k.has(decl.names[idx]) {
				return
			}
			if k.complete {
				if next := k.stepIdx(idx); next != nil {
					*keys = next
					return
				}
				*keys = decl.addEdge(k, decl.names[idx])
				return
			}
		}
		decl.init()
		keyTouchWithKeys(keys, decl, s, k, decl.names[idx])
		return
	}
	keyTouchNilAt(keys, decl, s, idx)
}

// KeyTouch is called before property name of s is assigned: a property the
// object does not have yet goes after all those it has.
//
//go:noinline
func KeyTouch(s Ordered, name string) {
	keys, decl := s.XKeys()
	if k := *keys; k != nil {
		keyTouchWithKeys(keys, decl, s, k, name)
		return
	}
	idx, declared := decl.lookupIdx(name)
	if !declared {
		// Undeclared properties live in X_rest after all declared fields.
		return
	}
	keyTouchNilAt(keys, decl, s, idx)
}

func keyTouchWithKeys(keys **Keys, decl *FieldOrder, s Ordered, k *Keys, name string) {
	if k.fresh {
		k.syncFreshNames(decl)
		if k.has(name) {
			return
		}
		idx, ok := decl.lookupIdx(name)
		if ok {
			if idx < 256 {
				k.presentMask[idx>>6] |= 1 << (uint(idx) & 63)
			}
		} else {
			idx = len(decl.names)
		}
		if idx < k.lastIdx {
			k.inOrder = false
		} else {
			k.lastIdx = idx
		}
		k.names = append(k.names, name)
		return
	}
	if k.has(name) {
		return
	}
	if k.complete {
		if k.decl == decl {
			if next := k.step(name); next != nil {
				*keys = next
				return
			}
			*keys = decl.addEdge(k, name)
			return
		}
		var buf [64]string
		names := append(append(buf[:0], k.names...), name)
		*keys = decl.internKeys(names, true)
		return
	}
	var buf [64]string
	present := presentNamesInto(s, buf[:0])
	for _, p := range present {
		if p == name {
			return
		}
	}
	*keys = decl.internKeys(append(present, name), true)
}

func keyTouchNilAt(keys **Keys, decl *FieldOrder, s Ordered, idx int) {
	pt, base := decl.fastPres(s)
	if pt == nil {
		pt, base = initPres(decl, s)
	}
	if pt != nil {
		limit := pt.scanLimit(base, decl)
		if idx < limit && pt.present(base, s, decl, idx) {
			runtime.KeepAlive(s)
			return
		}
		firstAfter := -1
		if idx < decl.lastReqIdx {
			// A required declared field exists after idx, so this assignment
			// is guaranteed to break field order; skip scanning for firstAfter.
			firstAfter = idx + 1
		} else if idx+1 < limit {
			firstAfter = pt.firstPresentAfterLimit(base, s, decl, idx+1, limit)
		}
		rest := pt.rest(base)
		if firstAfter < 0 && !restHasDefined(rest) {
			pt.bumpHi(base, idx)
			runtime.KeepAlive(s)
			return
		}
		pt.bumpHi(base, idx)
		keyTouchNilBuild(keys, decl, s, pt, base, rest, idx, firstAfter, limit)
		return
	}
	keyTouchNilFallback(keys, decl, s, idx)
}

//go:noinline
func initPres(decl *FieldOrder, s Ordered) (*presTable, unsafe.Pointer) {
	decl.init()
	if _, isIns := s.(Inspectable); !isIns {
		rv := reflect.ValueOf(s)
		if rv.IsValid() && rv.Kind() == reflect.Pointer && !rv.IsNil() {
			tab := (*ifaceHeader)(unsafe.Pointer(&s)).tab
			return presenceTable(decl, rv.Elem().Type(), tab), rv.UnsafePointer()
		}
	}
	return nil, nil
}

//go:noinline
func keyTouchNilBuild(keys **Keys, decl *FieldOrder, s Ordered, pt *presTable, base unsafe.Pointer, rest *Object, idx, firstAfter, limit int) {
	n := len(decl.names)
	if limit > n {
		limit = n
	}
	loEnd := idx
	if loEnd > limit {
		loEnd = limit
	}
	if rest == nil && n <= 32768 {
		var idxBuf [64]int16
		idxs := pt.appendPresentIdxs(idxBuf[:0], base, s, decl, 0, loEnd)
		if firstAfter >= 0 && firstAfter < limit {
			idxs = pt.appendPresentIdxs(idxs, base, s, decl, firstAfter, limit)
		}
		runtime.KeepAlive(s)
		idxs = append(idxs, int16(idx))
		*keys = decl.internKeysByIdx(idxs)
		return
	}
	var buf [64]string
	ks := pt.appendPresent(buf[:0], base, s, decl, 0, loEnd)
	if firstAfter >= 0 && firstAfter < limit {
		ks = pt.appendPresent(ks, base, s, decl, firstAfter, limit)
	}
	runtime.KeepAlive(s)
	if rest != nil {
		for _, rk := range rest.keys {
			if rest.Get(rk) != Undefined {
				ks = append(ks, rk)
			}
		}
	}
	*keys = decl.internKeysUnordered(append(ks, decl.names[idx]), true)
}

//go:noinline
func keyTouchNilFallback(keys **Keys, decl *FieldOrder, s Ordered, idx int) {
	name := decl.names[idx]
	var buf [64]string
	present := presentNamesInto(s, buf[:0])
	for _, p := range present {
		if p == name {
			return
		}
	}
	*keys = decl.internKeys(append(present, name), true)
}

// presentNamesInto appends the own property names of s in order to dst.
func presentNamesInto(s Ordered, dst []string) []string {
	keys, decl := s.XKeys()
	decl.init()
	if k := *keys; k != nil && k.fresh {
		k.syncFreshNames(decl)
	}
	pt, base := decl.fastPres(s)
	if pt != nil {
		limit := len(decl.names)
		if *keys == nil {
			limit = pt.scanLimit(base, decl)
		}
		ks := pt.appendPresent(dst, base, s, decl, 0, limit)
		rest := pt.rest(base)
		runtime.KeepAlive(s)
		if rest != nil {
			for _, k := range rest.keys {
				if rest.Get(k) != Undefined {
					ks = append(ks, k)
				}
			}
		}
		if *keys == nil || len(ks) < 2 {
			return ks
		}
		return orderNames(*keys, ks)
	}
	if ins, ok := s.(Inspectable); ok {
		_, names, _ := ins.InspectFields()
		return append(dst, names...)
	}
	rv := reflect.ValueOf(s)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		return dst
	}
	sv := rv.Elem()
	n := len(decl.names)
	ks := dst
	tab := (*ifaceHeader)(unsafe.Pointer(&s)).tab
	pt = presenceTable(decl, sv.Type(), tab)
	base = rv.UnsafePointer()
	var rest *Object
	if pt != nil {
		for i := range n {
			if pt.present(base, s, decl, i) {
				ks = append(ks, decl.names[i])
			}
		}
		rest = pt.rest(base)
	} else {
		for i := range n {
			if fieldPresent(sv, decl, i) {
				ks = append(ks, decl.names[i])
			}
		}
		if _, restIdx := structLayout(sv.Type(), n); restIdx >= 0 {
			rest, _ = sv.Field(restIdx).Interface().(*Object)
		}
	}
	runtime.KeepAlive(s)
	if rest != nil {
		for _, k := range rest.keys {
			if rest.Get(k) != Undefined {
				ks = append(ks, k)
			}
		}
	}
	if *keys == nil || len(ks) < 2 {
		return ks
	}
	return orderNames(*keys, ks)
}

// orderNames is OrderKeys over names only.
func orderNames(keys *Keys, ks []string) []string {
	if len(ks) > 64 {
		return orderNamesMap(keys, ks)
	}
	out := make([]string, 0, len(ks))
	var used [64]bool
	for _, n := range keys.names {
		for i, k := range ks {
			if !used[i] && k == n {
				used[i] = true
				out = append(out, k)
				break
			}
		}
	}
	for i, k := range ks {
		if !used[i] {
			out = append(out, k)
		}
	}
	return out
}

func orderNamesMap(keys *Keys, ks []string) []string {
	pos := make(map[string]int, len(ks))
	for i, k := range ks {
		pos[k] = i
	}
	out := make([]string, 0, len(ks))
	used := make([]bool, len(ks))
	for _, n := range keys.names {
		if i, ok := pos[n]; ok && !used[i] {
			used[i] = true
			out = append(out, ks[i])
		}
	}
	for i, k := range ks {
		if !used[i] {
			out = append(out, k)
		}
	}
	return out
}

// fieldPresent reports whether declared field i of struct sv is an own
// property, as structInspect decides it.
func fieldPresent(sv reflect.Value, decl *FieldOrder, i int) bool {
	name := decl.names[i]
	if strings.HasPrefix(name, "\xfe") {
		return false
	}
	if !decl.optional(i) {
		return true
	}
	fieldBase, _ := structLayout(sv.Type(), len(decl.names))
	fv := fieldVal(sv, decl.goFieldIdx(fieldBase, i))
	if fv.Kind() == reflect.Struct && fv.Type().PkgPath() == "scriptgo/rt" && strings.HasPrefix(fv.Type().Name(), "Opt[") {
		return fv.Field(1).Bool()
	}
	switch fv.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return !fv.IsNil()
	case reflect.Interface:
		if fv.Type() == valueType {
			if decl.Opts[i] == '2' {
				return !fv.IsNil()
			}
			return !IsUndefined(fv.Interface())
		}
		return !fv.IsNil()
	}
	return true
}

// optional reports whether declared field i is optional.
func (f *FieldOrder) optional(i int) bool {
	return i < len(f.Opts) && (f.Opts[i] == '1' || f.Opts[i] == '2')
}

// KeyDelete is called when property name is deleted: added again, it goes
// last.
//
//go:noinline
func KeyDelete(s Ordered, name string) {
	keys, decl := s.XKeys()
	k := *keys
	if k == nil {
		return
	}
	if k.fresh {
		k.syncFreshNames(decl)
	}
	if !k.has(name) {
		return
	}
	if k.fresh {
		// Mutate in place while under construction so fresh stays true and
		// the pooled Keys stays owned by s until KeyDone.
		decl.init()
		if idx, ok := decl.index[name]; ok && idx < 256 {
			k.presentMask[idx>>6] &^= 1 << (uint(idx) & 63)
		}
		out := k.names[:0]
		for _, n := range k.names {
			if n != name {
				out = append(out, n)
			}
		}
		clear(k.names[len(out):])
		k.names = out
		return
	}
	var buf [64]string
	names := buf[:0]
	for _, n := range k.names {
		if n != name {
			names = append(names, n)
		}
	}
	*keys = decl.internKeys(names, k.complete)
}

// keysOf lists the own properties of an object value in order.
func keysOf(src Value) []string {
	switch x := src.(type) {
	case *Object:
		return x.keys
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, _ := x.inspectRecord()
		return ks
	case Inspectable:
		return presentKeys(x)
	case Ordered:
		return presentKeys(x)
	}
	return nil
}

// KeysFrom gives s, converted from the object src, src's property order.
//
//go:noinline
func KeysFrom[T Ordered](s T, src Value) T {
	if o, ok := src.(Ordered); ok {
		if k, _ := o.XKeys(); *k == nil {
			// src is in its type's field order: s is in its own unless
			// the two orders differ.
			if _, sd := s.XKeys(); sameOrder(o, sd) {
				setOrderedHiMax(s, sd)
				return s
			}
		}
	}
	keys, decl := s.XKeys()
	ks := keysOf(src)
	*keys = decl.internKeys(ks, hasAllRequired(ks, decl))
	if *keys == nil {
		setOrderedHiMax(s, decl)
	}
	return s
}

func setOrderedHiMax(s Ordered, decl *FieldOrder) {
	pt, base := decl.fastPres(s)
	if pt == nil {
		pt, base = initPres(decl, s)
	}
	if pt != nil && pt.hasHi {
		*pt.hiPtr(base) = 0xffff
		runtime.KeepAlive(s)
	}
}

var orderCompat sync.Map // [2]*FieldOrder -> bool

// sameOrder reports whether src's field order lists the fields both types
// declare in the order of decl, and its other fields after them.
func sameOrder(src Ordered, decl *FieldOrder) bool {
	_, sd := src.XKeys()
	if sd == decl {
		return true
	}
	key := [2]*FieldOrder{sd, decl}
	if v, ok := orderCompat.Load(key); ok {
		return v.(bool)
	}
	ok := normalKeys(sd.init().names, decl) == nil
	orderCompat.Store(key, ok)
	return ok
}

// KeysSpreadStart lists the properties s has before a spread into it.
//
//go:noinline
func KeysSpreadStart(s Ordered) []string { return presentKeys(s) }

// KeysSpread records the property order after spreading src into s, which
// had the properties before: src's new properties go after them.
//
//go:noinline
func KeysSpread(s Ordered, before []string, src Value) {
	names := append([]string(nil), before...)
	seen := make(map[string]bool, len(before))
	for _, n := range before {
		seen[n] = true
	}
	for _, n := range keysOf(src) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	keys, decl := s.XKeys()
	*keys = decl.internKeys(names, hasAllRequired(names, decl))
}

// LitKeys is the key order of one object literal in the source, declared
// as static data (Names separated by NUL).
type LitKeys struct {
	Names string
	once  sync.Once
	keys  *Keys
}

// WithLit gives s, built by an object literal, the literal's key order.
//
//go:noinline
func WithLit[T Ordered](s T, lit *LitKeys) T {
	keys, decl := s.XKeys()
	lit.once.Do(func() { lit.keys = normalKeys(strings.Split(lit.Names, "\x00"), decl) })
	*keys = lit.keys
	return s
}

// OrderKeys lists InspectFields' keys and values in the order keys gives;
// properties keys does not list keep their place after those it does.
//
//go:noinline
func OrderKeys(keys *Keys, ks []string, vs []Value) ([]string, []Value) {
	if keys == nil || len(ks) < 2 {
		return ks, vs
	}
	pos := make(map[string]int, len(ks))
	for i, k := range ks {
		pos[k] = i
	}
	outK := make([]string, 0, len(ks))
	outV := make([]Value, 0, len(vs))
	used := make([]bool, len(ks))
	for _, n := range keys.names {
		if i, ok := pos[n]; ok && !used[i] {
			used[i] = true
			outK = append(outK, ks[i])
			outV = append(outV, vs[i])
		}
	}
	for i := range ks {
		if !used[i] {
			outK = append(outK, ks[i])
			outV = append(outV, vs[i])
		}
	}
	return outK, outV
}

// FinishFields completes InspectFields: the undeclared properties after the
// declared ones, then the object's own order.
//
//go:noinline
func FinishFields(rest *Object, keys *Keys, ks []string, vs []Value) (string, []string, []Value) {
	ks, vs = AppendRest(rest, ks, vs)
	ks, vs = OrderKeys(keys, ks, vs)
	return "", ks, vs
}

// KeyList collects the key order of an object literal with spreads while
// it is built: its fields are set one by one, so the order cannot be read
// back from them (a required field reads as present before it is set).
type KeyList struct {
	names []string
	seen  map[string]bool
}

// Add records a property the literal sets.
func (l *KeyList) Add(name string) {
	if l.seen == nil {
		l.seen = map[string]bool{}
	}
	if !l.seen[name] {
		l.seen[name] = true
		l.names = append(l.names, name)
	}
}

// AddFrom records the properties a spread of src sets.
//
//go:noinline
func (l *KeyList) AddFrom(src Value) {
	for _, n := range keysOf(src) {
		l.Add(n)
	}
}

// Apply gives s the collected order.
//
//go:noinline
func (l *KeyList) Apply(s Ordered) {
	keys, decl := s.XKeys()
	*keys = decl.internKeys(l.names, hasAllRequired(l.names, decl))
	if *keys == nil {
		setOrderedHiMax(s, decl)
	}
}

// InspectOf lists the own properties of any object value (InspectFields of
// a wrapper around one).
func InspectOf(v Value) (string, []string, []Value) {
	if x, ok := v.(Inspectable); ok {
		return x.InspectFields()
	}
	if x, ok := v.(Ordered); ok {
		return structInspect(x)
	}
	ks := ObjectKeysAny(v)
	vs := make([]Value, len(ks))
	for i, k := range ks {
		vs[i] = GetProp(v, k)
	}
	return "", ks, vs
}

var freshKeyCache atomic.Pointer[Keys]

var freshKeyPool = sync.Pool{
	New: func() any { return &Keys{names: make([]string, 0, 8), freshIdxs: make([]int16, 0, 16)} },
}

// KeyFresh marks s, just allocated by new for a constructor function, as
// having no properties yet: KeyTouch lists them in the order the
// constructor assigns them, until KeyDone.
func KeyFresh(s Ordered) {
	keys, _ := s.XKeys()
	k := freshKeyCache.Swap(nil)
	if k == nil {
		k = freshKeyPool.Get().(*Keys)
	}
	k.fresh = true
	k.inOrder = true
	k.lastIdx = -1
	*keys = k
}

// KeyDone ends the construction KeyFresh began.
func KeyDone(s Ordered) {
	keys, decl := s.XKeys()
	if k := *keys; k != nil && k.fresh {
		if k.inOrder {
			*keys = nil
			if k.lastIdx > 0 {
				pt, base := decl.fastPres(s)
				if pt == nil {
					pt, base = initPres(decl, s)
				}
				if pt != nil {
					pt.bumpHi(base, k.lastIdx)
					runtime.KeepAlive(s)
				}
			}
		} else {
			k.syncFreshNames(decl)
			*keys = decl.internKeys(k.names, hasAllRequired(k.names, decl))
			if *keys == nil {
				setOrderedHiMax(s, decl)
			}
		}
		if len(k.names) > 0 {
			clear(k.names)
			k.names = k.names[:0]
		}
		k.freshIdxs = k.freshIdxs[:0]
		k.presentMask = [4]uint64{}
		k.fresh = false
		if !freshKeyCache.CompareAndSwap(nil, k) {
			freshKeyPool.Put(k)
		}
	}
}
