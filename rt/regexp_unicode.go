package rt

import (
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// generalCategoryAliases maps Unicode long/short General_Category names to
// the 1- or 2-letter category codes supported by dlclark/regexp2.
var generalCategoryAliases = map[string]string{
	"Letter": "L", "L": "L",
	"Lowercase_Letter": "Ll", "Ll": "Ll",
	"Uppercase_Letter": "Lu", "Lu": "Lu",
	"Titlecase_Letter": "Lt", "Lt": "Lt",
	"Modifier_Letter": "Lm", "Lm": "Lm",
	"Other_Letter": "Lo", "Lo": "Lo",
	"Mark": "M", "M": "M",
	"Nonspacing_Mark": "Mn", "Mn": "Mn",
	"Spacing_Mark": "Mc", "Mc": "Mc",
	"Enclosing_Mark": "Me", "Me": "Me",
	"Number": "N", "N": "N",
	"Decimal_Number": "Nd", "Nd": "Nd", "digit": "Nd",
	"Letter_Number": "Nl", "Nl": "Nl",
	"Other_Number": "No", "No": "No",
	"Punctuation": "P", "P": "P",
	"Connector_Punctuation": "Pc", "Pc": "Pc",
	"Dash_Punctuation": "Pd", "Pd": "Pd",
	"Open_Punctuation": "Ps", "Ps": "Ps",
	"Close_Punctuation": "Pe", "Pe": "Pe",
	"Initial_Punctuation": "Pi", "Pi": "Pi",
	"Final_Punctuation": "Pf", "Pf": "Pf",
	"Other_Punctuation": "Po", "Po": "Po",
	"Symbol": "S", "S": "S",
	"Math_Symbol": "Sm", "Sm": "Sm",
	"Currency_Symbol": "Sc", "Sc": "Sc",
	"Modifier_Symbol": "Sk", "Sk": "Sk",
	"Other_Symbol": "So", "So": "So",
	"Separator": "Z", "Z": "Z",
	"Space_Separator": "Zs", "Zs": "Zs",
	"Line_Separator": "Zl", "Zl": "Zl",
	"Paragraph_Separator": "Zp", "Zp": "Zp",
	"Other": "C", "C": "C",
	"Control": "Cc", "Cc": "Cc",
	"Format": "Cf", "Cf": "Cf",
	"Surrogate": "Cs", "Cs": "Cs",
	"Private_Use": "Co", "Co": "Co",
	"Unassigned": "Cn", "Cn": "Cn",
}

var scriptAliases = map[string]string{
	"Hani": "Han", "Hira": "Hiragana", "Kana": "Katakana",
	"Hang": "Hangul", "Bopo": "Bopomofo", "Latn": "Latin",
	"Grek": "Greek", "Cyrl": "Cyrillic", "Arab": "Arabic",
	"Hebr": "Hebrew", "Deva": "Devanagari", "Zyyy": "Common",
	"Zinh": "Inherited",
}

var (
	propClassCache sync.Map // propName -> string (inner char class ranges)
	defaultIgnTab  *unicode.RangeTable
	defaultIgnOnce sync.Once
)

func getDefaultIgnorableTable() *unicode.RangeTable {
	defaultIgnOnce.Do(func() {
		// Per Unicode DerivedCoreProperties:
		// Default_Ignorable_Code_Point =
		//   Other_Default_Ignorable_Code_Point + Cf + Variation_Selector
		//   - White_Space - FFF9..FFFB (Interlinear annotation)
		//   - 13430..1343F (Egyptian hieroglyph format controls)
		//   - Prepended_Concatenation_Mark (0600..0605, 06DD, 070F, 0890..0891, 08E2, 110BD, 110CD)
		var r16 []unicode.Range16
		var r32 []unicode.Range32
		isExcluded := func(r rune) bool {
			if unicode.Is(unicode.White_Space, r) {
				return true
			}
			switch {
			case r >= 0xFFF9 && r <= 0xFFFB:
				return true
			case r >= 0x13430 && r <= 0x1343F:
				return true
			case (r >= 0x0600 && r <= 0x0605) || r == 0x06DD || r == 0x070F ||
				(r >= 0x0890 && r <= 0x0891) || r == 0x08E2 || r == 0x110BD || r == 0x110CD:
				return true
			}
			return false
		}
		var start rune = -1
		flush := func(end rune) {
			if start < 0 {
				return
			}
			if end <= 0xFFFF {
				r16 = append(r16, unicode.Range16{Lo: uint16(start), Hi: uint16(end), Stride: 1})
			} else if start <= 0xFFFF {
				r16 = append(r16, unicode.Range16{Lo: uint16(start), Hi: 0xFFFF, Stride: 1})
				r32 = append(r32, unicode.Range32{Lo: 0x10000, Hi: uint32(end), Stride: 1})
			} else {
				r32 = append(r32, unicode.Range32{Lo: uint32(start), Hi: uint32(end), Stride: 1})
			}
			start = -1
		}
		for r := rune(0); r <= unicode.MaxRune; r++ {
			if r >= 0xD800 && r <= 0xDFFF {
				flush(r - 1)
				continue
			}
			inc := (unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) ||
				unicode.Is(unicode.Cf, r) ||
				unicode.Is(unicode.Variation_Selector, r)) && !isExcluded(r)
			if inc {
				if start < 0 {
					start = r
				}
			} else if start >= 0 {
				flush(r - 1)
			}
		}
		flush(unicode.MaxRune)
		defaultIgnTab = &unicode.RangeTable{R16: r16, R32: r32}
	})
	return defaultIgnTab
}

