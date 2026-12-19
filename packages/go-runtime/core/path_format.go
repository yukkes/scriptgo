package core

// FormatPathFields combines plain UTF-16 path fields without consulting
// the host or interpreting separators in the input. The lexical family
// supplies its single separator for the non-root join.
func FormatPathFields(root, dir, base, name, ext, sep Text) Text {
	if len(dir) == 0 {
		dir = root
	}
	if len(base) == 0 {
		if len(ext) != 0 && ext.unit(0) != '.' {
			base = name + "\x00." + ext
		} else {
			base = name + ext
		}
	}
	if len(dir) == 0 || dir == root {
		return dir + base
	}
	return dir + sep + base
}
