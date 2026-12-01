// Package nodehttp implements Node.js node:http server/client helpers.
// Kept in its own package so net/http is only linked when imported.
package nodehttp

import (
	"context"
	"fmt"
	"net"
	"net/http"

	"scriptgo/rt"
	node_events "scriptgo/rt/node/events"
)

// IncomingMessage models Node's http.IncomingMessage for server request handlers.
type IncomingMessage struct {
	Method  rt.Opt[string]
	Url     rt.Opt[string]
	Headers *rt.Object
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
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hdrs := rt.NewObject()
			for k, vs := range r.Header {
				if len(vs) > 0 {
					hdrs.Put(k, vs[0])
				}
			}
			reqObj := &IncomingMessage{
				Method:  rt.Some(r.Method),
				Url:     rt.Some(r.URL.RequestURI()),
				Headers: hdrs,
			}
			resObj := &ServerResponse{w: w}
			if handler != nil {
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
			}
		}),
	}
	return s
}

type ServerResponse struct {
	w          http.ResponseWriter
	statusCode int
}

func (r *ServerResponse) WriteHead(code float64, headers ...rt.Value) *ServerResponse {
	if len(headers) > 0 && !rt.IsNullish(headers[0]) {
		for _, k := range rt.ObjectKeys(headers[0]).Items {
			r.w.Header().Set(k, rt.ToString(rt.GetProp(headers[0], k)))
		}
	}
	r.statusCode = int(code)
	r.w.WriteHeader(r.statusCode)
	return r
}

func (r *ServerResponse) End(body ...rt.Value) *ServerResponse {
	if len(body) > 0 && !rt.IsNullish(body[0]) {
		switch x := body[0].(type) {
		case string:
			_, _ = r.w.Write([]byte(x))
		case *rt.Bytes:
			_, _ = r.w.Write(x.Data)
		default:
			_, _ = r.w.Write([]byte(rt.ToString(body[0])))
		}
	}
	return r
}

func (r *ServerResponse) SetHeader(name string, val rt.Value) *ServerResponse {
	r.w.Header().Set(name, rt.ToString(val))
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
		s.Emit("error", rt.ErrorFromGo(err))
		return s
	}
	s.listener = ln
	s.Addr = ln.Addr().String()
	s.Port = float64(ln.Addr().(*net.TCPAddr).Port)
	go func() { _ = s.srv.Serve(ln) }()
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
	var errVal rt.Value = rt.Undefined
	if s.srv != nil {
		if err := s.srv.Shutdown(context.Background()); err != nil {
			errVal = rt.ErrorFromGo(err)
		}
	}
	if len(cb) > 0 && cb[0] != nil && cb[0] != rt.Undefined {
		rt.QueueMicrotask(func() { rt.CallDynamic(cb[0], errVal) })
	}
	return s
}

func (s *Server) CloseAllConnections() {
	if s.srv != nil {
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
