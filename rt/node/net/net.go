// Package nodenet implements Node.js node:net (TCP/Unix Socket, Server, isIP).
package nodenet

import (
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"scriptgo/rt"
	"scriptgo/rt/node/events"
)

// IsIP implements net.isIP(input): 4 for IPv4, 6 for IPv6, 0 otherwise.
func IsIP(input string) float64 {
	ip := net.ParseIP(input)
	if ip == nil {
		return 0
	}
	for i := 0; i < len(input); i++ {
		if input[i] == ':' {
			return 6
		}
	}
	if ip.To4() != nil {
		return 4
	}
	return 6
}

// IsIPv4 implements net.isIPv4(input).
func IsIPv4(input string) bool { return IsIP(input) == 4 }

// IsIPv6 implements net.isIPv6(input).
func IsIPv6(input string) bool { return IsIP(input) == 6 }

// Socket implements a Node.js net.Socket over a Go net.Conn.
type Socket struct {
	events.EventEmitter
	mu        sync.Mutex
	conn      net.Conn
	destroyed bool
	refed     bool
	encoding  string
}

// NewSocket constructs an unconnected net.Socket.
func NewSocket(_ ...rt.Value) *Socket { return &Socket{} }

func (s *Socket) holdRef() {
	s.mu.Lock()
	need := !s.refed
	s.refed = true
	s.mu.Unlock()
	if need {
		rt.RefHandle()
	}
}

func (s *Socket) releaseRef() {
	s.mu.Lock()
	need := s.refed
	s.refed = false
	s.mu.Unlock()
	if need {
		rt.UnrefHandle()
	}
}

func newConnectedSocket(c net.Conn) *Socket {
	s := &Socket{conn: c}
	s.holdRef()
	go s.readLoop(c)
	return s
}

func (s *Socket) readLoop(c net.Conn) {
	buf := make([]byte, 32*1024)
	for {
		n, err := c.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			rt.Post(func() {
				s.mu.Lock()
				enc := s.encoding
				s.mu.Unlock()
				b := rt.BytesFromSlice(chunk, true)
				if enc != "" {
					s.Emit("data", b.ToString(enc))
				} else {
					s.Emit("data", b)
				}
			})
		}
		if err != nil {
			hadErr := err != io.EOF && !s.isDestroyed()
			rt.Post(func() {
				if hadErr {
					s.Emit("error", rt.ErrorFromGo(err))
				}
				s.Emit("end")
				s.mu.Lock()
				s.destroyed = true
				s.mu.Unlock()
				s.releaseRef()
				s.Emit("close", hadErr)
			})
			return
		}
	}
}

func (s *Socket) isDestroyed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.destroyed
}

// Connect dials a TCP or Unix endpoint and attaches the connection.
func (s *Socket) Connect(args ...rt.Value) *Socket {
	network, addr, cb := parseConnectArgs(args)
	if cb != nil {
		s.Once("connect", cb)
	}
	s.holdRef()
	go func() {
		c, err := net.Dial(network, addr)
		if err != nil {
			rt.Post(func() {
				s.mu.Lock()
				s.destroyed = true
				s.mu.Unlock()
				s.releaseRef()
				s.Emit("error", rt.ErrorFromGo(err))
				s.Emit("close", true)
			})
			return
		}
		s.mu.Lock()
		if s.destroyed {
			s.mu.Unlock()
			_ = c.Close()
			rt.Post(func() { s.releaseRef() })
			return
		}
		s.conn = c
		s.mu.Unlock()
		rt.Post(func() { s.Emit("connect") })
		s.readLoop(c)
	}()
	return s
}

func parseConnectArgs(args []rt.Value) (network, addr string, cb rt.Value) {
	if len(args) == 0 {
		return "tcp", "127.0.0.1:0", nil
	}
	if rt.TypeOf(args[len(args)-1]) == "function" {
		cb = args[len(args)-1]
		args = args[:len(args)-1]
	}
	if len(args) == 0 {
		return "tcp", "127.0.0.1:0", cb
	}
	switch v := args[0].(type) {
	case float64:
		host := "127.0.0.1"
		if len(args) > 1 && !rt.IsNullish(args[1]) {
			host = rt.ToString(args[1])
		}
		return "tcp", net.JoinHostPort(host, strconv.Itoa(int(v))), cb
	case string:
		return "unix", v, cb
	default:
		if p := rt.GetProp(v, "path"); !rt.IsNullish(p) {
			return "unix", rt.ToString(p), cb
		}
		host := "127.0.0.1"
		if h := rt.GetProp(v, "host"); !rt.IsNullish(h) {
			host = rt.ToString(h)
		}
		port := int(rt.ToNumber(rt.GetProp(v, "port")))
		return "tcp", net.JoinHostPort(host, strconv.Itoa(port)), cb
	}
}

