// Package gateway adapts the image budget to a local Responses endpoint.
package gateway

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/WncFht/imagebudget"
	"github.com/klauspost/compress/zstd"
)

const MaxBody = 96 << 20

type Options struct {
	WebSocket       bool
	Upstream        string
	Budget          int
	IncludeOriginal bool
	CacheBytes      int
	Observe         bool
	Log             *log.Logger
}

func (o Options) ID() string {
	key := fmt.Sprintf("%s|%d|%t|%t|%d", o.Upstream, o.Budget, o.IncludeOriginal, o.Observe, o.CacheBytes)
	if o.WebSocket {
		key += "|ws"
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))[:24]
}

type counters struct{ requests, changed, hits, over atomic.Uint64 }

func New(o Options) (http.Handler, error) {
	u, err := url.Parse(o.Upstream)
	if err != nil || u.Opaque != "" || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || u.RawPath != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"))) {
		return nil, errors.New("provide a fixed HTTPS API base, or HTTP on loopback, without credentials, query or fragment")
	}
	if o.Budget <= 0 || o.Budget > MaxBody {
		return nil, errors.New("invalid budget")
	}
	if o.Log == nil {
		o.Log = log.New(io.Discard, "", 0)
	}
	engine := imagebudget.New(o.IncludeOriginal, o.CacheBytes)
	var counts counters
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DisableCompression = true
	tr.ResponseHeaderTimeout = 5 * time.Minute
	proxy := &httputil.ReverseProxy{
		Transport: tr, FlushInterval: -1, ErrorLog: log.New(io.Discard, "", 0),
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Path = strings.TrimPrefix(p.Out.URL.Path, "/v1")
			p.Out.URL.RawPath = ""
			p.SetURL(u)
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { http.Error(w, "upstream unavailable", 502) },
	}
	// Bound simultaneous buffering, releasing the slot before the SSE stream starts.
	slot := make(chan struct{}, 1)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" || r.URL.IsAbs() || r.URL.RawPath != "" {
			http.Error(w, "unsupported request", 400)
			return
		}
		if r.Header.Get("Upgrade") != "" {
			if o.WebSocket {
				wsBridge{*u, engine, o, slot, &counts}.serve(w, r)
				return
			}
			http.Error(w, "HTTP Responses only; disable WebSocket transport", 400)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/healthz":
			w.Header().Set("ImageBudget-Instance", o.ID())
			w.Header().Set("ImageBudget-Pid", fmt.Sprint(os.Getpid()))
			w.Header().Set("ImageBudget-Stats", fmt.Sprintf("requests=%d rewrites=%d local_hits=%d over_target=%d", counts.requests.Load(), counts.changed.Load(), counts.hits.Load(), counts.over.Load()))
			w.WriteHeader(204)
			return
		case (r.Method == "GET" || r.Method == "HEAD") && r.URL.Path == "/v1/models":
		case r.Method == "POST" && (r.URL.Path == "/v1/responses" || r.URL.Path == "/v1/responses/compact"):
			counts.requests.Add(1)
			if r.ContentLength < 0 || r.ContentLength >= imagebudget.MinURL || r.Header.Get("Content-Encoding") != "" {
				select {
				case slot <- struct{}{}:
				case <-r.Context().Done():
					return
				}
				ok := func() bool { defer func() { <-slot }(); return prepare(w, r, o, engine, &counts) }()
				if !ok {
					return
				}
			}
		default:
			http.NotFound(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	}), nil
}
func readLimited(rd io.Reader) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(rd, MaxBody+1))
	if len(b) > MaxBody {
		return nil, errLarge
	}
	return b, e
}

var errLarge = errors.New("body too large")

func decode(b []byte, enc string) ([]byte, error) {
	switch enc {
	case "gzip":
		r, e := gzip.NewReader(bytes.NewReader(b))
		if e != nil {
			return nil, e
		}
		defer r.Close()
		return readLimited(r)
	case "zstd":
		r, e := zstd.NewReader(bytes.NewReader(b), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(MaxBody))
		if e != nil {
			return nil, e
		}
		defer r.Close()
		return readLimited(r)
	case "", "identity":
		return b, nil
	default:
		return nil, errors.New("unsupported content encoding")
	}
}
func encode(b []byte, enc string) ([]byte, error) {
	switch enc {
	case "gzip":
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		if _, e := w.Write(b); e != nil {
			return nil, e
		}
		if e := w.Close(); e != nil {
			return nil, e
		}
		return buf.Bytes(), nil
	case "zstd":
		w, e := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
		if e != nil {
			return nil, e
		}
		defer w.Close()
		return w.EncodeAll(b, nil), nil
	default:
		return b, nil
	}
}
func prepare(w http.ResponseWriter, r *http.Request, o Options, engine *imagebudget.Engine, counts *counters) bool {
	var raw []byte
	var e error
	switch {
	case r.ContentLength > MaxBody:
		e = errLarge
	case r.ContentLength > 0:
		raw = make([]byte, r.ContentLength)
		_, e = io.ReadFull(r.Body, raw)
	default:
		raw, e = readLimited(r.Body)
	}
	r.Body.Close()
	enc := strings.ToLower(strings.TrimSpace(strings.Join(r.Header.Values("Content-Encoding"), ",")))
	var body []byte
	if e == nil {
		body, e = decode(raw, enc)
	}
	if e != nil {
		if errors.Is(e, errLarge) {
			http.Error(w, "local 96 MiB processing limit exceeded", 413)
		} else {
			http.Error(w, "invalid or unsupported request encoding", 400)
		}
		return false
	}
	if r.Context().Err() != nil {
		return false
	}
	out, s, err := engine.Transform(r.Context(), body)
	if r.Context().Err() != nil {
		return false
	}
	action := "unchanged"
	sent := len(body)
	counts.hits.Add(uint64(s.Hits))
	if err == nil && s.Changed > 0 {
		action = "observe"
		if !o.Observe {
			candidate, err := encode(out, enc)
			if err != nil {
				http.Error(w, "body encoding failed", 500)
				return false
			}
			raw = candidate
			sent = len(out)
			for _, h := range []string{"Content-MD5", "Content-Digest", "Digest", "Repr-Digest"} {
				r.Header.Del(h)
			}
			counts.changed.Add(1)
			action = "rewrite"
		}
	}
	if sent > o.Budget {
		counts.over.Add(1)
	}
	if s.Found > 0 || sent > o.Budget {
		o.Log.Printf("action=%s decoded=%d candidate=%d sent=%d local_hits=%d over_target=%t", action, len(body), s.After, sent, s.Hits, sent > o.Budget)
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	r.TransferEncoding = nil
	r.Header.Set("Content-Length", fmt.Sprint(len(raw)))
	return true
}
