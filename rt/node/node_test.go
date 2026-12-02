package nodetest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"scriptgo/rt"
	nodecp "scriptgo/rt/node/childprocess"
	nodecrypto "scriptgo/rt/node/crypto"
	nodeevents "scriptgo/rt/node/events"
	nodefetch "scriptgo/rt/node/fetch"
	nodefsp "scriptgo/rt/node/fspromises"
	nodehttp "scriptgo/rt/node/http"
	nodepath "scriptgo/rt/node/path"
	nodereadline "scriptgo/rt/node/readline"
	nodestream "scriptgo/rt/node/stream"
	nodetty "scriptgo/rt/node/tty"
	nodeurl "scriptgo/rt/node/url"
	nodezlib "scriptgo/rt/node/zlib"
)

func runLoop(fn func()) {
	rt.RunAsyncVoid(fn)
	rt.Drain()
}

func TestFetchJSONAndStreaming(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			if r.Header.Get("X-Test") != "yes" {
				w.WriteHeader(400)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"method":"` + r.Method + `"}`))
		case "/sse":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			for i := 1; i <= 3; i++ {
				_, _ = fmt.Fprintf(w, "data: chunk-%d\n\n", i)
				if flusher != nil {
					flusher.Flush()
				}
			}
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	var gotMethod string
	var gotSSE string
	runLoop(func() {
		// POST + Headers + JSON
		headers := nodefetch.NewHeaders(rt.NewObject("X-Test", "yes"))
		res := rt.Await(nodefetch.Fetch(srv.URL+"/json", rt.NewObject(
			"method", "POST",
			"headers", headers,
			"body", `{"hi":1}`,
		)))
		if !res.Ok || res.Status != 200 {
			t.Fatalf("unexpected status: %v %v", res.Status, res.Ok)
		}
		data := rt.Await(res.Json())
		gotMethod = rt.ToString(rt.GetProp(data, "method"))

		// Streaming SSE via BodyStream()
		sseRes := rt.Await(nodefetch.Fetch(srv.URL + "/sse"))
		gen := sseRes.BodyStream()
		var sb strings.Builder
		for {
			r := rt.Await(gen.Next())
			if r.Done {
				break
			}
			sb.Write(r.Value.Data)
		}
		gotSSE = sb.String()
	})
	if gotMethod != "POST" {
		t.Fatalf("expected POST, got %q", gotMethod)
	}
	if !strings.Contains(gotSSE, "data: chunk-1") || !strings.Contains(gotSSE, "data: chunk-3") {
		t.Fatalf("unexpected SSE body: %q", gotSSE)
	}
}

func TestFetchAbort(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()

	var rejected bool
	runLoop(func() {
		ac := rt.NewAbortController()
		p := nodefetch.Fetch(srv.URL, rt.NewObject("signal", ac.Signal))
		<-started
		ac.Abort("cancelled")
		func() {
			defer func() {
				if r := recover(); r != nil {
					rejected = true
				}
			}()
			rt.Await(p)
		}()
	})
	if !rejected {
		t.Fatal("expected aborted fetch to reject")
	}
}

func TestStreamReadlineTTYAndHTTP(t *testing.T) {
	// PassThrough stream
	var chunks []string
	runLoop(func() {
		pt := nodestream.NewPassThrough()
		pt.Write("a")
		pt.Write("b")
		pt.End("c")
		g := pt.Chunks()
		for {
			r := rt.Await(g.Next())
			if r.Done {
				break
			}
			chunks = append(chunks, rt.ToString(r.Value))
		}
	})
	if strings.Join(chunks, ",") != "a,b,c" {
		t.Fatalf("unexpected chunks: %v", chunks)
	}

	// Readline
	var lines []string
	runLoop(func() {
		rl := nodereadline.CreateInterface(rt.NewObject("input", strings.NewReader("one\ntwo\nthree\n")))
		g := rl.Lines()
		for {
			r := rt.Await(g.Next())
			if r.Done {
				break
			}
			lines = append(lines, r.Value)
		}
	})
	if strings.Join(lines, "|") != "one|two|three" {
		t.Fatalf("unexpected lines: %v", lines)
	}

	// TTY check (should not panic)
	_ = nodetty.Isatty(1)

	// node:http server + fetch
	srv := nodehttp.CreateServer(func(req, res rt.Value) {
		r := res.(*nodehttp.ServerResponse)
		r.WriteHead(200, rt.NewObject("Content-Type", "text/plain"))
		r.End("hello from node:http")
	})
	var body string
	runLoop(func() {
		srv.Listen(0)
		if srv.Addr == "" {
			t.Fatal("expected bound listen addr")
		}
		res := rt.Await(nodefetch.Fetch("http://" + srv.Addr + "/"))
		body = rt.Await(res.Text())
		// A listening server keeps the loop alive, as in Node.
		srv.Close()
	})
	if body != "hello from node:http" {
		t.Fatalf("unexpected http body: %q", body)
	}
}

func TestChildProcessFSAndMisc(t *testing.T) {
	// Async execFile
	var out string
	runLoop(func() {
		res := rt.Await(nodecp.ExecFileAsync("echo", rt.FromSlice([]string{"ok"})))
		out = strings.TrimSpace(rt.ToString(res.Stdout))
	})
	if out != "ok" {
		t.Fatalf("expected ok, got %q", out)
	}

	// fspromises Stat error rejects cleanly (does not panic)
	var statRejected bool
	runLoop(func() {
		func() {
			defer func() {
				if recover() != nil {
					statRejected = true
				}
			}()
			rt.Await(nodefsp.Stat("/nonexistent-scriptgo-path-xyz"))
		}()
	})
	if !statRejected {
		t.Fatal("expected fspromises.Stat on missing file to reject")
	}

	// Basic sanity on path, url, events, crypto, zlib
	p := nodepath.Parse("/a/b/c.txt")
	if p.Base != "c.txt" || p.Ext != ".txt" {
		t.Fatalf("unexpected parsed path: %+v", p)
	}
	u := nodeurl.NewURL("/x?a=1", "https://example.com")
	if u.Pathname != "/x" || u.Search != "?a=1" {
		t.Fatalf("unexpected url: %+v", u)
	}
	ee := nodeevents.NewEventEmitter()
	called := 0
	ee.On("tick", func(n float64) { called += int(n) })
	ee.Emit("tick", float64(5))
	if called != 5 {
		t.Fatalf("expected called=5, got %d", called)
	}
	h := nodecrypto.CreateHash("sha256").Update("abc").Digest("hex")
	if h != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("unexpected sha256: %v", h)
	}
	gz := nodezlib.GzipSync("hello zlib")
	if string(nodezlib.GunzipSync(gz).Data) != "hello zlib" {
		t.Fatal("zlib roundtrip failed")
	}
}
