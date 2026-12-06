package emit

import "strings"

// Unifying Go type strings: does an instantiated type (*rt.Array[*Node]) match
// a generic one (*rt.Array[T]) for some binding of the type parameters?

// goTypeTokens splits a Go type string into identifiers and punctuation.
func goTypeTokens(t string) []string {
	var out []string
	start := -1
	for i, r := range t {
		if strings.ContainsRune("[](),* ", r) {
			if start >= 0 {
				out = append(out, t[start:i])
				start = -1
			}
			out = append(out, string(r))
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, t[start:])
	}
	return out
}

// skipGoType returns the index past the type starting at toks[i], or -1.
func skipGoType(toks []string, i int) int {
	if i >= len(toks) {
		return -1
	}
	switch toks[i] {
	case "*":
		return skipGoType(toks, i+1)
	case "[":
		if i+1 < len(toks) && toks[i+1] == "]" {
			return skipGoType(toks, i+2)
		}
		return -1
	case "...":
		return skipGoType(toks, i+1)
	case "func":
		j := skipList(toks, i+1, "(", ")")
		if j < 0 {
			return -1
		}
		if j+1 < len(toks) && toks[j] == " " {
			if k := skipGoType(toks, j+1); k >= 0 {
				return k
			}
		}
		return j
	case "map":
		j := skipList(toks, i+1, "[", "]")
		if j < 0 {
			return -1
		}
		return skipGoType(toks, j)
	case "(", ")", "]", ",", " ":
		return -1
	}
	j := i + 1
	if strings.HasPrefix(toks[i], "...") {
		return skipGoType(append([]string{toks[i][3:]}, toks[i+1:]...), 0) + i
	}
	if j < len(toks) && toks[j] == "[" {
		return skipList(toks, j, "[", "]")
	}
	return j
}

// skipList returns the index past a bracketed list of types opening at toks[i].
func skipList(toks []string, i int, open, close string) int {
	if i >= len(toks) || toks[i] != open {
		return -1
	}
	depth := 0
	for j := i; j < len(toks); j++ {
		switch toks[j] {
		case "(", "[":
			depth++
		case ")", "]":
			depth--
			if depth == 0 {
				if toks[j] != close {
					return -1
				}
				return j + 1
			}
		}
	}
	return -1
}

// unifyGoTypes matches inst against generic, binding the type parameters in
// tps (consistently with bind); it reports whether they match.
func unifyGoTypes(generic, inst string, tps map[string]bool, bind map[string]string) bool {
	g, t := goTypeTokens(generic), goTypeTokens(inst)
	i, j := 0, 0
	for i < len(g) {
		if tps[g[i]] && (i+1 >= len(g) || g[i+1] != "[") {
			k := skipGoType(t, j)
			if k < 0 {
				return false
			}
			s := strings.Join(t[j:k], "")
			if prev, ok := bind[g[i]]; ok && prev != s {
				return false
			}
			bind[g[i]] = s
			i, j = i+1, k
			continue
		}
		if g[i] == "rt.Value" && j < len(t) && t[j] != "rt.Value" {
			// An erased slot (rt.Value) takes any Go type.
			k := skipGoType(t, j)
			if k < 0 {
				return false
			}
			i, j = i+1, k
			continue
		}
		if j >= len(t) || g[i] != t[j] {
			return false
		}
		i, j = i+1, j+1
	}
	return j == len(t)
}
