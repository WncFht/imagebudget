package gateway

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/WncFht/imagebudget"
	"github.com/gorilla/websocket"
)

func wsURL(s string) string {
	return "ws" + strings.TrimPrefix(s, "http") + "/v1/responses?client=probe"
}

func TestSocketBridge(t *testing.T) {
	var attempts atomic.Int32
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		if r.URL.RequestURI() != "/api/v1/responses?client=probe" || r.Header.Get("X-Codex-Turn-State") != "probe" {
			t.Error("route mismatch")
		}
		up := websocket.Upgrader{}
		conn, e := up.Upgrade(w, r, http.Header{"X-Codex-Turn-State": {"next"}})
		if e != nil {
			return
		}
		defer conn.Close()
		for {
			k, b, e := conn.ReadMessage()
			if e != nil {
				return
			}
			if string(b) == "close" {
				conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1000, "finished"), time.Now().Add(time.Second))
				return
			}
			if conn.WriteMessage(k, b) != nil {
				return
			}
		}
	}))
	defer echo.Close()
	h, err := New(Options{Upstream: echo.URL + "/api/v1", Budget: 1 << 20, WebSocket: true, CacheBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(h)
	defer gateway.Close()
	data := toolImage(t)
	expected, s, err := imagebudget.New(false, 0).Transform(context.Background(), data)
	if err != nil || s.Changed != 1 {
		t.Fatal("fixture")
	}
	for n := 1; n <= 2; n++ {
		dial := websocket.Dialer{WriteBufferSize: 1024, HandshakeTimeout: 3 * time.Second}
		ws, res, e := dial.Dial(wsURL(gateway.URL), http.Header{"X-Codex-Turn-State": {"probe"}})
		if e != nil {
			t.Fatal(e)
		}
		if res.Header.Get("X-Codex-Turn-State") != "next" {
			t.Fatal("handshake metadata lost")
		}
		defer ws.Close()
		ws.SetReadDeadline(time.Now().Add(10 * time.Second))
		send := func(k int, req, want []byte) {
			// Force fragmentation on large requests.
			writer, err := ws.NextWriter(k)
			if err != nil {
				t.Fatal(err)
			}
			for len(req) > 0 {
				sz := min(len(req), 700)
				if _, err = writer.Write(req[:sz]); err != nil {
					t.Fatal(err)
				}
				req = req[sz:]
			}
			if err = writer.Close(); err != nil {
				t.Fatal(err)
			}
			got, out, e := ws.ReadMessage()
			if e != nil || got != k || !bytes.Equal(out, want) {
				t.Fatalf("unexpected reply: kind=%d bytes=%d err=%v", got, len(out), e)
			}
		}
		warm := []byte(`{"type":"response.create","generate":false,"stream_id":"a","input":[]}`)
		send(1, warm, warm)
		for _, ev := range []string{"response.create", "response.append", "response.create"} {
			prefix := `{"type":"` + ev + `","stream_id":"b","previous_response_id":"resp_2",`
			send(1, append([]byte(prefix), data[1:]...), append([]byte(prefix), expected[1:]...))
		}
		for _, x := range []string{`{"type":"response.cancel","stream_id":"b"}`, `{"type":"response.completed","response":{"id":"resp_5"}}`, `{"type":"unknown","x":true}`} {
			send(1, []byte(x), []byte(x))
		}
		send(2, data, data)
		ws.WriteMessage(1, []byte("close"))
		_, _, e = ws.ReadMessage()
		if !websocket.IsCloseError(e, 1000) {
			t.Fatal(e)
		}
		if int(attempts.Load()) != n {
			t.Fatal("unexpected upstream reconnect")
		}
	}
}
func TestSocketHandshakeFailure(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Retry-After", "1"); w.WriteHeader(429) }))
	defer up.Close()
	for _, enabled := range []bool{false, true} {
		h, _ := New(Options{Upstream: up.URL, Budget: 100, WebSocket: enabled})
		gw := httptest.NewServer(h)
		_, resp, e := websocket.DefaultDialer.Dial(wsURL(gw.URL), nil)
		gw.Close()
		if e == nil || resp == nil {
			t.Fatal("handshake unexpectedly accepted")
		}
		resp.Body.Close()
		if enabled && (resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "1") || !enabled && resp.StatusCode != 400 {
			t.Fatal(resp.StatusCode)
		}
	}
}