// Write writes string or *rt.Bytes data to the socket.
func (s *Socket) Write(data rt.Value, rest ...rt.Value) bool {
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c == nil {
		return false
	}
	var raw []byte
	if b, ok := data.(*rt.Bytes); ok {
		raw = b.Data
	} else {
		raw = []byte(rt.ToString(data))
	}
	_, err := c.Write(raw)
	for _, a := range rest {
		if rt.TypeOf(a) == "function" {
			if err != nil {
				rt.CallDynamic(a, rt.ErrorFromGo(err))
			} else {
				rt.CallDynamic(a)
			}
			break
		}
	}
	if err != nil {
		s.Emit("error", rt.ErrorFromGo(err))
		return false
	}
	return true
}

// End optionally writes final data and closes the write side (or connection).
func (s *Socket) End(args ...rt.Value) *Socket {
	if len(args) > 0 && rt.TypeOf(args[0]) != "function" && !rt.IsNullish(args[0]) {
		s.Write(args[0], args[1:]...)
	}
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c != nil {
		if cw, ok := c.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = c.Close()
		}
	}
	for _, a := range args {
		if rt.TypeOf(a) == "function" {
			rt.CallDynamic(a)
			break
		}
	}
	return s
}

// Destroy closes the underlying connection immediately.
func (s *Socket) Destroy(_ ...rt.Value) *Socket {
	s.mu.Lock()
	s.destroyed = true
	c := s.conn
	s.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
	return s
}

func (s *Socket) SetEncoding(enc string) *Socket {
	s.mu.Lock()
	s.encoding = enc
	s.mu.Unlock()
	return s
}

func (s *Socket) SetNoDelay(noDelay ...rt.Value) *Socket {
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if tc, ok := c.(*net.TCPConn); ok {
		v := true
		if len(noDelay) > 0 {
			v = rt.Truthy(noDelay[0])
		}
		_ = tc.SetNoDelay(v)
	}
	return s
}

func (s *Socket) SetTimeout(ms float64, cb ...rt.Value) *Socket {
	if len(cb) > 0 && rt.TypeOf(cb[0]) == "function" {
		s.Once("timeout", cb[0])
	}
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c != nil {
		if ms <= 0 {
			_ = c.SetDeadline(time.Time{})
		} else {
			_ = c.SetDeadline(time.Now().Add(time.Duration(ms) * time.Millisecond))
		}
	}
	return s
}

func (s *Socket) GetField(name string) (rt.Value, bool) {
	s.mu.Lock()
	c := s.conn
	destroyed := s.destroyed
	s.mu.Unlock()
	switch name {
	case "destroyed":
		return destroyed, true
	case "remoteAddress":
		if c != nil {
			if ta, ok := c.RemoteAddr().(*net.TCPAddr); ok {
				return ta.IP.String(), true
			}
		}
		return rt.Undefined, true
	case "remotePort":
		if c != nil {
			if ta, ok := c.RemoteAddr().(*net.TCPAddr); ok {
				return float64(ta.Port), true
			}
		}
		return rt.Undefined, true
	case "localAddress":
		if c != nil {
			if ta, ok := c.LocalAddr().(*net.TCPAddr); ok {
				return ta.IP.String(), true
			}
		}
		return rt.Undefined, true
	case "localPort":
		if c != nil {
			if ta, ok := c.LocalAddr().(*net.TCPAddr); ok {
				return float64(ta.Port), true
			}
		}
		return rt.Undefined, true
	}
	return nil, false
}

func (*Socket) SetField(string, rt.Value) bool { return false }

func (s *Socket) HasMethod(name string) bool {
	switch name {
	case "connect", "write", "end", "destroy", "setEncoding", "setNoDelay", "setTimeout", "unref", "ref":
		return true
	}
	return s.EventEmitter.HasMethod(name)
}

func (s *Socket) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "connect":
		return s.Connect(args...), true
	case "write":
		if len(args) == 0 {
			return false, true
		}
		return s.Write(args[0], args[1:]...), true
	case "end":
		return s.End(args...), true
	case "destroy":
		return s.Destroy(args...), true
	case "setEncoding":
		if len(args) > 0 {
			return s.SetEncoding(rt.ToString(args[0])), true
		}
		return s, true
	case "setNoDelay":
		return s.SetNoDelay(args...), true
	case "setTimeout":
		if len(args) > 0 {
			return s.SetTimeout(rt.ToNumber(args[0]), args[1:]...), true
		}
		return s, true
	case "unref":
		s.releaseRef()
		return s, true
	case "ref":
		if !s.isDestroyed() {
			s.holdRef()
		}
		return s, true
	}
	return s.EventEmitter.CallMethod(name, args...)
}

