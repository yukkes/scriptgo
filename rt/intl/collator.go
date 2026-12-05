// Package intl is the part of ECMAScript's Intl a program links only when it
// uses it (its collation tables are large): Intl.Collator.
package intl

import (
	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"scriptgo/rt"
)

// NewCollator is new Intl.Collator(locale, options): an object whose compare
// (bound, as in JavaScript) orders strings by the Unicode Collation
// Algorithm for the locale. Options honored: sensitivity ("base", "accent",
// "case", "variant") and numeric.
func NewCollator(locale rt.Value, options rt.Value) rt.Value {
	tag := language.Und
	if s, ok := locale.(string); ok && s != "" {
		if t, err := language.Parse(s); err == nil {
			tag = t
		}
	}
	var opts []collate.Option
	if rt.Truthy(rt.GetProp(options, "numeric")) {
		opts = append(opts, collate.Numeric)
	}
	sensitivity := "variant"
	if s, ok := rt.GetProp(options, "sensitivity").(string); ok {
		sensitivity = s
	}
	switch sensitivity {
	case "base":
		opts = append(opts, collate.IgnoreCase, collate.IgnoreDiacritics)
	case "accent":
		opts = append(opts, collate.IgnoreCase)
	case "case":
		opts = append(opts, collate.IgnoreDiacritics)
	}
	c := collate.New(tag, opts...)
	compare := func(a, b string) float64 { return float64(c.CompareString(a, b)) }
	resolved := rt.NewObject("locale", tag.String(), "usage", "sort", "sensitivity", sensitivity,
		"numeric", rt.Truthy(rt.GetProp(options, "numeric")))
	return rt.NewObject("compare", compare, "resolvedOptions", func() rt.Value { return resolved })
}
