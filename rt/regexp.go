package rt

import (
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/dlclark/regexp2"
)

// RegExp is a JavaScript regular expression, run by regexp2 in its
// ECMAScript mode. regexp2 counts positions in runes; JavaScript counts
// UTF-16 code units, so positions are converted at the boundary.
type RegExp struct {
	Source         string
	Flags          string
	LastIndex      float64
	global         bool
	sticky         bool
	anchoredPrefix string
	re             *regexp2.Regexp
	order          []groupRef
}

// groupRef names a capture group of regexp2 in JavaScript's numbering:
// JavaScript numbers every group by its opening parenthesis, while regexp2,
// like .NET, numbers the unnamed groups first and the named ones after.
type groupRef struct {
	name string // the group's name, or "" for an unnamed group
	num  int    // regexp2's number of an unnamed group
}

type compiledRegExp struct {
	re             *regexp2.Regexp
	order          []groupRef
	anchoredPrefix string
}

// anchoredLiteralPrefix returns a required ASCII literal prefix at index 0
// when the pattern is anchored with ^ (without i/m flags or top-level |),
// allowing fast rejection of non-matching strings without converting to []rune.
func anchoredLiteralPrefix(pattern, flags string) string {
	if len(pattern) < 2 || pattern[0] != '^' {
		return ""
	}
	if strings.ContainsAny(flags, "im") {
		return ""
	}
	// Reject if there is any top-level alternation '|'.
	depth, inClass := 0, false
	for i := 1; i < len(pattern); i++ {
		c := pattern[i]
		switch {
		case c == '\\':
			i++
		case inClass:
			if c == ']' {
				inClass = false
			}
		case c == '[':
			inClass = true
		case c == '(':
			depth++
		case c == ')':
			if depth > 0 {
				depth--
			}
		case c == '|' && depth == 0:
			return ""
		}
	}
	end := 1
	for end < len(pattern) {
		c := pattern[end]
		if c >= 0x80 || strings.IndexByte(".^$*+?()[]{}|\\", c) >= 0 {
			break
		}
		end++
	}
	if end > 1 && end < len(pattern) {
		if q := pattern[end]; q == '*' || q == '?' || q == '{' {
			end--
		}
	}
	if end <= 1 {
		return ""
	}
	return pattern[1:end]
}

// captureOrder lists the capture groups of a pattern in JavaScript's order.
func captureOrder(pattern string) []groupRef {
	var out []groupRef
	unnamed, inClass := 0, false
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '\\':
			i++
		case inClass:
			inClass = c != ']'
		case c == '[':
			inClass = true
		case c == '(':
			rest := pattern[i+1:]
			switch {
			case strings.HasPrefix(rest, "?<") && !strings.HasPrefix(rest, "?<=") && !strings.HasPrefix(rest, "?<!"):
				if end := strings.IndexByte(rest, '>'); end > 2 {
					out = append(out, groupRef{name: rest[2:end]})
				}
			case strings.HasPrefix(rest, "?"):
			default:
				unnamed++
				out = append(out, groupRef{num: unnamed})
			}
		}
	}
	return out
}

// groups returns the match and its groups in JavaScript's numbering; a nil
// entry is a group that did not take part.
func (r *RegExp) groups(m *regexp2.Match) []*regexp2.Group {
	out := []*regexp2.Group{&m.Groups()[0]}
	for _, g := range r.order {
		var grp *regexp2.Group
		if g.name != "" {
			grp = m.GroupByName(g.name)
		} else {
			grp = m.GroupByNumber(g.num)
		}
		if grp != nil && len(grp.Captures) == 0 {
			grp = nil
		}
		out = append(out, grp)
	}
	return out
}

var compiled sync.Map // pattern + "/" + flags -> *regexp2.Regexp

