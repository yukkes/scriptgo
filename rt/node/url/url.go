// Package url implements Node.js node:url and global URL / URLSearchParams.
package nodeurl

import (
	neturl "net/url"
	"path/filepath"
	"sort"
	"strings"

	"scriptgo/rt"
)

func FileURLToPath(u rt.Value) string {
	s := rt.ToString(u)
	parsed, err := neturl.Parse(s)
	if err != nil || parsed.Scheme != "file" {
		rt.Throw(rt.NewTypeError("The URL must be of scheme file"))
	}
	return filepath.FromSlash(parsed.Path)
}

func PathToFileURL(p string) *URL {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	u := &neturl.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	return NewURL(u.String())
}

type searchEntry struct {
	key string
	val string
}

// URLSearchParams implements the WHATWG URLSearchParams API.
type URLSearchParams struct {
	entries []searchEntry
	owner   *URL
}

func NewURLSearchParams(init ...rt.Value) *URLSearchParams {
	p := &URLSearchParams{}
	if len(init) == 0 || rt.IsNullish(init[0]) {
		return p
	}
	switch v := init[0].(type) {
	case string:
		p.parseQuery(v)
	case *URLSearchParams:
		p.entries = append(p.entries, v.entries...)
	case *rt.Object:
		ks := v.Keys()
		for _, k := range ks.Items {
			p.entries = append(p.entries, searchEntry{key: k, val: rt.ToString(v.Get(k))})
		}
	case rt.Inspectable:
		_, ks, vs := v.InspectFields()
		for i, k := range ks {
			p.entries = append(p.entries, searchEntry{key: k, val: rt.ToString(vs[i])})
		}
	default:
		if items := rt.IterValues(init[0]); len(items) > 0 {
			for _, item := range items {
				pair := rt.IterValues(item)
				if len(pair) >= 2 {
					p.entries = append(p.entries, searchEntry{key: rt.ToString(pair[0]), val: rt.ToString(pair[1])})
				}
			}
		} else if s := rt.ToString(init[0]); s != "" {
			p.parseQuery(s)
		}
	}
	return p
}

func (p *URLSearchParams) parseQuery(raw string) {
	raw = strings.TrimPrefix(raw, "?")
	if raw == "" {
		return
	}
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		k, v, hasEq := strings.Cut(part, "=")
		dk, err := neturl.QueryUnescape(k)
		if err != nil {
			dk = k
		}
		dv := ""
		if hasEq {
			dv, err = neturl.QueryUnescape(v)
			if err != nil {
				dv = v
			}
		}
		p.entries = append(p.entries, searchEntry{key: dk, val: dv})
	}
}

func (p *URLSearchParams) syncOwner() {
	if p.owner != nil {
		p.owner.syncFromParams()
	}
}

func (p *URLSearchParams) Size() float64 { return float64(len(p.entries)) }

func (p *URLSearchParams) Append(name, value string) {
	p.entries = append(p.entries, searchEntry{key: name, val: value})
	p.syncOwner()
}

func (p *URLSearchParams) Delete(name string, value ...string) {
	var out []searchEntry
	hasVal := len(value) > 0
	for _, e := range p.entries {
		if e.key == name && (!hasVal || e.val == value[0]) {
			continue
		}
		out = append(out, e)
	}
	p.entries = out
	p.syncOwner()
}

func (p *URLSearchParams) Get(name string) rt.Value {
	for _, e := range p.entries {
		if e.key == name {
			return e.val
		}
	}
	return rt.Null
}

func (p *URLSearchParams) GetAll(name string) *rt.Array[string] {
	out := rt.NewArray[string]()
	for _, e := range p.entries {
		if e.key == name {
			out.Push(e.val)
		}
	}
	return out
}

func (p *URLSearchParams) Has(name string, value ...string) bool {
	hasVal := len(value) > 0
	for _, e := range p.entries {
		if e.key == name && (!hasVal || e.val == value[0]) {
			return true
		}
	}
	return false
}

func (p *URLSearchParams) Set(name, value string) {
	found := false
	var out []searchEntry
	for _, e := range p.entries {
		if e.key == name {
			if !found {
				out = append(out, searchEntry{key: name, val: value})
				found = true
			}
			continue
		}
		out = append(out, e)
	}
	if !found {
		out = append(out, searchEntry{key: name, val: value})
	}
	p.entries = out
	p.syncOwner()
}

func (p *URLSearchParams) Sort() {
	sort.SliceStable(p.entries, func(i, j int) bool {
		return p.entries[i].key < p.entries[j].key
	})
	p.syncOwner()
}