func escapeClassRune(b *strings.Builder, r rune) {
	switch r {
	case '\\', ']', '[', '-', '^':
		b.WriteByte('\\')
		b.WriteRune(r)
	case '\n':
		b.WriteString(`\n`)
	case '\r':
		b.WriteString(`\r`)
	case '\t':
		b.WriteString(`\t`)
	case 0:
		b.WriteString(`\x00`)
	default:
		b.WriteRune(r)
	}
}

func rangeTableToClass(rt *unicode.RangeTable) string {
	var b strings.Builder
	for _, r := range rt.R16 {
		if r.Stride == 1 {
			lo, hi := rune(r.Lo), rune(r.Hi)
			if lo >= 0xD800 && hi <= 0xDFFF {
				continue
			}
			escapeClassRune(&b, lo)
			if hi > lo {
				b.WriteByte('-')
				escapeClassRune(&b, hi)
			}
		} else {
			for c := uint32(r.Lo); c <= uint32(r.Hi); c += uint32(r.Stride) {
				if c >= 0xD800 && c <= 0xDFFF {
					continue
				}
				escapeClassRune(&b, rune(c))
			}
		}
	}
	for _, r := range rt.R32 {
		if r.Stride == 1 {
			escapeClassRune(&b, rune(r.Lo))
			if r.Hi > r.Lo {
				b.WriteByte('-')
				escapeClassRune(&b, rune(r.Hi))
			}
		} else {
			for c := r.Lo; c <= r.Hi; c += r.Stride {
				escapeClassRune(&b, rune(c))
			}
		}
	}
	return b.String()
}

// rgiEmojiPattern approximates ES2024 \p{RGI_Emoji} (UTS #51 emoji sequences:
// flags, keycaps, subdivision tags, skin-tone modifiers, VS16 presentation, and
// ZWJ sequences). Astral code points are embedded as UTF-8 runes because
// dlclark/regexp2 operates on []rune and does not accept \U escapes.
const rgiEmojiAtom = `(?:` +
	"[0-9#*]\uFE0F\u20E3|" +
	"[\U0001F1E6-\U0001F1FF]{2}|" +
	"\U0001F3F4[\U000E0020-\U000E007E]+\U000E007F|" +
	"(?:[\U0001F300-\U0001FAFF\u2600-\u27BF\u231A-\u23FA\u25AA-\u25FE\u2B05-\u2B55\u3030\u303D\u3297\u3299\u00A9\u00AE\u203C\u2049\u2122\u2139\u2194-\u21AA\u2934-\u2935])(?:\uFE0F|[\U0001F3FB-\U0001F3FF])?" +
	`)`

const rgiEmojiPattern = "(?:" + rgiEmojiAtom + "(?:\u200D" + rgiEmojiAtom + ")*)"