// NewRegExp is a regular expression literal or new RegExp(pattern, flags).
// Every evaluation makes a new object, as in JavaScript, but a pattern is
// compiled once.
func NewRegExp(pattern string, flags ...string) *RegExp {
	f := ""
	if len(flags) > 0 {
		f = flags[0]
	}
	key := pattern + "/" + f
	re, ok := compiled.Load(key)
	if !ok {
		opts := regexp2.RegexOptions(regexp2.ECMAScript)
		for _, c := range f {
			switch c {
			case 'i':
				opts |= regexp2.IgnoreCase
			case 'm':
				opts |= regexp2.Multiline
			case 's':
				opts |= regexp2.Singleline
			case 'u', 'v':
				// ECMAScript mode rejects Unicode; regexp2 reads \u{...} and
				// code points with its Unicode option instead.
				opts = opts&^regexp2.ECMAScript | regexp2.Unicode
			}
		}
		if msg := jsRegExpSyntaxError(pattern, strings.ContainsAny(f, "uv"), strings.ContainsRune(f, 'v')); msg != "" {
			Throw(&Error{Name: "SyntaxError", Message: "Invalid regular expression: /" + pattern + "/" + f + ": " + msg})
		}
		translated := translateJSRegExp(pattern, f)
		c, err := regexp2.Compile(translated, opts)
		if err != nil {
			Throw(&Error{Name: "SyntaxError", Message: "Invalid regular expression: /" + pattern + "/" + f + ": " + v8RegExpMessage(err)})
		}
		re, _ = compiled.LoadOrStore(key, &compiledRegExp{
			re:             c,
			order:          captureOrder(pattern),
			anchoredPrefix: anchoredLiteralPrefix(pattern, f),
		})
	}
	c := re.(*compiledRegExp)
	return &RegExp{
		Source:         pattern,
		Flags:          f,
		global:         strings.ContainsRune(f, 'g'),
		sticky:         strings.ContainsRune(f, 'y'),
		anchoredPrefix: c.anchoredPrefix,
		re:             c.re,
		order:          c.order,
	}
}

// JSString is RegExp.prototype.toString.
func (r *RegExp) JSString() string { return "/" + r.Source + "/" + r.Flags }

var runeBufPool = sync.Pool{
	New: func() any {
		b := make([]rune, 0, 256)
		return &b
	},
}

// positions converts between rune and UTF-16 offsets of one string.
// When u16 is nil, every rune is BMP (1 UTF-16 unit) so rune index == UTF-16 offset.
type positions struct {
	runes  []rune
	u16    []int // nil when all runes are BMP; otherwise u16[i] is UTF-16 offset of rune i
	pooled *[]rune
	ascii  bool
}

func newPositions(s string) positions {
	bp := runeBufPool.Get().(*[]rune)
	rs := (*bp)[:0]
	ascii := isASCII(s)
	hasAstral := false
	if ascii {
		if cap(rs) < len(s) {
			rs = make([]rune, len(s))
		} else {
			rs = rs[:len(s)]
		}
		for i := 0; i < len(s); i++ {
			rs[i] = rune(s[i])
		}
	} else {
		for _, r := range s {
			if r >= 0x10000 {
				hasAstral = true
			}
			rs = append(rs, r)
		}
	}
	*bp = rs
	p := positions{runes: rs, pooled: bp, ascii: ascii}
	if hasAstral {
		u16 := make([]int, len(rs)+1)
		for i, r := range rs {
			u16[i+1] = u16[i] + utf16.RuneLen(r)
		}
		p.u16 = u16
	}
	return p
}

func (p *positions) slice(s string, lo, hi int) string {
	if p.ascii {
		return s[lo:hi]
	}
	return string(p.runes[lo:hi])
}

func (p *positions) release() {
	if p.pooled != nil {
		if cap(*p.pooled) <= 256*1024 {
			*p.pooled = (*p.pooled)[:0]
			runeBufPool.Put(p.pooled)
		}
		p.pooled = nil
	}
}

func (p *positions) u16At(i int) int {
	if p.u16 == nil {
		return i
	}
	return p.u16[i]
}

