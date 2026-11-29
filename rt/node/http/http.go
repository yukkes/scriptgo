// Package nodehttp implements minimal Node.js node:http server/client helpers.
// Kept in its own package so net/http is only linked when imported.
package nodehttp

import (
	"context"
	"fmt"
	"net"
	"net/http"

	"scriptgo/rt"
)

// Server wraps Go's net/http.Server for lightweight local HTTP servers (e.g.,
// OAuth callbacks or mock servers in tests).
type Server struct {
	srv      *http.Server
	listener net.Listener
	Addr     string
	Port     float64
}

func CreateServer(handler func(req rt.Value, res rt.Value)) *Server {
	s := &Server{}
	s.srv = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqObj := rt.NewObject("method", r.Method, "url", r.URL.RequestURI())
			resObj := &ServerResponse{w: w}
			handler(reqObj, resObj)
		}),
	}
	return s
}

type ServerResponse struct {
	w          http.ResponseWriter
	statusCode int
}

func (r *ServerResponse) WriteHead(code float64, headers ...rt.Value) {
	if len(headers) > 0 && !rt.IsNullish(headers[0]) {
		for _, k := range rt.ObjectKeys(headers[0]).Items {
			r.w.Header().Set(k, rt.ToString(rt.GetProp(headers[0], k)))
		}
	}
	r.statusCode = int(code)
	r.w.WriteHeader(r.statusCode)
}

func (r *ServerResponse) End(body ...rt.Value) {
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
}

func (s *Server) Listen(port float64, cb ...func()) *Server {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", int(port)))
	rt.Must0(err)
	s.listener = ln
	s.Addr = ln.Addr().String()
	s.Port = float64(ln.Addr().(*net.TCPAddr).Port)
	go func() { _ = s.srv.Serve(ln) }()
	if len(cb) > 0 && cb[0] != nil {
		rt.QueueMicrotask(cb[0])
	}
	return s
}

func (s *Server) Close() {
	if s.srv != nil {
		_ = s.srv.Shutdown(context.Background())
	}
}
