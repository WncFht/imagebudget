package imagebudget

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"github.com/tidwall/gjson"
	"image"
	"image/png"
	"math/rand"
	"strings"
	"testing"
)

func TestPolicy(t *testing.T) {
	im := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	rand.New(rand.NewSource(8)).Read(im.Pix)
	for i := 3; i < len(im.Pix); i += 4 {
		im.Pix[i] = 255
		im.Pix[i-2] = im.Pix[i-3]
		im.Pix[i-1] = im.Pix[i-3]
	}
	makeURL := func() string {
		var b bytes.Buffer
		if err := png.Encode(&b, im); err != nil {
			t.Fatal(err)
		}
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
	}
	url := makeURL()
	im.Pix[3] = 0
	alpha := makeURL()
	for _, tc := range []struct {
		name, kind, detail, url string
		old, opt, success       bool
	}{
		{"tool", "custom_tool_call_output", "auto", url, false, false, true},
		{"function", "function_call_output", "high", url, false, false, true},
		{"user", "message", "auto", url, true, true, false},
		{"protected", "custom_tool_call_output", "original", url, false, false, false},
		{"old-default", "custom_tool_call_output", "original", url, true, false, false},
		{"old-opt-in", "custom_tool_call_output", "original", url, true, true, true},
		{"alpha", "custom_tool_call_output", "auto", alpha, true, true, false},
		{"remote", "custom_tool_call_output", "auto", "https://example.org/img", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			field := "output"
			if tc.kind == "message" {
				field = "content"
			}
			suffix := ""
			if tc.old {
				suffix = `,{"role":"user","content":"continue"}`
			}
			b := []byte(fmt.Sprintf(`{"previous_response_id":"r","input":[{"type":"%s","role":"user","call_id":"unchanged","%s":[{"type":"input_image","detail":"%s","image_url":"%s"}]}%s]}`, tc.kind, field, tc.detail, tc.url, suffix))
			orig := bytes.Clone(b)
			out, s, e := New(tc.opt, 0).Transform(context.Background(), b)
			if !bytes.Equal(orig, b) {
				t.Fatal("mutated original")
			}
			if !tc.success {
				if e != nil || !bytes.Equal(out, b) {
					t.Fatal("expected no candidate")
				}
				return
			}
			if e != nil || s.Changed != 1 || len(out) >= len(b) {
				t.Fatal(e, s)
			}
			u := gjson.GetBytes(out, "input.0.output.0.image_url").Str
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(u, "data:image/jpeg;base64,"))
			if err != nil {
				t.Fatal(err)
			}
			cfg, f, err := image.DecodeConfig(bytes.NewReader(raw))
			if err != nil || f != "jpeg" || cfg.Width != 512 || cfg.Height != 512 {
				t.Fatal("image")
			}
			if strings.Replace(string(out), u, url, 1) != string(orig) {
				t.Fatal("unrelated change")
			}
		})
	}
}

func TestBoundedCache(t *testing.T) {
	e := New(false, 64)
	for i := 0; i < 512; i++ {
		e.lookup([]byte(fmt.Sprint(i)))
	}
	if e.lru.Len() != 128 || e.used > 64 {
		t.Fatal(e.used, e.lru.Len())
	}
}
func stableSample(t testing.TB, seed int64) []byte {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, 600, 600))
	rand.New(rand.NewSource(seed)).Read(m.Pix)
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i+1] = m.Pix[i]
		m.Pix[i+2] = m.Pix[i]
		m.Pix[i+3] = 255
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return []byte(fmt.Sprintf(`{"prompt_cache_key":"same","image":{"context_compression":"auto"},"input":[{"type":"custom_tool_call_output","call_id":"test","output":[{"type":"input_image","image_url":"data:image/png;base64,%s","detail":"high"}]}`, base64.StdEncoding.EncodeToString(b.Bytes())))
}
func TestPrefix(t *testing.T) {
	p := string(stableSample(t, 5))
	a := []byte(p + "]}")
	b := []byte(p + `,{"role":"user","content":"next"}]}`)
	ctx := context.Background()
	engine := New(false, 1<<20)
	out, s, e := engine.Transform(ctx, a)
	if e != nil || s.Changed != 1 || s.Hits != 0 {
		t.Fatal("expected rewrite", e, s)
	}
	prefix := out[:len(out)-2]
	for _, v := range []*Engine{engine, New(false, 0), New(false, 1<<20)} {
		r, ss, err := v.Transform(ctx, b)
		if err != nil || !bytes.HasPrefix(r, prefix) || v == engine && ss.Hits != 1 {
			t.Fatal("prefix drift", ss, err)
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, e := engine.Transform(ctx, a); e == nil {
		t.Fatal("accepted cancellation")
	}
}
func TestQualityGuard(t *testing.T) {
	m := image.NewRGBA(image.Rect(0, 0, 512, 512))
	rand.New(rand.NewSource(1)).Read(m.Pix)
	for i := 3; i < len(m.Pix); i += 4 {
		m.Pix[i] = 255
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	if preview([]byte(base64.StdEncoding.EncodeToString(b.Bytes()))) != nil {
		t.Fatal("strong chroma distortion not rejected")
	}
}
func TestByteEviction(t *testing.T) {
	a := append(stableSample(t, 6), ']', '}')
	b := append(stableSample(t, 7), ']', '}')
	e := New(false, 600<<10)
	for _, v := range [][]byte{a, b, a} {
		_, s, err := e.Transform(context.Background(), v)
		if err != nil || s.Hits != 0 || e.used > e.max || e.lru.Len() != 1 {
			t.Fatal(err, s, e.used, e.lru.Len())
		}
	}
}
func BenchmarkHot(b *testing.B) {
	req := append(stableSample(b, 5), ']', '}')
	e := New(false, 1<<20)
	e.Transform(context.Background(), req)
	b.ReportAllocs()
	b.SetBytes(int64(len(req)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.Transform(context.Background(), req)
	}
}
