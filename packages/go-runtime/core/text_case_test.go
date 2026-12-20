package core

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestDefaultCaseExamples(t *testing.T) {
	cases := []struct {
		input, upper, lower string
	}{
		{"", "", ""},
		{"a\x00B", "A\x00B", "a\x00b"},
		{"Straße ﬃ ὖ 𐐨", "STRASSE FFI Υ̓͂ 𐐀", "straße ﬃ ὖ 𐐨"},
		{"İ I ẞ 𐐀", "İ I ẞ 𐐀", "i̇ i ß 𐐨"},
		{"AΣ AΣΑ AΣ. AΣ.a Σ A'Σ: B", "AΣ AΣΑ AΣ. AΣ.A Σ A'Σ: B", "aς aσα aς. aσ.a σ a'ς: b"},
		{"AΣǅ AΣͅ AΣͅA AΣʼ AΣʼA", "AΣǄ AΣΙ AΣΙA AΣʼ AΣʼA", "aσǆ aςͅ aσͅa aςʼ aσʼa"},
		{"ΟΣ ΊΣ 1Σ .Σ", "ΟΣ ΊΣ 1Σ .Σ", "ος ίς 1σ .σ"},
		{"𐐀Σ 𐐀Σ𐐨", "𐐀Σ 𐐀Σ𐐀", "𐐨ς 𐐨σ𐐨"},
	}
	for _, row := range cases {
		input := TextFromUTF8([]byte(row.input))
		if u, l := input.ToUpperCase().UTF8(), input.ToLowerCase().UTF8(); u != row.upper || l != row.lower {
			t.Errorf("%q: got (%q, %q), want (%q, %q)", row.input, u, l, row.upper, row.lower)
		}
	}
}

func TestDefaultCaseRetainsUTF16LoneSurrogates(t *testing.T) {
	// D800/DC00 are isolated; D801 DC28 jointly encode an uppercaseable
	// Deseret letter. The lone low surrogate also breaks Final_Sigma context.
	s := Text("\xd8\x00\x00\x61\xdc\x00\xd8\x01\xdc\x28")
	if got, want := s.ToUpperCase(), Text("\xd8\x00\x00\x41\xdc\x00\xd8\x01\xdc\x00"); got != want {
		t.Errorf("upper UTF-16: %x != %x", got, want)
	}
	lower := TextFromUTF8([]byte("AΣ")) + Text("\xdc\x00") + TextFromUTF8([]byte("A"))
	if got, want := lower.ToLowerCase(), TextFromUTF8([]byte("aς"))+Text("\xdc\x00")+TextFromUTF8([]byte("a")); got != want {
		t.Errorf("lower UTF-16: %x != %x", got, want)
	}
}

func TestDefaultCaseScansLongIgnorableRuns(t *testing.T) {
	gap := strings.Repeat("\u0345", 8192)
	s := TextFromUTF8([]byte("AΣ" + gap + "Σ" + gap + "!"))
	if want, got := "aσ"+gap+"ς"+gap+"!", s.ToLowerCase().UTF8(); got != want {
		t.Fatalf("Final_Sigma changed an intervening case-ignorable run; got %d bytes", len(got))
	}
}

func TestDefaultCaseExhaustivePinnedUnicodeRows(t *testing.T) {
	const want = "0a7e9f5be62ec89152cc98d0d7c912c758eb20a2607ca02f80390025d2fec590"
	h := sha256.New()
	for cp := uint32(0); cp <= 0x10ffff; cp++ {
		if cp >= 0xd800 && cp <= 0xdfff {
			continue
		}
		t := TextFromUTF8([]byte(string(rune(cp))))
		for _, row := range [...]struct {
			mode string
			text Text
		}{{"U", t.ToUpperCase()}, {"L", t.ToLowerCase()}} {
			if row.text != t {
				fmt.Fprintf(h, "%s\t%06X", row.mode, cp)
				for i := 0; i < len(row.text); {
					m, next := row.text.codePoint(i)
					fmt.Fprintf(h, "\t%06X", m)
					i = next
				}
				fmt.Fprintln(h)
			}
		}
		if caseMember(lowercaseCasedRanges, cp) {
			fmt.Fprintf(h, "C\t%06X\n", cp)
		}
		if caseMember(lowercaseIgnorableRanges, cp) {
			fmt.Fprintf(h, "I\t%06X\n", cp)
		}
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
		t.Fatalf("decoded Unicode mappings and properties changed: got %s want %s", got, want)
	}
}