func (p *positions) toRune(u int) int {
	if p.u16 == nil {
		if u < 0 {
			return 0
		}
		if u > len(p.runes) {
			return len(p.runes)
		}
		return u
	}
	for i, x := range p.u16 {
		if x >= u {
			return i
		}
	}
	return len(p.runes)
}

// match runs the expression from lastIndex as exec does, updating it for
// global and sticky expressions.
func (r *RegExp) match(s string, p *positions) *regexp2.Match {
	start := 0
	if r.global || r.sticky {
		if r.LastIndex > float64(p.u16At(len(p.runes))) {
			r.LastIndex = 0
			return nil
		}
		start = p.toRune(int(r.LastIndex))
	}
	m, err := r.re.FindRunesMatchStartingAt(p.runes, start)
	if err != nil || m == nil || (r.sticky && m.Index != start) {
		if r.global || r.sticky {
			r.LastIndex = 0
		}
		return nil
	}
	if r.global || r.sticky {
		r.LastIndex = float64(p.u16At(m.Index + m.Length))
	}
	return m
}

// Test is RegExp.prototype.test.
func (r *RegExp) Test(s string) bool {
	if r.anchoredPrefix != "" && (!strings.HasPrefix(s, r.anchoredPrefix) || ((r.global || r.sticky) && r.LastIndex > 0)) {
		if r.global || r.sticky {
			r.LastIndex = 0
		}
		return false
	}
	p := newPositions(s)
	ok := r.match(s, &p) != nil
	p.release()
	return ok
}

// MatchArray is the array exec and match return: the match and its groups,
// with the index, input and named groups as properties.
type MatchArray struct {
	Items  []Value
	Index  float64
	Input  string
	Groups Value
}

func (m *MatchArray) inspectValues() []Value { return m.Items }
func (m *MatchArray) arrayLen() int          { return len(m.Items) }
func (m *MatchArray) arrayAt(i int) Value    { return m.Items[i] }

func (r *RegExp) matchArray(m *regexp2.Match, s string, p *positions) *MatchArray {
	out := &MatchArray{Index: float64(p.u16At(m.Index)), Input: s, Groups: Undefined}
	var named *Object
	for i, g := range r.groups(m) {
		var v Value = Undefined
		if g != nil {
			v = g.String()
		}
		out.Items = append(out.Items, v)
		if i > 0 && r.order[i-1].name != "" {
			if named == nil {
				named = NewObject()
			}
			named.Put(r.order[i-1].name, v)
		}
	}
	if named != nil {
		out.Groups = named
	}
	return out
}

// Exec is RegExp.prototype.exec: a MatchArray, or null.
func (r *RegExp) Exec(s string) Value {
	if r.anchoredPrefix != "" && (!strings.HasPrefix(s, r.anchoredPrefix) || ((r.global || r.sticky) && r.LastIndex > 0)) {
		if r.global || r.sticky {
			r.LastIndex = 0
		}
		return Null
	}
	p := newPositions(s)
	m := r.match(s, &p)
	if m == nil {
		p.release()
		return Null
	}
	res := r.matchArray(m, s, &p)
	p.release()
	return res
}

// StrMatch is String.prototype.match with a RegExp.
func StrMatch(s string, r *RegExp) Value {
	if !r.global {
		return r.Exec(s)
	}
	if r.anchoredPrefix != "" && !strings.HasPrefix(s, r.anchoredPrefix) {
		r.LastIndex = 0
		return Null
	}
	p := newPositions(s)
	var all []Value
	m, _ := r.re.FindRunesMatchStartingAt(p.runes, 0)
	for m != nil {
		all = append(all, m.String())
		m, _ = r.re.FindNextMatch(m)
	}
	p.release()
	r.LastIndex = 0
	if len(all) == 0 {
		return Null
	}
	return &Array[Value]{Items: all}
}

