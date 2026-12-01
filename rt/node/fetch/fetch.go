// Package fetch implements the Web/Node fetch API on Go's net/http with
// PiG-compatible transport defaults (10s dial timeout, env proxy support)
// and streaming AsyncGenerator body iteration. Placed in its own subpackage
// so net/http is never linked into programs that do not call fetch.
package fetch

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"scriptgo/rt"
)

// noRedirectClient serves redirect: "manual" (the 3xx response is returned)
// and errorRedirectClient redirect: "error"; both share defaultClient's
// transport.
var noRedirectClient = &http.Client{
	Transport: defaultClient.Transport,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

var errorRedirectClient = &http.Client{
	Transport: defaultClient.Transport,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("fetch failed: redirect mode is set to error")
	},
}

var defaultClient = &http.Client{
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	},
}

// Headers is the Fetch Headers object (case-insensitive keys).
type Headers struct {
	h http.Header
}

func NewHeaders(init ...rt.Value) *Headers {
	hd := &Headers{h: http.Header{}}
	if len(init) > 0 && !rt.IsNullish(init[0]) {
		ks := rt.ObjectKeys(init[0])
		for _, k := range ks.Items {
			hd.Set(k, rt.ToString(rt.GetProp(init[0], k)))
		}
	}
	return hd
}

func (h *Headers) Get(name string) rt.Value {
	vs := h.h.Values(name)
	if len(vs) == 0 {
		return rt.Null
	}
	return strings.Join(vs, ", ")
}

func (h *Headers) Has(name string) bool    { return len(h.h.Values(name)) > 0 }
func (h *Headers) Set(name, val string)    { h.h.Set(name, val) }
func (h *Headers) Append(name, val string) { h.h.Add(name, val) }
func (h *Headers) Delete(name string)      { h.h.Del(name) }
func (h *Headers) Entries() *rt.Iter[*rt.Array[string]] {
	var out []*rt.Array[string]
	for k, vs := range h.h {
		out = append(out, rt.NewArray(strings.ToLower(k), strings.Join(vs, ", ")))
	}
	return rt.NewIter(out)
}

func (h *Headers) GetField(name string) (rt.Value, bool) {
	switch name {
	case "get":
		return func(k rt.Value) rt.Value { return h.Get(rt.ToString(k)) }, true
	case "has":
		return func(k rt.Value) rt.Value { return h.Has(rt.ToString(k)) }, true
	case "set":
		return func(k, v rt.Value) rt.Value { h.Set(rt.ToString(k), rt.ToString(v)); return rt.Undefined }, true
	case "append":
		return func(k, v rt.Value) rt.Value { h.Append(rt.ToString(k), rt.ToString(v)); return rt.Undefined }, true
	case "delete":
		return func(k rt.Value) rt.Value { h.Delete(rt.ToString(k)); return rt.Undefined }, true
	case "entries":
		return func() rt.Value { return h.Entries() }, true
	}
	return nil, false
}
func (h *Headers) SetField(string, rt.Value) bool { return false }
func (h *Headers) HasMethod(name string) bool {
	_, ok := h.GetField(name)
	return ok
}
func (h *Headers) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "get":
		if len(args) > 0 {
			return h.Get(rt.ToString(args[0])), true
		}
		return rt.Null, true
	case "has":
		if len(args) > 0 {
			return h.Has(rt.ToString(args[0])), true
		}
		return false, true
	case "set":
		if len(args) >= 2 {
			h.Set(rt.ToString(args[0]), rt.ToString(args[1]))
		}
		return rt.Undefined, true
	case "append":
		if len(args) >= 2 {
			h.Append(rt.ToString(args[0]), rt.ToString(args[1]))
		}
		return rt.Undefined, true
	case "delete":
		if len(args) > 0 {
			h.Delete(rt.ToString(args[0]))
		}
		return rt.Undefined, true
	case "entries":
		return h.Entries(), true
	}
	return nil, false
}

// NewResponse constructs a Fetch Response from a body and optional init object.
func NewResponse(args ...rt.Value) *Response {
	status := 200.0
	statusText := "OK"
	hdrs := NewHeaders()
	var body []byte
	if len(args) > 0 && !rt.IsNullish(args[0]) {
		switch b := args[0].(type) {
		case string:
			body = []byte(b)
		case *rt.Bytes:
			body = b.Data
		default:
			body = []byte(rt.ToString(args[0]))
		}
	}
	if len(args) > 1 && !rt.IsNullish(args[1]) {
		if s := rt.GetProp(args[1], "status"); !rt.IsNullish(s) {
			status = rt.ToNumber(s)
		}
		if st := rt.GetProp(args[1], "statusText"); !rt.IsNullish(st) {
			statusText = rt.ToString(st)
		}
		if h := rt.GetProp(args[1], "headers"); !rt.IsNullish(h) {
			if existing, ok := h.(*Headers); ok {
				hdrs = existing
			} else {
				hdrs = NewHeaders(h)
			}
		}
	}
	return &Response{
		Status:     status,
		StatusText: statusText,
		Ok:         status >= 200 && status < 300,
		Headers:    hdrs,
		rawBody:    io.NopCloser(bytes.NewReader(body)),
	}
}