// CreateConnection implements net.createConnection / net.connect.
func CreateConnection(args ...rt.Value) *Socket {
	return NewSocket().Connect(args...)
}

// Server implements a Node.js net.Server.
type Server struct {
	events.EventEmitter
	mu    sync.Mutex
	ln    net.Listener
	refed bool
}

// CreateServer implements net.createServer(options?, connectionListener?).
func CreateServer(args ...rt.Value) *Server {
	srv := &Server{}
	for _, a := range args {
		if rt.TypeOf(a) == "function" {
			srv.On("connection", a)
		}
	}
	return srv
}

func (srv *Server) holdRef() {
	srv.mu.Lock()
	need := !srv.refed
	srv.refed = true
	srv.mu.Unlock()
	if need {
		rt.RefHandle()
	}
}

func (srv *Server) releaseRef() {
	srv.mu.Lock()
	need := srv.refed
	srv.refed = false
	srv.mu.Unlock()
	if need {
		rt.UnrefHandle()
	}
}

// Listen starts accepting TCP or Unix connections.
func (srv *Server) Listen(args ...rt.Value) *Server {
	network, addr, cb := parseListenArgs(args)
	if cb != nil {
		srv.Once("listening", cb)
	}
	ln, err := net.Listen(network, addr)
	if err != nil {
		rt.Post(func() { srv.Emit("error", rt.ErrorFromGo(err)) })
		return srv
	}
	srv.mu.Lock()
	srv.ln = ln
	srv.mu.Unlock()
	srv.holdRef()
	rt.Post(func() { srv.Emit("listening") })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			rt.Post(func() {
				sock := newConnectedSocket(c)
				srv.Emit("connection", sock)
			})
		}
	}()
	return srv
}

func parseListenArgs(args []rt.Value) (network, addr string, cb rt.Value) {
	if len(args) > 0 && rt.TypeOf(args[len(args)-1]) == "function" {
		cb = args[len(args)-1]
		args = args[:len(args)-1]
	}
	if len(args) == 0 {
		return "tcp", "127.0.0.1:0", cb
	}
	switch v := args[0].(type) {
	case float64:
		host := "127.0.0.1"
		if len(args) > 1 && !rt.IsNullish(args[1]) && rt.TypeOf(args[1]) == "string" {
			host = rt.ToString(args[1])
		}
		return "tcp", net.JoinHostPort(host, strconv.Itoa(int(v))), cb
	case string:
		return "unix", v, cb
	default:
		if p := rt.GetProp(v, "path"); !rt.IsNullish(p) {
			return "unix", rt.ToString(p), cb
		}
		host := "127.0.0.1"
		if h := rt.GetProp(v, "host"); !rt.IsNullish(h) {
			host = rt.ToString(h)
		}
		port := int(rt.ToNumber(rt.GetProp(v, "port")))
		return "tcp", net.JoinHostPort(host, strconv.Itoa(port)), cb
	}
}

// Address implements server.address().
func (srv *Server) Address() rt.Value {
	srv.mu.Lock()
	ln := srv.ln
	srv.mu.Unlock()
	if ln == nil {
		return rt.Null
	}
	if ta, ok := ln.Addr().(*net.TCPAddr); ok {
		family := "IPv4"
		if ta.IP.To4() == nil {
			family = "IPv6"
		}
		return rt.NewObject("address", ta.IP.String(), "family", family, "port", float64(ta.Port))
	}
	return fmt.Sprint(ln.Addr())
}

// Close stops accepting new connections.
func (srv *Server) Close(cb ...rt.Value) *Server {
	srv.mu.Lock()
	ln := srv.ln
	srv.ln = nil
	srv.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	srv.releaseRef()
	if len(cb) > 0 && rt.TypeOf(cb[0]) == "function" {
		rt.Post(func() { rt.CallDynamic(cb[0]) })
	}
	rt.Post(func() { srv.Emit("close") })
	return srv
}

func (srv *Server) HasMethod(name string) bool {
	switch name {
	case "listen", "close", "address", "unref", "ref":
		return true
	}
	return srv.EventEmitter.HasMethod(name)
}

func (srv *Server) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "listen":
		return srv.Listen(args...), true
	case "close":
		return srv.Close(args...), true
	case "address":
		return srv.Address(), true
	case "unref":
		srv.releaseRef()
		return srv, true
	case "ref":
		srv.mu.Lock()
		open := srv.ln != nil
		srv.mu.Unlock()
		if open {
			srv.holdRef()
		}
		return srv, true
	}
	return srv.EventEmitter.CallMethod(name, args...)
}
