package rt

import (
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// SegmentData is one segment yielded by Intl.Segmenter.prototype.segment().
type SegmentData struct {
	Segment    string
	Index      float64
	Input      string
	IsWordLike Value // bool for word granularity, Undefined otherwise
}

// GetField allows dynamic property reads on SegmentData.
func (s *SegmentData) GetField(name string) (Value, bool) {
	switch name {
	case "segment":
		return s.Segment, true
	case "index":
		return s.Index, true
	case "input":
		return s.Input, true
	case "isWordLike":
		return s.IsWordLike, true
	}
	return nil, false
}

// SetField satisfies Fields.
func (s *SegmentData) SetField(string, Value) bool { return false }

// InspectFields formats SegmentData like Node.
func (s *SegmentData) InspectFields() (string, []string, []Value) {
	if _, ok := s.IsWordLike.(bool); ok {
		return "", []string{"segment", "index", "input", "isWordLike"}, []Value{s.Segment, s.Index, s.Input, s.IsWordLike}
	}
	return "", []string{"segment", "index", "input"}, []Value{s.Segment, s.Index, s.Input}
}

// Segmenter is Intl.Segmenter.
type Segmenter struct {
	Locale      string
	Granularity string // "grapheme", "word", "sentence"
}

// NewSegmenter creates an Intl.Segmenter.
func NewSegmenter(locale string, opts ...Value) *Segmenter {
	gran := "grapheme"
	if len(opts) > 0 && !IsNullish(opts[0]) {
		if g := GetProp(opts[0], "granularity"); !IsNullish(g) {
			gran = ToString(g)
		}
	}
	if locale == "" {
		locale = "en"
	}
	return &Segmenter{Locale: locale, Granularity: gran}
}

// Segments is the iterable object returned by Segmenter.prototype.segment().
type Segments struct {
	Items []*SegmentData
	input string
}

// Containing is Segments.prototype.containing(index).
func (s *Segments) Containing(index float64) *SegmentData {
	idx := int(index)
	if idx < 0 {
		return nil
	}
	for _, seg := range s.Items {
		start := int(seg.Index)
		end := start + int(StrLen(seg.Segment))
		if idx >= start && idx < end {
			return seg
		}
	}
	return nil
}

// Values returns the segments slice for spreading or Array.from.
func (s *Segments) Values() []*SegmentData { return s.Items }

// Segment is Intl.Segmenter.prototype.segment(input).
func (seg *Segmenter) Segment(input string) *Segments {
	switch seg.Granularity {
	case "word":
		return &Segments{Items: segmentWords(input), input: input}
	case "sentence":
		return &Segments{Items: segmentSentences(input), input: input}
	default:
		return &Segments{Items: segmentGraphemes(input), input: input}
	}
}

func isGraphemeExtend(r rune) bool {
	if unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc) {
		return true
	}
	// Variation selectors, emoji modifiers, tag chars, ZWJ handled explicitly.
	if (r >= 0xFE00 && r <= 0xFE0F) || (r >= 0xE0100 && r <= 0xE01EF) {
		return true
	}
	if r >= 0x1F3FB && r <= 0x1F3FF {
		return true
	}
	if r >= 0xE0020 && r <= 0xE007F {
		return true
	}
	if r == 0x200C || r == 0x20E3 {
		return true
	}
	return false
}

func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

func segmentGraphemes(s string) []*SegmentData {
	if s == "" {
		return []*SegmentData{}
	}
	var out []*SegmentData
	u16Pos := 0
	i := 0
	for i < len(s) {
		startByte := i
		startU16 := u16Pos
		r, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		u16Pos += utf16.RuneLen(r)

		// CRLF stays one grapheme cluster.
		if r == '\r' && i < len(s) && s[i] == '\n' {
			i++
			u16Pos++
			out = append(out, &SegmentData{Segment: s[startByte:i], Index: float64(startU16), Input: s, IsWordLike: Undefined})
			continue
		}
		// Regional indicator pair (flags).
		if isRegionalIndicator(r) && i < len(s) {
			next, nsz := utf8.DecodeRuneInString(s[i:])
			if isRegionalIndicator(next) {
				i += nsz
				u16Pos += utf16.RuneLen(next)
			}
		}
		// Consume extending marks, modifiers, and ZWJ sequences.
		for i < len(s) {
			next, nsz := utf8.DecodeRuneInString(s[i:])
			if next == 0x200D { // ZWJ
				i += nsz
				u16Pos += utf16.RuneLen(next)
				if i < len(s) {
					after, asz := utf8.DecodeRuneInString(s[i:])
					i += asz
					u16Pos += utf16.RuneLen(after)
				}
				continue
			}
			if isGraphemeExtend(next) {
				i += nsz
				u16Pos += utf16.RuneLen(next)
				continue
			}
			break
		}
		out = append(out, &SegmentData{Segment: s[startByte:i], Index: float64(startU16), Input: s, IsWordLike: Undefined})
	}
	return out
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || isWordExtend(r)
}