// StrMatchAll is String.prototype.matchAll with a global RegExp.
func StrMatchAll(s string, r *RegExp) *Array[Value] {
	if !r.global {
		Throw(NewTypeError("String.prototype.matchAll called with a non-global RegExp argument"))
	}
	p := newPositions(s)
	var all []Value
	start := p.toRune(int(r.LastIndex))
	m, _ := r.re.FindRunesMatchStartingAt(p.runes, start)
	for m != nil {
		all = append(all, r.matchArray(m, s, &p))
		if m.Length == 0 {
			next := m.Index + 1
			if next > len(p.runes) {
				break
			}
			m, _ = r.re.FindRunesMatchStartingAt(p.runes, next)
		} else {
			m, _ = r.re.FindNextMatch(m)
		}
	}
	p.release()
	if all == nil {
		all = []Value{}
	}
	return &Array[Value]{Items: all}
}

// StrSearch is String.prototype.search.
func StrSearch(s string, r *RegExp) float64 {
	if r.anchoredPrefix != "" && !strings.HasPrefix(s, r.anchoredPrefix) {
		return -1
	}
	p := newPositions(s)
	m, _ := r.re.FindRunesMatchStartingAt(p.runes, 0)
	if m == nil {
		p.release()
		return -1
	}
	res := float64(p.u16At(m.Index))
	p.release()
	return res
}

// replaceAll visits the matches replace would replace: every match for a
// global expression, else the first.
func (r *RegExp) replace(s string, sub func(m *regexp2.Match, p *positions) string) string {
	if r.anchoredPrefix != "" && !strings.HasPrefix(s, r.anchoredPrefix) {
		if r.global {
			r.LastIndex = 0
		}
		return s
	}
	p := newPositions(s)
	defer p.release()
	m, _ := r.re.FindRunesMatchStartingAt(p.runes, 0)
	if m == nil {
		if r.global {
			r.LastIndex = 0
		}
		return s
	}
	var b strings.Builder
	last := 0
	for m != nil {
		b.WriteString(p.slice(s, last, m.Index))
		b.WriteString(sub(m, &p))
		last = m.Index + m.Length
		if !r.global {
			break
		}
		m, _ = r.re.FindNextMatch(m)
	}
	b.WriteString(p.slice(s, last, len(p.runes)))
	if r.global {
		r.LastIndex = 0
	}
	return b.String()
}

// StrReplaceRe is String.prototype.replace with a RegExp and a replacement
// string, which may use $&, $1 to $99, $<name>, $$, $` and $'.
func StrReplaceRe(s string, r *RegExp, repl string) string {
	return r.replace(s, func(m *regexp2.Match, p *positions) string {
		return expand(repl, r.groups(m), m, p)
	})
}

// StrReplaceReFunc is String.prototype.replace with a RegExp and a function:
// f receives the match and the groups, with undefined for a group that did
// not take part, then the UTF-16 offset of the match and the input.
func StrReplaceReFunc(s string, r *RegExp, f func(groups []Value, offset float64, input string) string) string {
	perUnit := r.matchesOneUnit()
	return r.replace(s, func(m *regexp2.Match, p *positions) string {
		a := r.matchArray(m, s, p)
		if perUnit && len(a.Items) == 1 {
			// Without the u flag JavaScript matches UTF-16 code units: a
			// one-character pattern matches each half of an astral
			// character on its own.
			if u := unitsOf(ToString(a.Items[0])); len(u) == 2 {
				return f([]Value{fromUnits(u[:1])}, a.Index, s) + f([]Value{fromUnits(u[1:])}, a.Index+1, s)
			}
		}
		return f(a.Items, a.Index, s)
	})
}

// matchesOneUnit reports a pattern that matches one character and has no u
// flag (a character class or "."), which JavaScript applies to UTF-16 code
// units.
func (r *RegExp) matchesOneUnit() bool {
	if strings.ContainsAny(r.Flags, "uv") {
		return false
	}
	src := r.Source
	if src == "." {
		return true
	}
	if len(src) < 2 || src[0] != '[' || src[len(src)-1] != ']' {
		return false
	}
	inner := src[1 : len(src)-1]
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case '\\':
			i++
		case '[', ']':
			return false // a nested or escaped-bracket form: not a plain class
		}
	}
	return true
}

