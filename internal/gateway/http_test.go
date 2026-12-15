package gateway

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func toolImage(t *testing.T) []byte {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, 560, 560))
	rand.New(rand.NewSource(88)).Read(m.Pix)
	for i := 3; i < len(m.Pix); i += 4 {
		m.Pix[i] = 255
		m.Pix[i-2] = m.Pix[i-3]
		m.Pix[i-1] = m.Pix[i-3]
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return []byte(fmt.Sprintf(`{"input":[{"type":"custom_tool_call_output","call_id":"abc","output":[{"type":"input_image","image_url":"data:image/png;base64,%s"}]}]}`, base64.StdEncoding.EncodeToString(b.Bytes())))
}
func TestForward(t *testing.T) {
	b := toolImage(t)
	for _, tc := range []struct {
		name, enc        string
		observe, changed bool
		limit            int
	}{
		{"plain", "", false, true, 600000}, {"gzip", "gzip", false, true, 600000}, {"zstd", "zstd", false, true, 600000}, {"observation", "zstd", true, false, 600000}, {"impossible", "", false, true, 100}, {"small", "", false, true, len(b)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire, e := encode(b, tc.enc)
			if e != nil {
				t.Fatal(e)
			}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil || r.URL.RequestURI() != "/edge/v1/responses?mode=test" || r.ContentLength != int64(len(raw)) || r.Header.Get("Content-Encoding") != tc.enc {
					t.Error("metadata")
				}
				decoded, err := decode(raw, tc.enc)
				if err != nil || !bytes.Contains(decoded, []byte(`"call_id":"abc"`)) {
					t.Error("metadata lost")
				}
				if tc.changed {
					if !bytes.Contains(decoded, []byte("data:image/jpeg;")) {
						t.Error("rewrite failed")
					}
				} else if !bytes.Equal(raw, wire) {
					t.Error("unexpected change")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: ok\n\n")
			}))
			defer upstream.Close()
			h, err := New(Options{Upstream: upstream.URL + "/edge/v1/", Budget: tc.limit, Observe: tc.observe})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("POST", "/v1/responses?mode=test", bytes.NewReader(wire))
			r.Header.Set("Content-Encoding", tc.enc)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 200 || w.Body.String() != "data: ok\n\n" {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}
func TestStreaming(t *testing.T) {
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: 1\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer up.Close()
	h, err := New(Options{Upstream: up.URL, Budget: 100})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	defer close(release)
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Post(server.URL+"/v1/responses", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b := make([]byte, 9)
	if _, e := io.ReadFull(resp.Body, b); e != nil || string(b) != "data: 1\n\n" {
		t.Fatal("buffered stream", e)
	}
}
func TestEndpoints(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) }))
	defer upstream.Close()
	h, err := New(Options{Upstream: upstream.URL, Budget: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path string
		code         int
	}{{"GET", "/healthz", 204}, {"GET", "/v1/models", 429}, {"GET", "/else", 404}, {"POST", "/v1/responses/compact", 429}} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("%s got %d", tc.path, w.Code)
		}
	}
}

func TestConcurrentStableReplay(t *testing.T) {
	b := toolImage(t)
	var mu sync.Mutex
	var ref []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if !bytes.Contains(raw, []byte("image/jpeg")) {
			t.Error("expected deterministic optimization")
		}
		mu.Lock()
		defer mu.Unlock()
		if ref == nil {
			ref = raw
		} else if !bytes.Equal(ref, raw) {
			t.Error("drift")
		}
	}))
	defer upstream.Close()
	h, e := New(Options{Budget: 1024, CacheBytes: 1 << 20, Upstream: upstream.URL})
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan int, 6)
	for i := 0; i < 6; i++ {
		go func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(b)))
			done <- w.Code
		}()
	}
	for i := 0; i < 6; i++ {
		if <-done != 200 {
			t.Error("bad status")
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if !strings.Contains(w.Header().Get("ImageBudget-Stats"), "requests=6 rewrites=6 local_hits=5") {
		t.Fatal(w.Header())
	}
}