// isWordExtend is UAX #29's Extend and Format (combining marks, joiners):
// they belong to the character before them (WB4).
func isWordExtend(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me) || r == 0x200C || r == 0x200D
}

// skipExtend moves past the Extend and Format characters at s[i:].
func skipExtend(s string, i, u16 int) (int, int) {
	for i < len(s) {
		r, sz := utf8.DecodeRuneInString(s[i:])
		if !isWordExtend(r) {
			break
		}
		i += sz
		u16 += utf16.RuneLen(r)
	}
	return i, u16
}

func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana)
}

func segmentWords(s string) []*SegmentData {
	if s == "" {
		return []*SegmentData{}
	}
	var out []*SegmentData
	u16Pos := 0
	i := 0
	for i < len(s) {
		startByte := i
		startU16 := u16Pos
		r, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		u16Pos += utf16.RuneLen(r)

		if isCJK(r) {
			i, u16Pos = skipExtend(s, i, u16Pos)
			out = append(out, &SegmentData{Segment: s[startByte:i], Index: float64(startU16), Input: s, IsWordLike: true})
			continue
		}
		if isWordRune(r) && !isWordExtend(r) {
			for i < len(s) {
				next, nsz := utf8.DecodeRuneInString(s[i:])
				if isWordRune(next) && !isCJK(next) {
					i += nsz
					u16Pos += utf16.RuneLen(next)
					continue
				}
				if (next == '\'' || next == '’') && i+nsz < len(s) {
					after, _ := utf8.DecodeRuneInString(s[i+nsz:])
					if unicode.IsLetter(after) && !isCJK(after) {
						i += nsz
						u16Pos += utf16.RuneLen(next)
						continue
					}
				}
				break
			}
			out = append(out, &SegmentData{Segment: s[startByte:i], Index: float64(startU16), Input: s, IsWordLike: true})
			continue
		}
		if unicode.IsSpace(r) {
			if r == '\r' && i < len(s) && s[i] == '\n' {
				i++
				u16Pos++
			} else {
				for i < len(s) {
					next, nsz := utf8.DecodeRuneInString(s[i:])
					if next == ' ' || next == '\t' {
						i += nsz
						u16Pos += utf16.RuneLen(next)
						continue
					}
					break
				}
				i, u16Pos = skipExtend(s, i, u16Pos)
			}
			out = append(out, &SegmentData{Segment: s[startByte:i], Index: float64(startU16), Input: s, IsWordLike: false})
			continue
		}
		i, u16Pos = skipExtend(s, i, u16Pos)
		out = append(out, &SegmentData{Segment: s[startByte:i], Index: float64(startU16), Input: s, IsWordLike: false})
	}
	return out
}

func segmentSentences(s string) []*SegmentData {
	if s == "" {
		return []*SegmentData{}
	}
	var out []*SegmentData
	u16Pos := 0
	startByte := 0
	startU16 := 0
	i := 0
	for i < len(s) {
		r, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		u16Pos += utf16.RuneLen(r)
		if r == '.' || r == '!' || r == '?' || r == '。' || r == '！' || r == '？' {
			for i < len(s) {
				next, nsz := utf8.DecodeRuneInString(s[i:])
				if unicode.IsSpace(next) {
					i += nsz
					u16Pos += utf16.RuneLen(next)
					continue
				}
				break
			}
			out = append(out, &SegmentData{Segment: s[startByte:i], Index: float64(startU16), Input: s, IsWordLike: Undefined})
			startByte = i
			startU16 = u16Pos
		}
	}
	if startByte < len(s) {
		out = append(out, &SegmentData{Segment: s[startByte:], Index: float64(startU16), Input: s, IsWordLike: Undefined})
	}
	return out
}
