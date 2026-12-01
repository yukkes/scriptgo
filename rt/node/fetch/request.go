package fetch

import (
	"strings"

	"scriptgo/rt"
	node_url "scriptgo/rt/node/url"
)

// Request is the Fetch Request object. Its body is held in memory.
type Request struct {
	Url      string
	Method   string
	Headers  *Headers
	Signal   *rt.AbortSignal
	Redirect string
	body     []byte
	hasBody  bool
	used     bool
}

// NewRequest is `new Request(input, init)`.
func NewRequest(input rt.Value, init ...rt.Value) *Request {
	r := &Request{Method: "GET", Redirect: "follow", Headers: NewHeaders()}
	if src, ok := input.(*Request); ok {
		r.Url, r.Method, r.Redirect, r.Signal = src.Url, src.Method, src.Redirect, src.Signal
		r.Headers = &Headers{h: src.Headers.h.Clone()}
		r.body, r.hasBody = src.body, src.hasBody
	} else {
		raw := rt.ToString(input)
		var u *node_url.URL
		rt.Try(func() { u = node_url.NewURL(raw) }, func(e rt.Value) {
			rt.Throw(rt.NewTypeError("Failed to parse URL from " + raw))
		}, nil)
		r.Url = u.Href
	}
	if len(init) > 0 && !rt.IsNullish(init[0]) {
		opt := init[0]
		if m := rt.GetProp(opt, "method"); !rt.IsNullish(m) {
			r.Method = normalizeMethod(rt.ToString(m))
		}
		if h := rt.GetProp(opt, "headers"); !rt.IsNullish(h) {
			r.Headers = NewHeaders(h)
		}
		if sig, ok := rt.GetProp(opt, "signal").(*rt.AbortSignal); ok {
			r.Signal = sig
		}
		if rd := rt.GetProp(opt, "redirect"); !rt.IsNullish(rd) {
			r.Redirect = rt.ToString(rd)
		}
		if b := rt.GetProp(opt, "body"); !rt.IsNullish(b) {
			if r.Method == "GET" || r.Method == "HEAD" {
				rt.Throw(rt.NewTypeError("Request with GET/HEAD method cannot have body."))
			}
			r.hasBody = true
			switch x := b.(type) {
			case string:
				r.body = []byte(x)
				if !r.Headers.Has("content-type") {
					r.Headers.Set("content-type", "text/plain;charset=UTF-8")
				}
			case *rt.Bytes:
				r.body = append([]byte(nil), x.Data...)
			default:
				r.body = []byte(rt.ToString(b))
			}
		}
	}
	if r.Signal == nil {
		r.Signal = rt.NewAbortController().Signal
	}
	return r
}

// normalizeMethod upper-cases the methods fetch normalizes.
func normalizeMethod(m string) string {
	switch u := strings.ToUpper(m); u {
	case "DELETE", "GET", "HEAD", "OPTIONS", "POST", "PUT":
		return u
	}
	return m
}

// Text is request.text().
func (r *Request) Text() *rt.Promise[string] {
	if r.used {
		return rt.PromiseReject[string](rt.NewTypeError("Body is unusable: Body has already been read"))
	}
	r.used = r.hasBody
	return rt.PromiseResolve(string(r.body))
}

// Json is request.json().
func (r *Request) Json() *rt.Promise[rt.Value] {
	return rt.RunAsync(func() rt.Value { return rt.JSONParse(rt.Await(r.Text())) })
}

// Clone is request.clone().
func (r *Request) Clone() *Request {
	c := *r
	c.Headers = &Headers{h: r.Headers.h.Clone()}
	return &c
}

func (r *Request) GetField(name string) (rt.Value, bool) {
	switch name {
	case "url":
		return r.Url, true
	case "method":
		return r.Method, true
	case "headers":
		return r.Headers, true
	case "signal":
		return r.Signal, true
	case "redirect":
		return r.Redirect, true
	case "bodyUsed":
		return r.used, true
	case "body":
		if !r.hasBody {
			return rt.Null, true
		}
		return StreamFromBytes(r.body), true
	}
	return nil, false
}
func (r *Request) SetField(string, rt.Value) bool { return false }
func (r *Request) HasMethod(name string) bool {
	switch name {
	case "text", "json", "clone", "arrayBuffer":
		return true
	}
	return false
}
func (r *Request) CallMethod(name string, _ ...rt.Value) (rt.Value, bool) {
	switch name {
	case "text":
		return r.Text(), true
	case "json":
		return r.Json(), true
	case "clone":
		return r.Clone(), true
	case "arrayBuffer":
		r.used = r.hasBody
		return rt.PromiseResolve(rt.BytesFromSlice(append([]byte(nil), r.body...), false)), true
	}
	return nil, false
}
