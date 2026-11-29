// Package url implements Node.js node:url.
package nodeurl

import (
	neturl "net/url"
	"path/filepath"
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

// URL is a JavaScript URL object.
type URL struct {
	Href     string
	Protocol string
	Host     string
	Hostname string
	Port     string
	Pathname string
	Search   string
	Hash     string
	Origin   string
}

func NewURL(raw string, base ...string) *URL {
	var parsed *neturl.URL
	var err error
	if len(base) > 0 && base[0] != "" {
		b, berr := neturl.Parse(base[0])
		if berr != nil {
			rt.Throw(rt.NewTypeError("Invalid base URL: " + base[0]))
		}
		ref, rerr := neturl.Parse(raw)
		if rerr != nil {
			rt.Throw(rt.NewTypeError("Invalid URL: " + raw))
		}
		parsed = b.ResolveReference(ref)
	} else {
		parsed, err = neturl.Parse(raw)
		if err != nil || parsed.Scheme == "" {
			rt.Throw(rt.NewTypeError("Invalid URL: " + raw))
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
	return &URL{
		Href:     href,
		Protocol: parsed.Scheme + ":",
		Host:     parsed.Host,
		Hostname: parsed.Hostname(),
		Port:     parsed.Port(),
		Pathname: pathname,
		Search:   search,
		Hash:     hash,
		Origin:   origin,
	}
}

func (u *URL) ToString() string { return u.Href }
func (u *URL) JSString() string { return u.Href }