func expand(repl string, groups []*regexp2.Group, m *regexp2.Match, p *positions) string {
	if !strings.Contains(repl, "$") {
		return repl
	}
	var b strings.Builder
	for i := 0; i < len(repl); i++ {
		c := repl[i]
		if c != '$' || i+1 >= len(repl) {
			b.WriteByte(c)
			continue
		}
		next := repl[i+1]
		switch {
		case next == '$':
			b.WriteByte('$')
			i++
		case next == '&':
			b.WriteString(m.String())
			i++
		case next == '`':
			b.WriteString(string(p.runes[:m.Index]))
			i++
		case next == '\'':
			b.WriteString(string(p.runes[m.Index+m.Length:]))
			i++
		case next >= '0' && next <= '9':
			n, width := int(next-'0'), 1
			if i+2 < len(repl) && repl[i+2] >= '0' && repl[i+2] <= '9' {
				if two := n*10 + int(repl[i+2]-'0'); two > 0 && two < len(groups) {
					n, width = two, 2
				}
			}
			if n == 0 || n >= len(groups) {
				b.WriteByte(c)
				continue
			}
			if groups[n] != nil {
				b.WriteString(groups[n].String())
			}
			i += width
		case next == '<':
			end := strings.IndexByte(repl[i:], '>')
			if end < 0 {
				b.WriteByte(c)
				continue
			}
			if g := m.GroupByName(repl[i+2 : i+end]); g != nil {
				b.WriteString(g.String())
			}
			i += end
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// StrSplitRe is String.prototype.split with a RegExp separator. Groups of
// the separator are spliced into the result, as in JavaScript.
func StrSplitRe(s string, r *RegExp) *Array[string] {
	if r.anchoredPrefix != "" && !strings.HasPrefix(s, r.anchoredPrefix) {
		return NewArray(s)
	}
	p := newPositions(s)
	defer p.release()
	if len(p.runes) == 0 {
		if m, _ := r.re.FindRunesMatchStartingAt(p.runes, 0); m != nil {
			return NewArray[string]()
		}
		return NewArray(s)
	}
	m, _ := r.re.FindRunesMatchStartingAt(p.runes, 0)
	if m == nil {
		return NewArray(s)
	}
	var out []string
	last := 0
	for m != nil {
		if m.Length == 0 && (m.Index == last || m.Index >= len(p.runes)) {
			if m.Index >= len(p.runes) {
				break
			}
			m, _ = r.re.FindRunesMatchStartingAt(p.runes, m.Index+1)
			if m != nil && m.Length == 0 {
				out = append(out, p.slice(s, last, m.Index))
				last = m.Index
			}
			continue
		}
		out = append(out, p.slice(s, last, m.Index))
		for _, g := range r.groups(m)[1:] {
			if g != nil {
				out = append(out, g.String())
			} else {
				out = append(out, "undefined")
			}
		}
		last = m.Index + m.Length
		m, _ = r.re.FindNextMatch(m)
	}
	out = append(out, p.slice(s, last, len(p.runes)))
	return NewArray(out...)
}

// ReplaceArg is argument i of a replace callback: the match and its groups,
// then the offset, then the input.
func ReplaceArg(groups []Value, offset float64, input string, i int) Value {
	switch {
	case i < len(groups):
		return groups[i]
	case i == len(groups):
		return offset
	case i == len(groups)+1:
		return input
	}
	return Undefined
}

// jsRegExpSyntaxError reports what JavaScript rejects in a pattern that
// regexp2 would accept: groups starting (? other than (?: (?= (?! (?<= (?<!
// (?<name>, and with u or v, escapes of letters or digits with no meaning
// (\a, \q, \01), escaped characters other than syntax characters, and
// lone ] { }.
func jsRegExpSyntaxError(p string, isU, isV bool) string {
	inClass := false
	depth := 0 // nested classes, with v
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c == '\\':
			if i+1 >= len(p) {
				return "\\ at end of pattern"
			}
			n := p[i+1]
			i++
			if !isU {
				continue
			}
			switch {
			case strings.IndexByte("dDwWsSfnrtv", n) >= 0:
			case n == 'b' || n == 'B':
			case n == '0':
				if i+1 < len(p) && p[i+1] >= '0' && p[i+1] <= '9' {
					return "Invalid decimal escape"
				}
			case n >= '1' && n <= '9':
				if inClass {
					return "Invalid class escape"
				}
			case n == 'c':
				if i+1 >= len(p) || !isASCIILetter(p[i+1]) {
					return "Invalid unicode escape"
				}
				i++
			case n == 'x', n == 'u', n == 'p', n == 'P', n == 'k':
				// Skip a braced or bracketed body (\u{...}, \p{...}, \k<...>).
				if i+1 < len(p) && (p[i+1] == '{' || p[i+1] == '<') {
					close := byte('}')
					if p[i+1] == '<' {
						close = '>'
					}
					if j := strings.IndexByte(p[i+1:], close); j > 0 {
						i += j + 1
					}
				}
			case n == '-' && inClass:
			case strings.IndexByte("^$\\.*+?()[]{}|/", n) >= 0:
			default:
				return "Invalid escape"
			}
		case c == '[' && !inClass:
			inClass = true
			if i+1 < len(p) && p[i+1] == '^' {
				i++
			}
			if i+1 < len(p) && p[i+1] == ']' && !isU {
				// [] and [^] are classes; a ] first is not literal.
			}
		case c == '[' && inClass && isV:
			depth++
		case c == ']' && inClass && depth > 0:
			depth--
		case c == ']' && inClass:
			inClass = false
		case inClass:
		case c == '(' && i+1 < len(p) && p[i+1] == '?':
			rest := p[i+2:]
			if !(strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, "=") || strings.HasPrefix(rest, "!") ||
				strings.HasPrefix(rest, "<=") || strings.HasPrefix(rest, "<!") ||
				strings.HasPrefix(rest, "<") && strings.Contains(rest, ">")) {
				return "Invalid group"
			}
		case isU && (c == ']' || c == '}'):
			return "Lone quantifier brackets"
		case isU && c == '{':
			j := i + 1
			for j < len(p) && (p[j] >= '0' && p[j] <= '9' || p[j] == ',') {
				j++
			}
			if j == i+1 || j >= len(p) || p[j] != '}' {
				return "Incomplete quantifier"
			}
			i = j
		}
	}
	return ""
}

func isASCIILetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// v8RegExpMessage is V8's wording of a regexp2 syntax error.
func v8RegExpMessage(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, "error parsing regexp: "); i >= 0 {
		msg = msg[i+len("error parsing regexp: "):]
	}
	if i := strings.Index(msg, " in `"); i >= 0 {
		msg = msg[:i]
	}
	for prefix, v8 := range map[string]string{
		"unterminated [] set":                     "Unterminated character class",
		"missing closing )":                       "Unterminated group",
		"unexpected )":                            "Unmatched ')'",
		"missing argument to repetition operator": "Nothing to repeat",
		"invalid nested repetition operator":      "Nothing to repeat",
		"illegal \\ at end of pattern":            "\\ at end of pattern",
		"reference to undefined group name":       "Invalid named capture referenced",
		"invalid group name":                      "Invalid capture group name",
		"invalid repeat count":                    "numbers out of order in {} quantifier",
		"unrecognized grouping construct":         "Invalid group",
		"unknown unicode category":                "Invalid property name",
		"malformed \\p{X}":                        "Invalid property name",
		"incomplete \\p{X}":                       "Invalid property name",
	} {
		if strings.HasPrefix(msg, prefix) {
			return v8
		}
	}
	if strings.HasSuffix(msg, "range in reverse order") {
		return "Range out of order in character class"
	}
	return msg
}