// FromHTTPResponse wraps a live *http.Response (preserving streaming body) as a Fetch Response.
func FromHTTPResponse(resp *http.Response) *Response {
	if resp == nil {
		return NewResponse()
	}
	return &Response{
		Status:     float64(resp.StatusCode),
		StatusText: resp.Status,
		Ok:         resp.StatusCode >= 200 && resp.StatusCode < 300,
		Headers:    &Headers{h: resp.Header.Clone()},
		rawBody:    resp.Body,
	}
}

func (r *Response) GetField(name string) (rt.Value, bool) {
	switch name {
	case "status":
		return r.Status, true
	case "statusText":
		return r.StatusText, true
	case "ok":
		return r.Ok, true
	case "headers":
		return r.Headers, true
	case "body":
		return r.BodyStream(), true
	}
	return nil, false
}
func (r *Response) SetField(string, rt.Value) bool { return false }
func (r *Response) HasMethod(name string) bool {
	return name == "text" || name == "json" || name == "arrayBuffer"
}
func (r *Response) CallMethod(name string, _ ...rt.Value) (rt.Value, bool) {
	switch name {
	case "text":
		return r.Text(), true
	case "json":
		return r.Json(), true
	case "arrayBuffer":
		return r.ArrayBuffer(), true
	}
	return nil, false
}

// FormData implements a minimal Web Fetch FormData container.
type FormData struct {
	EntriesList []struct {
		Name  string
		Value rt.Value
	}
}

func NewFormData() *FormData { return &FormData{} }
func (f *FormData) Append(name string, val rt.Value, _ ...rt.Value) {
	f.EntriesList = append(f.EntriesList, struct {
		Name  string
		Value rt.Value
	}{name, val})
}
func (f *FormData) Set(name string, val rt.Value, _ ...rt.Value) {
	f.Delete(name)
	f.Append(name, val)
}
func (f *FormData) Get(name string) rt.Value {
	for _, e := range f.EntriesList {
		if e.Name == name {
			return e.Value
		}
	}
	return rt.Null
}
func (f *FormData) Has(name string) bool { return f.Get(name) != rt.Null }
func (f *FormData) Delete(name string) {
	var out []struct {
		Name  string
		Value rt.Value
	}
	for _, e := range f.EntriesList {
		if e.Name != name {
			out = append(out, e)
		}
	}
	f.EntriesList = out
}

// Response is the Fetch Response object.
type Response struct {
	Status     float64
	StatusText string
	Ok         bool
	Url        string
	Headers    *Headers
	rawBody    io.ReadCloser
	body       *rt.AsyncGenerator[*rt.Bytes]
}

// ArrayBuffer reads the entire body as *rt.Bytes asynchronously.
func (r *Response) ArrayBuffer() *rt.Promise[*rt.Bytes] {
	return rt.Async(func() (*rt.Bytes, error) {
		if r.rawBody == nil {
			return rt.BytesFromSlice(nil, false), nil
		}
		defer r.rawBody.Close()
		b, err := io.ReadAll(r.rawBody)
		if err != nil {
			return nil, err
		}
		return rt.BytesFromSlice(b, false), nil
	})
}

// Text reads the entire body as UTF-8 text asynchronously.
func (r *Response) Text() *rt.Promise[string] {
	return rt.Async(func() (string, error) {
		if r.rawBody == nil {
			return "", nil
		}
		defer r.rawBody.Close()
		b, err := io.ReadAll(r.rawBody)
		if err != nil {
			return "", err
		}
		return string(b), nil
	})
}

// Json reads and parses the body as JSON asynchronously.
func (r *Response) Json() *rt.Promise[rt.Value] {
	return rt.RunAsync(func() rt.Value {
		txt := rt.Await(r.Text())
		return rt.JSONParse(txt)
	})
}

