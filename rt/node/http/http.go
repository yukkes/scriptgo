// Package nodehttp implements Node.js node:http server/client helpers.
// Kept in its own package so net/http is only linked when imported.
package nodehttp

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"

	"scriptgo/rt"
	node_events "scriptgo/rt/node/events"
)

// IncomingMessage models Node's http.IncomingMessage for server request handlers.
type IncomingMessage struct {
	*node_events.EventEmitter
	Method  rt.Opt[string]
	Url     rt.Opt[string]
	Headers *rt.Object
	body    []byte
}

// AsyncIteratorDyn makes the request a readable stream for for await: its
// body, in one chunk.
func (m *IncomingMessage) AsyncIteratorDyn() rt.DynIter {
	body := m.body
	return rt.NewAsyncGenerator[rt.Value](func(yield func(rt.Value)) {
		if len(body) > 0 {
			yield(rt.BytesFromSlice(body, false))
		}
	})
}

func (m *IncomingMessage) GetField(name string) (rt.Value, bool) {
	switch name {
	case "method":
		return m.Method.OptValue(), true
	case "url":
		return m.Url.OptValue(), true
	case "headers":
		return m.Headers, true
	}
	return nil, false
}
func (m *IncomingMessage) SetField(string, rt.Value) bool { return false }

// Server wraps Go's net/http.Server for lightweight local HTTP servers (e.g.,
// OAuth callbacks or mock servers in tests).
type Server struct {
	*node_events.EventEmitter
	srv      *http.Server
	listener net.Listener
	Addr     string
	Port     float64
	// writing counts the responses ended on the JS thread and not yet
	// written by their request goroutine: closing connections waits for
	// them, as Node's end() has written the response already.
	writing sync.WaitGroup
}

func CreateServer(args ...rt.Value) *Server {
	var handler rt.Value
	for _, a := range args {
		if a != nil && a != rt.Undefined && a != rt.Null {
			if _, ok := a.(*rt.Object); !ok {
				handler = a
			}
		}
	}
	s := &Server{EventEmitter: node_events.NewEventEmitter()}
	s.srv = &http.Server{
		// Each request is handled on the JS thread; this goroutine writes
		// the response once the handler ends it (res.end()).
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			resObj := &ServerResponse{w: w, header: http.Header{}, done: make(chan struct{}), server: s}
			rt.Post(func() {
				hdrs := rt.NewObject()
				for k, vs := range r.Header {
					if len(vs) > 0 {
						hdrs.Put(strings.ToLower(k), vs[0])
					}
				}
				reqObj := &IncomingMessage{
					EventEmitter: node_events.NewEventEmitter(),
					Method:       rt.Some(r.Method),
					Url:          rt.Some(r.URL.RequestURI()),
					Headers:      hdrs,
					body:         body,
				}
				if handler != nil {
					rt.Try(func() {
						switch fn := handler.(type) {
						case func(rt.Value, rt.Value):
							fn(reqObj, resObj)
						case func(*IncomingMessage, *ServerResponse):
							fn(reqObj, resObj)
						case func(*IncomingMessage, *ServerResponse) rt.Value:
							fn(reqObj, resObj)
						default:
							rt.CallDynamic(handler, reqObj, resObj)
						}
					}, func(e rt.Value) {
						rt.ErrorLog("Uncaught", rt.Inspect(e))
						resObj.fail()
					}, nil)
				}
				// The body arrives after the handler subscribed to it.
				rt.SetImmediate(func() {
					if len(body) > 0 {
						reqObj.Emit("data", rt.BytesFromSlice(body, false))
					}
					reqObj.Emit("end")
				})
			})
			<-resObj.done
			if resObj.failed {
				panic(http.ErrAbortHandler)
			}
			for k, vs := range resObj.header {
				w.Header()[k] = vs
			}
			if resObj.statusCode == 0 {
				resObj.statusCode = 200
			}
			w.WriteHeader(resObj.statusCode)
			_, _ = w.Write(resObj.body)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			s.writing.Done()
		}),
	}
	return s
}

// ServerResponse collects the response on the JS thread; the request's
// goroutine writes it when end() is called.
type ServerResponse struct {
	w          http.ResponseWriter
	header     http.Header
	statusCode int
	body       []byte
	done       chan struct{}
	ended      bool
	failed     bool
	server     *Server
}

func (r *ServerResponse) WriteHead(code float64, headers ...rt.Value) *ServerResponse {
	if len(headers) > 0 && !rt.IsNullish(headers[0]) {
		for _, k := range rt.ObjectKeys(headers[0]).Items {
			r.header.Set(k, rt.ToString(rt.GetProp(headers[0], k)))
		}
	}
	r.statusCode = int(code)
	return r
}

// Write is res.write(chunk).
func (r *ServerResponse) Write(chunk rt.Value) bool {
	switch x := chunk.(type) {
	case string:
		r.body = append(r.body, x...)
	case *rt.Bytes:
		r.body = append(r.body, x.Data...)
	default:
		r.body = append(r.body, rt.ToString(chunk)...)
	}
	return true
}

