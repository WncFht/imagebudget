package gateway

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/WncFht/imagebudget"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

// Handshakes are independent. Preserve application headers (including turn
// metadata), never copy transport negotiation from one hop to the other.
func applicationHeaders(in http.Header) http.Header {
	h := in.Clone()
	for _, v := range h.Values("Connection") {
		for _, key := range strings.Split(v, ",") {
			h.Del(strings.TrimSpace(key))
		}
	}
	for k := range h {
		if strings.HasPrefix(strings.ToLower(k), "sec-websocket-") {
			h.Del(k)
		}
	}
	for _, k := range []string{"Connection", "Upgrade", "Keep-Alive", "Host", "Proxy-Connection", "Proxy-Authorization", "TE", "Trailer", "Transfer-Encoding", "Content-Length", "Accept-Encoding"} {
		h.Del(k)
	}
	return h
}

type wsBridge struct {
	target url.URL
	engine *imagebudget.Engine
	opt    Options
	slot   chan struct{}
	stats  *counters
}

func (b wsBridge) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" || r.URL.Path != "/v1/responses" || !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "unsupported upgrade", 400)
		return
	}
	u := b.target
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/responses"
	u.RawQuery = r.URL.RawQuery
	d := websocket.Dialer{HandshakeTimeout: 15 * time.Second, Subprotocols: websocket.Subprotocols(r)}
	upstream, resp, err := d.DialContext(r.Context(), u.String(), applicationHeaders(r.Header))
	if err != nil {
		if resp != nil {
			defer resp.Body.Close()
			if resp.StatusCode >= 400 {
				for _, k := range []string{"Content-Type", "Retry-After", "X-Request-Id"} {
					if v := resp.Header.Get(k); v != "" {
						w.Header().Set(k, v)
					}
				}
				w.WriteHeader(resp.StatusCode)
				_, _ = io.CopyN(w, resp.Body, 64<<10)
				return
			}
		}
		http.Error(w, "upstream handshake failed", 502)
		return
	}
	defer upstream.Close()
	headers := applicationHeaders(resp.Header)
	if p := upstream.Subprotocol(); p != "" {
		headers.Set("Sec-WebSocket-Protocol", p)
	}
	up := websocket.Upgrader{HandshakeTimeout: 15 * time.Second}
	client, err := up.Upgrade(w, r, headers)
	if err != nil {
		return
	}
	defer client.Close()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	client.SetReadLimit(MaxBody)
	upstream.SetReadLimit(MaxBody)
	done := make(chan struct{}, 2)
	pump := func(src, dst *websocket.Conn, forward bool) {
		defer func() { done <- struct{}{} }()
		for {
			kind, payload, e := src.ReadMessage()
			if e != nil {
				var closeErr *websocket.CloseError
				code := websocket.CloseGoingAway
				reason := ""
				if errors.As(e, &closeErr) && closeErr.Code != websocket.CloseAbnormalClosure {
					code = closeErr.Code
					reason = closeErr.Text
				}
				if errors.Is(e, websocket.ErrReadLimit) {
					code = websocket.CloseMessageTooBig
				}
				_ = dst.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
				return
			}
			if forward && kind == websocket.TextMessage {
				payload = b.process(ctx, payload)
				if ctx.Err() != nil {
					return
				}
			}
			_ = dst.SetWriteDeadline(time.Now().Add(60 * time.Second))
			if dst.WriteMessage(kind, payload) != nil {
				return
			}
		}
	}
	go pump(client, upstream, true)
	go pump(upstream, client, false)
	<-done
	cancel()
	_ = upstream.Close()
	_ = client.Close()
	<-done
}

// No session reconstruction. Only the actual input delta can be transformed.
func (b wsBridge) process(ctx context.Context, data []byte) []byte {
	switch gjson.GetBytes(data, "type").Str {
	case "response.create", "response.append":
	default:
		return data
	}
	b.stats.requests.Add(1)
	if len(data) >= imagebudget.MinURL && bytes.Contains(data, []byte("data:image/png;base64,")) {
		select {
		case b.slot <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		defer func() { <-b.slot }()
		out, s, err := b.engine.Transform(ctx, data)
		b.stats.hits.Add(uint64(s.Hits))
		if err == nil && s.Changed > 0 && !b.opt.Observe {
			b.stats.changed.Add(1)
			data = out
		}
	}
	if len(data) > b.opt.Budget {
		b.stats.over.Add(1)
	}
	return data
}
