package core

import "strings"

// Repeat is reached only after the emitter proves the count and UTF-16 output size.
func (s Text) Repeat(count int) Text { return Text(strings.Repeat(string(s), count)) }