func (r *ServerResponse) End(body ...rt.Value) *ServerResponse {
	if r.ended {
		return r
	}
	if len(body) > 0 && !rt.IsNullish(body[0]) {
		if _, isFn := body[0].(string); isFn || rt.TypeOf(body[0]) != "function" {
			r.Write(body[0])
		}
	}
	r.ended = true
	if r.server != nil {
		r.server.writing.Add(1)
	}
	close(r.done)
	return r
}

func (r *ServerResponse) fail() {
	if !r.ended {
		r.ended, r.failed = true, true
		close(r.done)
	}
}

func (r *ServerResponse) SetHeader(name string, val rt.Value) *ServerResponse {
	r.header.Set(name, rt.ToString(val))
	return r
}

// Listen supports Node's `server.listen(port, host?, cb?)` overloads.
func (s *Server) Listen(args ...rt.Value) *Server {
	port := 0
	host := "127.0.0.1"
	var cb rt.Value
	for i, a := range args {
		if a == nil || a == rt.Undefined || a == rt.Null {
			continue
		}
		switch v := a.(type) {
		case float64:
			if i == 0 {
				port = int(v)
			}
		case int:
			if i == 0 {
				port = v
			}
		case string:
			host = v
		default:
			cb = a
		}
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, port))
	if err != nil {
		s.Emit("error", rt.ListenError(err, host, float64(port)))
		return s
	}
	s.listener = ln
	s.Addr = ln.Addr().String()
	s.Port = float64(ln.Addr().(*net.TCPAddr).Port)
	go func() { _ = s.srv.Serve(ln) }()
	// A listening server keeps the process alive until closed.
	rt.RefHandle()
	s.Emit("listening")
	if cb != nil {
		rt.QueueMicrotask(func() { rt.CallDynamic(cb) })
	}
	return s
}

func (s *Server) Address() rt.Value {
	if s.listener == nil {
		return rt.Null
	}
	tcpAddr, ok := s.listener.Addr().(*net.TCPAddr)
	if !ok {
		return s.Addr
	}
	return rt.NewObject(
		"address", tcpAddr.IP.String(),
		"family", "IPv4",
		"port", float64(tcpAddr.Port),
	)
}

func (s *Server) Close(cb ...rt.Value) *Server {
	var fn rt.Value
	if len(cb) > 0 && cb[0] != nil && cb[0] != rt.Undefined {
		fn = cb[0]
	}
	if s.listener == nil {
		if fn != nil {
			rt.QueueMicrotask(func() { rt.CallDynamic(fn, rt.NewError("Server is not running.")) })
		}
		return s
	}
	s.listener = nil
	// Shutdown waits for requests in flight, which may wait for the JS
	// thread: it runs off it, and the callback is posted back.
	go func() {
		_ = s.srv.Shutdown(context.Background())
		rt.Post(func() {
			rt.UnrefHandle()
			s.Emit("close")
			if fn != nil {
				rt.CallDynamic(fn)
			}
		})
	}()
	return s
}

func (s *Server) CloseAllConnections() {
	if s.srv != nil {
		s.writing.Wait()
		_ = s.srv.Close()
	}
}

// Agent is http.Agent / https.Agent: connection options handed to requests.
// Proxy agents from adapters embed it so fetch can use their transport.
type Agent struct {
	Options rt.Value
	// Transport, when set, is the round tripper requests through this agent
	// use (an adapter's proxy agent sets it).
	Transport any
}

// NewAgent is new Agent(options?).
func NewAgent(opts ...rt.Value) *Agent {
	a := &Agent{Options: rt.Undefined}
	if len(opts) > 0 {
		a.Options = opts[0]
	}
	return a
}

func (r *ServerResponse) GetField(name string) (rt.Value, bool) {
	switch name {
	case "statusCode":
		if r.statusCode == 0 {
			return 200.0, true
		}
		return float64(r.statusCode), true
	case "headersSent", "writableEnded", "finished":
		return r.ended, true
	}
	return nil, false
}

func (r *ServerResponse) SetField(name string, v rt.Value) bool {
	if name == "statusCode" {
		r.statusCode = int(rt.ToNumber(v))
		return true
	}
	return false
}

func (r *ServerResponse) HasMethod(name string) bool {
	switch name {
	case "writeHead", "end", "setHeader", "write", "getHeader", "removeHeader":
		return true
	}
	return false
}

func (r *ServerResponse) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	arg := func(i int) rt.Value {
		if i < len(args) {
			return args[i]
		}
		return rt.Undefined
	}
	switch name {
	case "writeHead":
		// writeHead(status, statusMessage?, headers?)
		hdrs := arg(1)
		if _, ok := hdrs.(string); ok {
			hdrs = arg(2)
		}
		return r.WriteHead(rt.ToNumber(arg(0)), hdrs), true
	case "end":
		return r.End(args...), true
	case "setHeader":
		return r.SetHeader(rt.ToString(arg(0)), arg(1)), true
	case "write":
		return r.Write(arg(0)), true
	case "getHeader":
		if v := r.header.Get(rt.ToString(arg(0))); v != "" {
			return v, true
		}
		return rt.Undefined, true
	case "removeHeader":
		r.header.Del(rt.ToString(arg(0)))
		return rt.Undefined, true
	}
	return nil, false
}