// Bytes reads the entire body as *rt.Bytes asynchronously.
func (r *Response) Bytes() *rt.Promise[*rt.Bytes] {
	return rt.Async(func() (*rt.Bytes, error) {
		if r.rawBody == nil {
			return rt.BytesFromSlice(nil, false), nil
		}
		defer r.rawBody.Close()
		b, err := io.ReadAll(r.rawBody)
		if err != nil {
			return nil, err
		}
		return rt.BytesFromSlice(b, false), nil
	})
}

// BodyStream yields response body chunks as an AsyncGenerator[*rt.Bytes],
// suitable for SSE streaming and `for await (const chunk of res.body)`.
func (r *Response) BodyStream() *rt.AsyncGenerator[*rt.Bytes] {
	// response.body is one stream however often it is read.
	if r.body == nil {
		r.body = r.newBodyStream()
	}
	return r.body
}

func (r *Response) newBodyStream() *rt.AsyncGenerator[*rt.Bytes] {
	return rt.NewAsyncGenerator(func(yield func(*rt.Bytes)) {
		if r.rawBody == nil {
			return
		}
		defer r.rawBody.Close()
		for {
			chunk := rt.Await(rt.Async(func() (*rt.Bytes, error) {
				buf := make([]byte, 4096)
				n, err := r.rawBody.Read(buf)
				if n > 0 {
					return rt.BytesFromSlice(buf[:n], false), nil
				}
				if err == io.EOF {
					return nil, nil
				}
				return nil, err
			}))
			if chunk == nil {
				return
			}
			yield(chunk)
		}
	})
}

// Fetch performs an HTTP request off the JS event loop via rt.Async.
func Fetch(rawURL string, init ...rt.Value) *rt.Promise[*Response] {
	if f := rt.GlobalThis.Get("fetch"); rt.TypeOf(f) == "function" {
		// globalThis.fetch replaced (a test's vi.stubGlobal("fetch", ...)).
		args := append([]rt.Value{rawURL}, init...)
		return rt.RunAsync(func() *Response {
			return rt.As[*Response](rt.AwaitValue(rt.CallDynamic(f, args...)))
		})
	}
	method := "GET"
	ctx := context.Background()
	hdr := http.Header{}
	var bodyBytes []byte
	redirect := "follow"

	if len(init) > 0 && !rt.IsNullish(init[0]) {
		opt := init[0]
		if r := rt.GetProp(opt, "redirect"); !rt.IsNullish(r) {
			redirect = rt.ToString(r)
		}
		if m := rt.GetProp(opt, "method"); !rt.IsNullish(m) {
			method = strings.ToUpper(rt.ToString(m))
		}
		if sig, ok := rt.GetProp(opt, "signal").(*rt.AbortSignal); ok && sig != nil {
			ctx = sig.Context()
		}
		if h := rt.GetProp(opt, "headers"); !rt.IsNullish(h) {
			if hs, ok := h.(*Headers); ok {
				for k, vs := range hs.h {
					for _, v := range vs {
						hdr.Add(k, v)
					}
				}
			} else {
				for _, k := range rt.ObjectKeys(h).Items {
					hdr.Set(k, rt.ToString(rt.GetProp(h, k)))
				}
			}
		}
		if b := rt.GetProp(opt, "body"); !rt.IsNullish(b) {
			switch x := b.(type) {
			case string:
				bodyBytes = []byte(x)
			case *rt.Bytes:
				bodyBytes = append([]byte(nil), x.Data...)
			default:
				bodyBytes = []byte(rt.ToString(b))
			}
		}
	}

	return rt.Async(func() (*Response, error) {
		var bodyReader io.Reader
		if len(bodyBytes) > 0 {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
		if err != nil {
			return nil, err
		}
		req.Header = hdr
		client := defaultClient
		switch redirect {
		case "manual":
			client = noRedirectClient
		case "error":
			client = errorRedirectClient
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		return &Response{
			Status:     float64(resp.StatusCode),
			StatusText: http.StatusText(resp.StatusCode),
			Ok:         resp.StatusCode >= 200 && resp.StatusCode < 300,
			Url:        resp.Request.URL.String(),
			Headers:    &Headers{h: resp.Header},
			rawBody:    resp.Body,
		}, nil
	})
}

// ToHTTPResponse is r as a *http.Response, for Go code that reads a
// response a JS fetch function returned (an SDK given a custom fetch).
func (r *Response) ToHTTPResponse() *http.Response {
	body := r.rawBody
	if body == nil {
		body = io.NopCloser(bytes.NewReader(nil))
	}
	h := http.Header{}
	if r.Headers != nil {
		h = r.Headers.h.Clone()
	}
	return &http.Response{StatusCode: int(r.Status), Status: r.StatusText, Header: h, Body: body}
}
