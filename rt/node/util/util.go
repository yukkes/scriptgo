// Package util implements Node.js node:util.
package util

import (
	"regexp"
	"strings"

	"scriptgo/rt"
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func Inspect(v rt.Value) string { return rt.Inspect(v) }

func StripVTControlCharacters(s string) string {
	return ansiRe.ReplaceAllString(s, "")
}

func Format(args ...rt.Value) string {
	if len(args) == 0 {
		return ""
	}
	f, isStr := args[0].(string)
	if !isStr {
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = rt.Inspect(a)
		}
		return strings.Join(parts, " ")
	}
	var b strings.Builder
	ai := 1
	for i := 0; i < len(f); i++ {
		if f[i] == '%' && i+1 < len(f) && ai < len(args) {
			switch f[i+1] {
			case 's':
				b.WriteString(rt.ToString(args[ai]))
				ai++
				i++
				continue
			case 'd', 'i', 'f':
				b.WriteString(rt.NumberToString(rt.ToNumber(args[ai])))
				ai++
				i++
				continue
			case 'j':
				b.WriteString(rt.ToString(rt.JSONStringify(args[ai])))
				ai++
				i++
				continue
			case '%':
				b.WriteByte('%')
				i++
				continue
			}
		}
		b.WriteByte(f[i])
	}
	for ; ai < len(args); ai++ {
		b.WriteByte(' ')
		if s, ok := args[ai].(string); ok {
			b.WriteString(s)
		} else {
			b.WriteString(rt.Inspect(args[ai]))
		}
	}
	return b.String()
}

// TextDecoder re-exports the global TextDecoder.
type TextDecoder = rt.TextDecoder

func NewTextDecoder(encoding ...rt.Value) *rt.TextDecoder {
	enc := "utf-8"
	if len(encoding) > 0 && !rt.IsNullish(encoding[0]) {
		enc = rt.ToString(encoding[0])
	}
	return rt.NewTextDecoder(enc)
}

type TextEncoder = rt.TextEncoder

func NewTextEncoder() *rt.TextEncoder { return rt.NewTextEncoder() }