func resolveUnicodeProperty(spec string) (catCode string, classRanges string, rawPattern string, ok bool) {
	if spec == "RGI_Emoji" {
		return "", "", rgiEmojiPattern, true
	}
	if strings.HasPrefix(spec, "General_Category=") {
		spec = spec[len("General_Category="):]
	} else if strings.HasPrefix(spec, "gc=") {
		spec = spec[len("gc="):]
	}
	if code, found := generalCategoryAliases[spec]; found {
		return code, "", "", true
	}
	if v, found := propClassCache.Load(spec); found {
		return "", v.(string), "", true
	}
	var tab *unicode.RangeTable
	switch {
	case spec == "Default_Ignorable_Code_Point":
		tab = getDefaultIgnorableTable()
	case spec == "ASCII":
		tab = &unicode.RangeTable{R16: []unicode.Range16{{Lo: 0, Hi: 0x7F, Stride: 1}}}
	case strings.HasPrefix(spec, "Script=") || strings.HasPrefix(spec, "sc=") ||
		strings.HasPrefix(spec, "Script_Extensions=") || strings.HasPrefix(spec, "scx="):
		idx := strings.IndexByte(spec, '=')
		name := spec[idx+1:]
		if alias, found := scriptAliases[name]; found {
			name = alias
		}
		tab = unicode.Scripts[name]
	default:
		tab = unicode.Properties[spec]
		if tab == nil {
			tab = unicode.Scripts[spec]
		}
		if tab == nil {
			tab = unicode.Categories[spec]
		}
	}
	if tab == nil {
		return "", "", "", false
	}
	cls := rangeTableToClass(tab)
	propClassCache.Store(spec, cls)
	return "", cls, "", true
}

func escapePatternRune(b *strings.Builder, r rune) {
	switch r {
	case '\\', '.', '+', '*', '?', '(', ')', '|', '[', ']', '{', '}', '^', '$':
		b.WriteByte('\\')
		b.WriteRune(r)
	case '\n':
		b.WriteString(`\n`)
	case '\r':
		b.WriteString(`\r`)
	case '\t':
		b.WriteString(`\t`)
	case 0:
		b.WriteString(`\x00`)
	default:
		b.WriteRune(r)
	}
}