func (p *URLSearchParams) Keys() *rt.Iter[string] {
	var ks []string
	for _, e := range p.entries {
		ks = append(ks, e.key)
	}
	return rt.NewIter(ks)
}

func (p *URLSearchParams) Values() *rt.Iter[string] {
	var vs []string
	for _, e := range p.entries {
		vs = append(vs, e.val)
	}
	return rt.NewIter(vs)
}

func (p *URLSearchParams) Entries() *rt.Iter[*rt.Array[string]] {
	var es []*rt.Array[string]
	for _, e := range p.entries {
		es = append(es, rt.NewArray(e.key, e.val))
	}
	return rt.NewIter(es)
}

func (p *URLSearchParams) ForEach(fn func(string, string)) {
	for _, e := range p.entries {
		fn(e.val, e.key)
	}
}

func (p *URLSearchParams) ToString() string {
	var parts []string
	for _, e := range p.entries {
		parts = append(parts, neturl.QueryEscape(e.key)+"="+neturl.QueryEscape(e.val))
	}
	return strings.Join(parts, "&")
}

func (p *URLSearchParams) JSString() string { return p.ToString() }

// URL is a JavaScript URL object.
type URL struct {
	Href         string
	Protocol     string
	Username     string
	Password     string
	Host         string
	Hostname     string
	Port         string
	Pathname     string
	Search       string
	SearchParams *URLSearchParams
	Hash         string
	Origin       string
}

func URLCanParse(raw rt.Value, base ...rt.Value) bool {
	ok := true
	rt.Try(func() {
		NewURL(raw, base...)
	}, func(rt.Value) {
		ok = false
	}, nil)
	return ok
}

func NewURL(raw rt.Value, base ...rt.Value) *URL {
	rawStr := rt.ToString(raw)
	var parsed *neturl.URL
	var err error
	if len(base) > 0 && !rt.IsNullish(base[0]) {
		baseStr := rt.ToString(base[0])
		b, berr := neturl.Parse(baseStr)
		if berr != nil {
			rt.Throw(rt.NewTypeError("Invalid base URL: " + baseStr))
		}
		ref, rerr := neturl.Parse(rawStr)
		if rerr != nil {
			rt.Throw(rt.NewTypeError("Invalid URL: " + rawStr))
		}
		parsed = b.ResolveReference(ref)
	} else {
		parsed, err = neturl.Parse(rawStr)
		if err != nil || parsed.Scheme == "" {
			rt.Throw(rt.NewTypeError("Invalid URL: " + rawStr))
		}
	}
	search := ""
	if parsed.RawQuery != "" {
		search = "?" + parsed.RawQuery
	}
	hash := ""
	if parsed.Fragment != "" {
		hash = "#" + parsed.Fragment
	}
	pathname := parsed.Path
	if pathname == "" && (parsed.Scheme == "http" || parsed.Scheme == "https") {
		pathname = "/"
	}
	origin := parsed.Scheme + "://" + parsed.Host
	if parsed.Scheme == "file" {
		origin = "null"
	}
	href := parsed.String()
	if (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Path == "" && !strings.Contains(href[len(origin):], "/") {
		href = origin + "/" + search + hash
	}
	user, pass := "", ""
	if parsed.User != nil {
		user = parsed.User.Username()
		pass, _ = parsed.User.Password()
	}
	u := &URL{
		Href:     href,
		Protocol: parsed.Scheme + ":",
		Username: user,
		Password: pass,
		Host:     parsed.Host,
		Hostname: parsed.Hostname(),
		Port:     parsed.Port(),
		Pathname: pathname,
		Search:   search,
		Hash:     hash,
		Origin:   origin,
	}
	sp := NewURLSearchParams(parsed.RawQuery)
	sp.owner = u
	u.SearchParams = sp
	return u
}

func (u *URL) syncFromParams() {
	q := u.SearchParams.ToString()
	if q == "" {
		u.Search = ""
	} else {
		u.Search = "?" + q
	}
	u.rebuildHref()
}

func (u *URL) rebuildHref() {
	var b strings.Builder
	b.WriteString(u.Protocol)
	b.WriteString("//")
	if u.Username != "" || u.Password != "" {
		b.WriteString(u.Username)
		if u.Password != "" {
			b.WriteByte(':')
			b.WriteString(u.Password)
		}
		b.WriteByte('@')
	}
	b.WriteString(u.Host)
	b.WriteString(u.Pathname)
	b.WriteString(u.Search)
	b.WriteString(u.Hash)
	u.Href = b.String()
}

func (u *URL) ToString() string { return u.Href }
func (u *URL) JSString() string { return u.Href }
