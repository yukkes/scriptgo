package path

// A port of Node's lib/path.js (posix and win32): the same loops over the
// same characters, so every edge case (trailing separators, UNC roots, drive
// letters, ".." above a root) comes out as Node's. Separators are ASCII, so
// working on bytes matches Node's UTF-16 code units wherever they are looked
// at.

import (
	"runtime"
	"strings"

	nodeprocess "scriptgo/rt/node/process"
)

func isPosixSep(c byte) bool { return c == '/' }
func isWinSep(c byte) bool   { return c == '/' || c == '\\' }
func isDeviceRoot(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

// at is path.charCodeAt(i), with 0 (no separator, no dot) past either end.
func at(s string, i int) byte {
	if i < 0 || i >= len(s) {
		return 0
	}
	return s[i]
}

// normalizeString resolves "." and ".." segments of a path without its root.
func normalizeString(path string, allowAboveRoot bool, sep byte, isSep func(byte) bool) string {
	resStr := ""
	lastSegmentLength, lastSlash, dots := 0, -1, 0
	var code byte
	set := func(s string) { resStr = s }
	for i := 0; i <= len(path); i++ {
		if i < len(path) {
			code = path[i]
		} else if isSep(code) {
			break
		} else {
			code = '/'
		}
		if isSep(code) {
			if lastSlash == i-1 || dots == 1 {
				// NOOP
			} else if dots == 2 {
				if len(resStr) < 2 || lastSegmentLength != 2 || resStr[len(resStr)-1] != '.' || resStr[len(resStr)-2] != '.' {
					if len(resStr) > 2 {
						if idx := strings.LastIndexByte(resStr, sep); idx == -1 {
							set("")
							lastSegmentLength = 0
						} else {
							set(resStr[:idx])
							lastSegmentLength = len(resStr) - 1 - strings.LastIndexByte(resStr, sep)
						}
						lastSlash, dots = i, 0
						continue
					} else if len(resStr) != 0 {
						set("")
						lastSegmentLength = 0
						lastSlash, dots = i, 0
						continue
					}
				}
				if allowAboveRoot {
					if len(resStr) > 0 {
						set(resStr + string(sep) + "..")
					} else {
						set("..")
					}
					lastSegmentLength = 2
				}
			} else {
				if len(resStr) > 0 {
					set(resStr + string(sep) + path[lastSlash+1:i])
				} else {
					set(path[lastSlash+1 : i])
				}
				lastSegmentLength = i - lastSlash - 1
			}
			lastSlash, dots = i, 0
		} else if code == '.' && dots != -1 {
			dots++
		} else {
			dots = -1
		}
	}
	return resStr
}

// ---- posix ----

// posixCwd is process.cwd() as path.posix sees it: on Windows, with
// backslashes turned into slashes and the drive dropped.
func posixCwd() string {
	cwd := nodeprocess.Cwd()
	if runtime.GOOS == "windows" {
		cwd = strings.ReplaceAll(cwd, "\\", "/")
		if i := strings.IndexByte(cwd, '/'); i >= 0 {
			cwd = cwd[i:]
		}
	}
	return cwd
}

func posixResolve(args ...string) string {
	resolved, abs := "", false
	for i := len(args) - 1; i >= 0 && !abs; i-- {
		p := args[i]
		if p == "" {
			continue
		}
		resolved = p + "/" + resolved
		abs = p[0] == '/'
	}
	if !abs {
		cwd := posixCwd()
		resolved = cwd + "/" + resolved
		abs = at(cwd, 0) == '/'
	}
	resolved = normalizeString(resolved, !abs, '/', isPosixSep)
	if abs {
		return "/" + resolved
	}
	if resolved == "" {
		return "."
	}
	return resolved
}

func posixNormalize(p string) string {
	if p == "" {
		return "."
	}
	abs := p[0] == '/'
	trailing := p[len(p)-1] == '/'
	p = normalizeString(p, !abs, '/', isPosixSep)
	if p == "" {
		if abs {
			return "/"
		}
		if trailing {
			return "./"
		}
		return "."
	}
	if trailing {
		p += "/"
	}
	if abs {
		return "/" + p
	}
	return p
}

func posixJoin(args ...string) string {
	joined, any := "", false
	for _, a := range args {
		if a == "" {
			continue
		}
		if !any {
			joined, any = a, true
		} else {
			joined += "/" + a
		}
	}
	if !any {
		return "."
	}
	return posixNormalize(joined)
}

func posixRelative(from, to string) string {
	if from == to {
		return ""
	}
	from, to = posixResolve(from), posixResolve(to)
	if from == to {
		return ""
	}
	const fromStart, toStart = 1, 1
	fromEnd := len(from)
	fromLen, toLen := fromEnd-fromStart, len(to)-toStart
	length := min(fromLen, toLen)
	lastCommonSep, i := -1, 0
	for ; i < length; i++ {
		c := from[fromStart+i]
		if c != to[toStart+i] {
			break
		} else if c == '/' {
			lastCommonSep = i
		}
	}
	if i == length {
		if toLen > length {
			if to[toStart+i] == '/' {
				return to[toStart+i+1:]
			}
			if i == 0 {
				return to[toStart+i:]
			}
		} else if fromLen > length {
			if from[fromStart+i] == '/' {
				lastCommonSep = i
			} else if i == 0 {
				lastCommonSep = 0
			}
		}
	}
	out := ""
	for i = fromStart + lastCommonSep + 1; i <= fromEnd; i++ {
		if i == fromEnd || from[i] == '/' {
			if out == "" {
				out = ".."
			} else {
				out += "/.."
			}
		}
	}
	return out + to[toStart+lastCommonSep:]
}

func posixDirname(p string) string {
	if p == "" {
		return "."
	}
	hasRoot := p[0] == '/'
	end, matchedSlash := -1, true
	for i := len(p) - 1; i >= 1; i-- {
		if p[i] == '/' {
			if !matchedSlash {
				end = i
				break
			}
		} else {
			matchedSlash = false
		}
	}
	if end == -1 {
		if hasRoot {
			return "/"
		}
		return "."
	}
	if hasRoot && end == 1 {
		return "//"
	}
	return p[:end]
}

// basename is path.basename for either flavor; start skips a drive.
func basename(p, suffix string, start int, isSep func(byte) bool) string {
	end, matchedSlash := -1, true
	if suffix != "" && len(suffix) <= len(p) {
		if suffix == p {
			return ""
		}
		extIdx, firstNonSlashEnd := len(suffix)-1, -1
		for i := len(p) - 1; i >= start; i-- {
			c := p[i]
			if isSep(c) {
				if !matchedSlash {
					start = i + 1
					break
				}
			} else {
				if firstNonSlashEnd == -1 {
					matchedSlash = false
					firstNonSlashEnd = i + 1
				}
				if extIdx >= 0 {
					if c == suffix[extIdx] {
						if extIdx--; extIdx == -1 {
							end = i
						}
					} else {
						extIdx = -1
						end = firstNonSlashEnd
					}
				}
			}
		}
		if start == end {
			end = firstNonSlashEnd
		} else if end == -1 {
			end = len(p)
		}
		return p[start:end]
	}
	for i := len(p) - 1; i >= start; i-- {
		if isSep(p[i]) {
			if !matchedSlash {
				start = i + 1
				break
			}
		} else if end == -1 {
			matchedSlash = false
			end = i + 1
		}
	}
	if end == -1 {
		return ""
	}
	return p[start:end]
}

// extname is path.extname for either flavor; start skips a drive.
func extname(p string, start int, isSep func(byte) bool) string {
	startDot, startPart, end, matchedSlash, preDotState := -1, start, -1, true, 0
	for i := len(p) - 1; i >= start; i-- {
		c := p[i]
		if isSep(c) {
			if !matchedSlash {
				startPart = i + 1
				break
			}
			continue
		}
		if end == -1 {
			matchedSlash = false
			end = i + 1
		}
		if c == '.' {
			if startDot == -1 {
				startDot = i
			} else if preDotState != 1 {
				preDotState = 1
			}
		} else if startDot != -1 {
			preDotState = -1
		}
	}
	if startDot == -1 || end == -1 || preDotState == 0 ||
		(preDotState == 1 && startDot == end-1 && startDot == startPart+1) {
		return ""
	}
	return p[startDot:end]
}

// parseTail fills base, name and ext from the part of p after rootEnd and
// returns the start of the last segment. posixAbs is an absolute posix path,
// whose last segment never takes in the root's slash.
func parseTail(ret *ParsedPath, p string, rootEnd, startPart int, isSep func(byte) bool, posixAbs bool) int {
	startDot, end, matchedSlash, preDotState := -1, -1, true, 0
	for i := len(p) - 1; i >= rootEnd; i-- {
		c := p[i]
		if isSep(c) {
			if !matchedSlash {
				startPart = i + 1
				break
			}
			continue
		}
		if end == -1 {
			matchedSlash = false
			end = i + 1
		}
		if c == '.' {
			if startDot == -1 {
				startDot = i
			} else if preDotState != 1 {
				preDotState = 1
			}
		} else if startDot != -1 {
			preDotState = -1
		}
	}
	if end != -1 {
		start := startPart
		if startPart == 0 && posixAbs {
			start = 1
		}
		if startDot == -1 || preDotState == 0 ||
			(preDotState == 1 && startDot == end-1 && startDot == startPart+1) {
			ret.Base, ret.Name = p[start:end], p[start:end]
		} else {
			ret.Name, ret.Base, ret.Ext = p[start:startDot], p[start:end], p[startDot:end]
		}
	}
	return startPart
}

func posixParse(p string) *ParsedPath {
	ret := &ParsedPath{}
	if p == "" {
		return ret
	}
	abs := p[0] == '/'
	start := 0
	if abs {
		ret.Root, start = "/", 1
	}
	startPart := parseTail(ret, p, start, 0, isPosixSep, abs)
	if startPart > 0 {
		ret.Dir = p[:startPart-1]
	} else if abs {
		ret.Dir = "/"
	}
	return ret
}

// ---- win32 ----

func win32Cwd() string { return nodeprocess.Cwd() }

func win32DriveCwd(device string) (string, bool) {
	if v := nodeprocess.Env.Get("=" + device); v.Ok && v.V != "" {
		return v.V, true
	}
	return "", false
}

func win32Resolve(args ...string) string {
	resolvedDevice, resolvedTail, resolvedAbsolute := "", "", false
	for i := len(args) - 1; i >= -1; i-- {
		var p string
		if i >= 0 {
			p = args[i]
			if p == "" {
				continue
			}
		} else if resolvedDevice == "" {
			p = win32Cwd()
		} else {
			// The drive's own working directory, when Windows keeps one.
			if d, ok := win32DriveCwd(resolvedDevice); ok {
				p = d
			} else {
				p = win32Cwd()
			}
			if strings.ToLower(p[:min(2, len(p))]) != strings.ToLower(resolvedDevice) && at(p, 2) == '\\' {
				p = resolvedDevice + "\\"
			}
		}
		n := len(p)
		rootEnd, device, isAbsolute := 0, "", false
		code := p[0]
		if n == 1 {
			if isWinSep(code) {
				rootEnd, isAbsolute = 1, true
			}
		} else if isWinSep(code) {
			isAbsolute = true
			if isWinSep(p[1]) {
				j, last := 2, 2
				for j < n && !isWinSep(p[j]) {
					j++
				}
				if j < n && j != last {
					firstPart := p[last:j]
					last = j
					for j < n && isWinSep(p[j]) {
						j++
					}
					if j < n && j != last {
						last = j
						for j < n && !isWinSep(p[j]) {
							j++
						}
						if j == n || j != last {
							if firstPart != "." && firstPart != "?" {
								device = "\\\\" + firstPart + "\\" + p[last:j]
								rootEnd = j
							} else {
								device = "\\\\" + firstPart
								rootEnd = 4
							}
						}
					}
				}
			} else {
				rootEnd = 1
			}
		} else if isDeviceRoot(code) && p[1] == ':' {
			device, rootEnd = p[:2], 2
			if n > 2 && isWinSep(p[2]) {
				isAbsolute, rootEnd = true, 3
			}
		}
		if device != "" {
			if resolvedDevice != "" {
				if strings.ToLower(device) != strings.ToLower(resolvedDevice) {
					continue
				}
			} else {
				resolvedDevice = device
			}
		}
		if resolvedAbsolute {
			if resolvedDevice != "" {
				break
			}
		} else {
			resolvedTail = p[rootEnd:] + "\\" + resolvedTail
			resolvedAbsolute = isAbsolute
			if isAbsolute && resolvedDevice != "" {
				break
			}
		}
	}
	resolvedTail = normalizeString(resolvedTail, !resolvedAbsolute, '\\', isWinSep)
	if resolvedAbsolute {
		return resolvedDevice + "\\" + resolvedTail
	}
	if s := resolvedDevice + resolvedTail; s != "" {
		return s
	}
	return "."
}

func win32Normalize(p string) string {
	n := len(p)
	if n == 0 {
		return "."
	}
	rootEnd, device, hasDevice, isAbsolute := 0, "", false, false
	code := p[0]
	if n == 1 {
		if isPosixSep(code) {
			return "\\"
		}
		return p
	}
	if isWinSep(code) {
		isAbsolute = true
		if isWinSep(p[1]) {
			j, last := 2, 2
			for j < n && !isWinSep(p[j]) {
				j++
			}
			if j < n && j != last {
				firstPart := p[last:j]
				last = j
				for j < n && isWinSep(p[j]) {
					j++
				}
				if j < n && j != last {
					last = j
					for j < n && !isWinSep(p[j]) {
						j++
					}
					if j == n || j != last {
						if firstPart == "." || firstPart == "?" {
							// A device root (\\\\.\\PHYSICALDRIVE0).
							device, hasDevice, rootEnd = "\\\\"+firstPart, true, 4
						} else if j == n {
							return "\\\\" + firstPart + "\\" + p[last:] + "\\"
						} else {
							device, hasDevice, rootEnd = "\\\\"+firstPart+"\\"+p[last:j], true, j
						}
					}
				}
			}
		} else {
			rootEnd = 1
		}
	} else if isDeviceRoot(code) && p[1] == ':' {
		device, hasDevice, rootEnd = p[:2], true, 2
		if n > 2 && isWinSep(p[2]) {
			isAbsolute, rootEnd = true, 3
		}
	}
	tail := ""
	if rootEnd < n {
		tail = normalizeString(p[rootEnd:], !isAbsolute, '\\', isWinSep)
	}
	if tail == "" && !isAbsolute {
		tail = "."
	}
	if tail != "" && isWinSep(p[n-1]) {
		tail += "\\"
	}
	if !isAbsolute && !hasDevice && strings.Contains(p, ":") {
		// A relative path must not come out looking like a drive path
		// (CVE-2024-36139).
		if len(tail) >= 2 && isDeviceRoot(tail[0]) && tail[1] == ':' {
			return ".\\" + tail
		}
		for idx := strings.IndexByte(p, ':'); idx != -1; {
			if idx == n-1 || isWinSep(p[idx+1]) {
				return ".\\" + tail
			}
			next := strings.IndexByte(p[idx+1:], ':')
			if next == -1 {
				break
			}
			idx += 1 + next
		}
	}
	if !hasDevice {
		if isAbsolute {
			return "\\" + tail
		}
		return tail
	}
	if isAbsolute {
		return device + "\\" + tail
	}
	return device + tail
}

func win32IsAbsolute(p string) bool {
	n := len(p)
	if n == 0 {
		return false
	}
	c := p[0]
	return isWinSep(c) || (n > 2 && isDeviceRoot(c) && p[1] == ':' && isWinSep(p[2]))
}

func win32Join(args ...string) string {
	joined, firstPart, any := "", "", false
	for _, a := range args {
		if a == "" {
			continue
		}
		if !any {
			joined, firstPart, any = a, a, true
		} else {
			joined += "\\" + a
		}
	}
	if !any {
		return "."
	}
	needsReplace, slashCount := true, 0
	if isWinSep(firstPart[0]) {
		slashCount++
		if n := len(firstPart); n > 1 && isWinSep(firstPart[1]) {
			slashCount++
			if n > 2 {
				if isWinSep(firstPart[2]) {
					slashCount++
				} else {
					needsReplace = false
				}
			}
		}
	}
	if needsReplace {
		for slashCount < len(joined) && isWinSep(joined[slashCount]) {
			slashCount++
		}
		if slashCount >= 2 {
			joined = "\\" + joined[slashCount:]
		}
	}
	return win32Normalize(joined)
}

func win32Relative(from, to string) string {
	if from == to {
		return ""
	}
	fromOrig, toOrig := win32Resolve(from), win32Resolve(to)
	if fromOrig == toOrig {
		return ""
	}
	from, to = strings.ToLower(fromOrig), strings.ToLower(toOrig)
	if from == to {
		return ""
	}
	if len(fromOrig) != len(from) || len(toOrig) != len(to) {
		fromSplit, toSplit := strings.Split(fromOrig, "\\"), strings.Split(toOrig, "\\")
		if fromSplit[len(fromSplit)-1] == "" {
			fromSplit = fromSplit[:len(fromSplit)-1]
		}
		if toSplit[len(toSplit)-1] == "" {
			toSplit = toSplit[:len(toSplit)-1]
		}
		fromLen, toLen := len(fromSplit), len(toSplit)
		length := min(fromLen, toLen)
		i := 0
		for ; i < length; i++ {
			if strings.ToLower(fromSplit[i]) != strings.ToLower(toSplit[i]) {
				break
			}
		}
		if i == 0 {
			return toOrig
		} else if i == length {
			if toLen > length {
				return strings.Join(toSplit[i:], "\\")
			}
			if fromLen > length {
				return strings.Repeat("..\\", fromLen-1-i) + ".."
			}
			return ""
		}
		return strings.Repeat("..\\", fromLen-i) + strings.Join(toSplit[i:], "\\")
	}
	fromStart := 0
	for fromStart < len(from) && from[fromStart] == '\\' {
		fromStart++
	}
	fromEnd := len(from)
	for fromEnd-1 > fromStart && from[fromEnd-1] == '\\' {
		fromEnd--
	}
	fromLen := fromEnd - fromStart
	toStart := 0
	for toStart < len(to) && to[toStart] == '\\' {
		toStart++
	}
	toEnd := len(to)
	for toEnd-1 > toStart && to[toEnd-1] == '\\' {
		toEnd--
	}
	toLen := toEnd - toStart
	length := min(fromLen, toLen)
	lastCommonSep, i := -1, 0
	for ; i < length; i++ {
		c := from[fromStart+i]
		if c != to[toStart+i] {
			break
		} else if c == '\\' {
			lastCommonSep = i
		}
	}
	if i != length {
		if lastCommonSep == -1 {
			return toOrig
		}
	} else {
		if toLen > length {
			if to[toStart+i] == '\\' {
				return toOrig[toStart+i+1:]
			}
			if i == 2 {
				return toOrig[toStart+i:]
			}
		}
		if fromLen > length {
			if from[fromStart+i] == '\\' {
				lastCommonSep = i
			} else if i == 2 {
				lastCommonSep = 3
			}
		}
		if lastCommonSep == -1 {
			lastCommonSep = 0
		}
	}
	out := ""
	for i = fromStart + lastCommonSep + 1; i <= fromEnd; i++ {
		if i == fromEnd || from[i] == '\\' {
			if out == "" {
				out = ".."
			} else {
				out += "\\.."
			}
		}
	}
	toStart += lastCommonSep
	if out != "" {
		return out + toOrig[toStart:toEnd]
	}
	if at(toOrig, toStart) == '\\' {
		toStart++
	}
	return toOrig[toStart:toEnd]
}

// win32UNCRoot matches "\\\\server\\share" at the start of p: the index after
// the share, and whether the path ends there.
func win32UNCRoot(p string) (j int, ok bool) {
	n := len(p)
	j, last := 2, 2
	for j < n && !isWinSep(p[j]) {
		j++
	}
	if j < n && j != last {
		last = j
		for j < n && isWinSep(p[j]) {
			j++
		}
		if j < n && j != last {
			last = j
			for j < n && !isWinSep(p[j]) {
				j++
			}
			if j == n || j != last {
				return j, true
			}
		}
	}
	return 0, false
}

func win32Dirname(p string) string {
	n := len(p)
	if n == 0 {
		return "."
	}
	rootEnd, offset := -1, 0
	code := p[0]
	if n == 1 {
		if isWinSep(code) {
			return p
		}
		return "."
	}
	if isWinSep(code) {
		rootEnd, offset = 1, 1
		if isWinSep(p[1]) {
			if j, ok := win32UNCRoot(p); ok {
				if j == n {
					return p
				}
				rootEnd, offset = j+1, j+1
			}
		}
	} else if isDeviceRoot(code) && p[1] == ':' {
		rootEnd = 2
		if n > 2 && isWinSep(p[2]) {
			rootEnd = 3
		}
		offset = rootEnd
	}
	end, matchedSlash := -1, true
	for i := n - 1; i >= offset; i-- {
		if isWinSep(p[i]) {
			if !matchedSlash {
				end = i
				break
			}
		} else {
			matchedSlash = false
		}
	}
	if end == -1 {
		if rootEnd == -1 {
			return "."
		}
		end = rootEnd
	}
	return p[:end]
}

func win32DriveStart(p string) int {
	if len(p) >= 2 && isDeviceRoot(p[0]) && p[1] == ':' {
		return 2
	}
	return 0
}

func win32Parse(p string) *ParsedPath {
	ret := &ParsedPath{}
	n := len(p)
	if n == 0 {
		return ret
	}
	rootEnd := 0
	code := p[0]
	if n == 1 {
		if isWinSep(code) {
			ret.Root, ret.Dir = p, p
			return ret
		}
		ret.Base, ret.Name = p, p
		return ret
	}
	if isWinSep(code) {
		rootEnd = 1
		if isWinSep(p[1]) {
			if j, ok := win32UNCRoot(p); ok {
				if j == n {
					rootEnd = j
				} else {
					rootEnd = j + 1
				}
			}
		}
	} else if isDeviceRoot(code) && p[1] == ':' {
		if n <= 2 {
			ret.Root, ret.Dir = p, p
			return ret
		}
		rootEnd = 2
		if isWinSep(p[2]) {
			if n == 3 {
				ret.Root, ret.Dir = p, p
				return ret
			}
			rootEnd = 3
		}
	}
	if rootEnd > 0 {
		ret.Root = p[:rootEnd]
	}
	startPart := parseTail(ret, p, rootEnd, rootEnd, isWinSep, false)
	if startPart > 0 && startPart != rootEnd {
		ret.Dir = p[:startPart-1]
	} else {
		ret.Dir = ret.Root
	}
	return ret
}

func win32ToNamespacedPath(p string) string {
	if p == "" {
		return p
	}
	resolved := win32Resolve(p)
	if len(resolved) <= 2 {
		return p
	}
	if resolved[0] == '\\' {
		if resolved[1] == '\\' {
			if c := resolved[2]; c != '?' && c != '.' {
				return "\\\\?\\UNC\\" + resolved[2:]
			}
		}
	} else if isDeviceRoot(resolved[0]) && resolved[1] == ':' && resolved[2] == '\\' {
		return "\\\\?\\" + resolved
	}
	return resolved
}

// format is path.format for either flavor.
func format(sep string, root, dir, base, name, ext string) string {
	if dir == "" {
		dir = root
	}
	if base == "" {
		if ext != "" && ext[0] != '.' {
			ext = "." + ext
		}
		base = name + ext
	}
	if dir == "" {
		return base
	}
	if dir == root {
		return dir + base
	}
	return dir + sep + base
}
