package core

import "strings"

// The emitter calls these methods only after it proves a bounded,
// nonnegative target in JavaScript UTF-16 code units.
func (s Text) PadStart(target int, fill Text) Text { return s.pad(target, fill, true) }
func (s Text) PadEnd(target int, fill Text) Text   { return s.pad(target, fill, false) }

func (s Text) pad(target int, fill Text, atStart bool) Text {
	if target <= len(s)/2 || len(fill) == 0 {
		return s
	}
	bytes := (target - len(s)/2) * 2
	repeat := strings.Repeat(string(fill), bytes/len(fill))
	tail := string(fill[:bytes%len(fill)])
	if atStart {
		return Text(repeat + tail + string(s))
	}
	return Text(string(s) + repeat + tail)
}
