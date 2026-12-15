package gateway

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func socketFixture(t *testing.T, handle http.HandlerFunc) *httptest.Server {
	t.Helper()
	up := httptest.NewServer(handle)
	t.Cleanup(up.Close)
	h, e := New(Options{Upstream: up.URL + "/v1", Budget: 1 << 20, CacheBytes: 1 << 20, WebSocket: true})
	if e != nil {
		t.Fatal(e)
	}
	gw := httptest.NewServer(h)
	t.Cleanup(gw.Close)
	return gw
}
func connectFixture(t *testing.T, gw *httptest.Server) *websocket.Conn {
	t.Helper()
	d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	c, _, err := d.Dial(wsURL(gw.URL), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	return c
}
func TestSocketDropThenClientHTTPReplay(t *testing.T) {
	var upgrades, posts atomic.Int32
	wsBody := make(chan []byte, 1)
	gw := socketFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
			io.Copy(w, r.Body)
			return
		}
		upgrades.Add(1)
		up := websocket.Upgrader{}
		s, e := up.Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer s.Close()
		s.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, b, e := s.ReadMessage()
		if e != nil {
			return
		}
		wsBody <- b
		// Interrupt a partially streamed answer without a WebSocket close frame.
		s.WriteMessage(1, []byte(`{"type":"response.output_text.delta","delta":"part"}`))
	})
	c := connectFixture(t, gw)
	input := toolImage(t)
	prefix := []byte(`{"type":"response.create",`)
	if e := c.WriteMessage(1, append(bytes.Clone(prefix), input[1:]...)); e != nil {
		t.Fatal(e)
	}
	if _, part, e := c.ReadMessage(); e != nil || !bytes.Contains(part, []byte("delta")) {
		t.Fatal("missing partial output", e)
	}
	if _, _, e := c.ReadMessage(); e == nil {
		t.Fatal("expected disconnect")
	}
	if upgrades.Load() != 1 || posts.Load() != 0 {
		t.Fatal("proxy retried before explicit fallback")
	}
	client := http.Client{Timeout: 10 * time.Second}
	res, e := client.Post(gw.URL+"/v1/responses", "application/json", bytes.NewReader(input))
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	httpBody, e := io.ReadAll(res.Body)
	if e != nil || !bytes.Contains(httpBody, []byte("image/jpeg")) || !bytes.Equal(<-wsBody, append(prefix, httpBody[1:]...)) {
		t.Fatal("image or metadata drift on HTTP replay")
	}
	if upgrades.Load() != 1 || posts.Load() != 1 {
		t.Fatal("unexpected duplicate request")
	}
}

func TestSocketInterleavedCancel(t *testing.T) {
	a := `{"type":"response.create","stream_id":"a","input":"one"}`
	b := `{"type":"response.create","stream_id":"b","input":"two"}`
	cancel := `{"type":"response.cancel","stream_id":"a"}`
	ack := `{"type":"response.cancelled","stream_id":"a"}`
	delta := `{"type":"response.output_text.delta","stream_id":"b","delta":"partial"}`
	done := `{"type":"response.completed","stream_id":"b"}`
	gw := socketFixture(t, func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		s, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer s.Close()
		s.SetReadDeadline(time.Now().Add(8 * time.Second))
		for _, msg := range []string{a, b, cancel} {
			if msg == cancel {
				s.WriteMessage(1, []byte(delta))
			}
			_, x, e := s.ReadMessage()
			if e != nil || string(x) != msg {
				return
			}
		}
		s.WriteMessage(1, []byte(ack))
		s.WriteMessage(1, []byte(done))
	})
	c := connectFixture(t, gw)
	for _, req := range []string{a, b} {
		if err := c.WriteMessage(1, []byte(req)); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{delta, ack, done} {
		_, got, e := c.ReadMessage()
		if e != nil || string(got) != want {
			t.Fatalf("expected %s, got %s: %v", want, got, e)
		}
		if want == delta {
			if e = c.WriteMessage(1, []byte(cancel)); e != nil {
				t.Fatal(e)
			}
		}
	}
}