// translateJSRegExp converts ES2018/ES2024 JS Unicode property escapes
// (\p{...}, \P{...}), code point escapes (\u{...}), and v-flag class
// subtraction ([A--B]) into syntax accepted by dlclark/regexp2.
func translateJSRegExp(pattern, flags string) string {
	isV := strings.ContainsRune(flags, 'v')
	isU := isV || strings.ContainsRune(flags, 'u')
	if !strings.Contains(pattern, "[]") && !strings.Contains(pattern, "[^]") && (isU || !hasMeaninglessLetterEscape(pattern)) &&
		!strings.Contains(pattern, `\p{`) && !strings.Contains(pattern, `\P{`) &&
		(!isU || !strings.Contains(pattern, `\u{`)) &&
		(!isV || !strings.Contains(pattern, "--[")) &&
		(isU || !hasClassEscapeRange(pattern)) &&
		!strings.Contains(pattern, `\s`) && !strings.Contains(pattern, `\S`) &&
		(!isU || !strings.ContainsAny(pattern, "dDwWbB")) {
		return pattern
	}
	var b strings.Builder
	b.Grow(len(pattern))
	classDepth := 0
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		if c == '\\' && i+1 < len(pattern) {
			next := pattern[i+1]
			if isU && next == 'u' && i+2 < len(pattern) && pattern[i+2] == '{' {
				end := strings.IndexByte(pattern[i+3:], '}')
				if end > 0 {
					if cp, err := strconv.ParseUint(pattern[i+3:i+3+end], 16, 32); err == nil && cp <= unicode.MaxRune {
						if classDepth > 0 {
							escapeClassRune(&b, rune(cp))
						} else {
							escapePatternRune(&b, rune(cp))
						}
						i = i + 3 + end
						continue
					}
				}
			}
			if (next == 'p' || next == 'P') && i+2 < len(pattern) && pattern[i+2] == '{' {
				end := strings.IndexByte(pattern[i+3:], '}')
				if end >= 0 {
					spec := pattern[i+3 : i+3+end]
					neg := next == 'P'
					cat, cls, raw, ok := resolveUnicodeProperty(spec)
					if ok {
						switch {
						case raw != "" && !neg:
							b.WriteString(raw)
						case cat != "":
							b.WriteByte('\\')
							b.WriteByte(next)
							b.WriteByte('{')
							b.WriteString(cat)
							b.WriteByte('}')
						case cls != "":
							if classDepth > 0 && !neg {
								b.WriteString(cls)
							} else if neg {
								b.WriteString("[^")
								b.WriteString(cls)
								b.WriteByte(']')
							} else {
								b.WriteByte('[')
								b.WriteString(cls)
								b.WriteByte(']')
							}
						}
						i = i + 3 + end
						continue
					}
				}
			}
			// \s is JavaScript's whitespace (Unicode spaces and the BOM
			// included); with u or v, \d \w \b are ASCII as in JavaScript
			// (regexp2's Unicode mode reads them as Unicode classes).
			if cls, ok := jsClassEscape(next, isU); ok {
				switch {
				case classDepth > 0 && next >= 'a':
					b.WriteString(cls)
				case classDepth > 0:
					// A negated escape inside a class: as a nested class
					// union regexp2 does not have, so keep the escape.
					b.WriteByte(c)
					b.WriteByte(next)
				case next >= 'a':
					b.WriteString("[" + cls + "]")
				default:
					b.WriteString("[^" + cls + "]")
				}
				i++
				continue
			}
			if !isU && isASCIILetter(next) && strings.IndexByte("dDwWsSbBfnrtvcxukpP", next) < 0 {
				// Annex B: an escaped letter with no meaning is the letter.
				b.WriteByte(next)
				i++
				continue
			}
			if isU && classDepth == 0 && (next == 'b' || next == 'B') {
				const w = `[A-Za-z0-9_]`
				if next == 'b' {
					b.WriteString(`(?:(?<=` + w + `)(?!` + w + `)|(?<!` + w + `)(?=` + w + `))`)
				} else {
					b.WriteString(`(?:(?<=` + w + `)(?=` + w + `)|(?<!` + w + `)(?!` + w + `))`)
				}
				i++
				continue
			}
			b.WriteByte(c)
			b.WriteByte(next)
			i++
			continue
		}
		if c == '[' && classDepth == 0 && strings.HasPrefix(pattern[i:], "[]") {
			b.WriteString(`(?!)`) // the empty class matches nothing
			i++
			continue
		}
		if c == '[' && classDepth == 0 && strings.HasPrefix(pattern[i:], "[^]") {
			b.WriteString(`[\s\S]`) // its negation, anything
			i += 2
			continue
		}
		if c == '[' {
			classDepth++
			b.WriteByte(c)
			continue
		}
		if c == ']' && classDepth > 0 {
			classDepth--
			b.WriteByte(c)
			continue
		}
		// Annex B: without u or v, a '-' in a class next to a class escape
		// ([+-\s], [\w-x]) is a literal hyphen, not a range.
		if !isU && classDepth > 0 && c == '-' && classEscapeRangeAt(pattern, i) {
			b.WriteString(`\-`)
			continue
		}
		// ES2024 v-flag character class subtraction: [A--[B]] -> .NET [A-[B]]
		if isV && classDepth > 0 && c == '-' && i+2 < len(pattern) && pattern[i+1] == '-' && pattern[i+2] == '[' {
			b.WriteString("-[")
			classDepth++
			i += 2
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func isClassEscape(c byte) bool {
	switch c {
	case 'd', 'D', 's', 'S', 'w', 'W':
		return true
	}
	return false
}

// classEscapeRangeAt reports whether the '-' at i in a character class has
// a class escape (\d, \s, \w and their negations) on either side.
func classEscapeRangeAt(p string, i int) bool {
	if i+2 < len(p) && p[i+1] == '\\' && isClassEscape(p[i+2]) {
		return true
	}
	if i >= 2 && p[i-2] == '\\' && isClassEscape(p[i-1]) {
		// The backslash must itself be unescaped.
		n := 0
		for j := i - 2; j >= 0 && p[j] == '\\'; j-- {
			n++
		}
		return n%2 == 1
	}
	return false
}

// hasClassEscapeRange reports whether a character class in p has a '-' next
// to a class escape.
func hasClassEscapeRange(p string) bool {
	depth := 0
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == '\\':
			i++
		case c == '[':
			depth++
		case c == ']' && depth > 0:
			depth--
		case c == '-' && depth > 0 && classEscapeRangeAt(p, i):
			return true
		}
	}
	return false
}

// jsWhitespace is JavaScript's \s: WhiteSpace and LineTerminator.
const jsWhitespace = `\t\n\v\f\r \u00A0\u1680\u2000-\u200A\u2028\u2029\u202F\u205F\u3000\uFEFF`

// jsClassEscape is the class contents of \s \S (always) and \d \D \w \W
// (with u or v, where regexp2 would read them as Unicode classes).
func jsClassEscape(c byte, isU bool) (string, bool) {
	switch c {
	case 's', 'S':
		return jsWhitespace, true
	case 'd', 'D':
		return "0-9", isU
	case 'w', 'W':
		return "A-Za-z0-9_", isU
	}
	return "", false
}

// hasMeaninglessLetterEscape reports an escaped letter that is just the
// letter without u (\a, \q).
func hasMeaninglessLetterEscape(p string) bool {
	for i := 0; i+1 < len(p); i++ {
		if p[i] == '\\' {
			if isASCIILetter(p[i+1]) && strings.IndexByte("dDwWsSbBfnrtvcxukpP", p[i+1]) < 0 {
				return true
			}
			i++
		}
	}
	return false
}
