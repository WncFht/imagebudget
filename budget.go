// Package imagebudget applies a deterministic per-image policy to Responses JSON.
package imagebudget

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"github.com/tidwall/gjson"
	"image"
	"image/jpeg"
	_ "image/png"
)

const MinURL = 256 << 10
const prefix = "data:image/png;base64,"

type Stats struct{ Before, After, Found, Changed, Hits int }
type edit struct {
	start, end  int
	replacement []byte
}

// Transform never changes a previous decision when more input is appended.
// The request budget is deliberately not an argument.
func (e *Engine) Transform(ctx context.Context, body []byte) ([]byte, Stats, error) {
	s := Stats{Before: len(body), After: len(body)}
	if len(body) < MinURL || !bytes.Contains(body, []byte(prefix)) {
		return body, s, nil
	}
	if !json.Valid(body) {
		return body, s, errors.New("malformed JSON")
	}
	var edits []edit
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return body, s, nil
	}
	input.ForEach(func(_, item gjson.Result) bool {
		switch item.Get("type").Str {
		case "function_call_output", "custom_tool_call_output":
		default:
			return true
		}
		parts := item.Get("output")
		if !parts.IsArray() {
			return true
		}
		parts.ForEach(func(_, part gjson.Result) bool {
			if ctx.Err() != nil {
				return false
			}
			if part.Get("type").Str != "input_image" {
				return true
			}
			switch part.Get("detail").Str {
			case "original":
				if !e.original {
					return true
				}
			case "", "high", "auto":
			default:
				return true
			}
			u := part.Get("image_url")
			if u.Type != gjson.String || len(u.Raw) < MinURL || len(u.Raw) > 24<<20 || u.Index <= 0 || u.Index+len(u.Raw) > len(body) {
				return true
			}
			raw := body[u.Index : u.Index+len(u.Raw)]
			if !bytes.HasPrefix(raw[1:], []byte(prefix)) || !bytes.Equal(raw, []byte(u.Raw)) {
				return true
			}
			s.Found++
			out, hit := e.lookup(raw[1+len(prefix) : len(raw)-1])
			if hit {
				s.Hits++
			}
			if out != nil {
				edits = append(edits, edit{u.Index, u.Index + len(u.Raw), out})
				s.After -= len(raw) - len(out)
			}
			return true
		})
		return ctx.Err() == nil
	})
	if ctx.Err() != nil {
		return nil, s, ctx.Err()
	}
	if len(edits) == 0 {
		return body, s, nil
	}
	out := make([]byte, 0, s.After)
	pos := 0
	for _, x := range edits {
		if x.start < pos {
			return body, s, errors.New("invalid image offsets")
		}
		out = append(out, body[pos:x.start]...)
		out = append(out, x.replacement...)
		pos = x.end
	}
	out = append(out, body[pos:]...)
	s.Changed = len(edits)
	return out, s, nil
}

// Only large, opaque 8-bit PNG tool previews. Avoid repeated JPEG loss,
// animation, color-managed images, indexed graphics and resampling.
func preview(data []byte) []byte {
	raw := make([]byte, base64.StdEncoding.DecodedLen(len(data)))
	n, err := base64.StdEncoding.Decode(raw, data)
	if err != nil {
		return nil
	}
	raw = raw[:n]
	if !safePNG(raw) {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != "png" || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > 12000000 {
		return nil
	}
	im, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	opaque, ok := im.(interface{ Opaque() bool })
	if !ok || !opaque.Opaque() {
		return nil
	}
	for _, quality := range []int{91, 95} {
		var buf bytes.Buffer
		if jpeg.Encode(&buf, im, &jpeg.Options{Quality: quality}) != nil || buf.Len()*4 >= len(raw)*3 {
			return nil
		}
		if !similar(im, buf.Bytes()) {
			continue
		}
		out := make([]byte, 0, base64.StdEncoding.EncodedLen(buf.Len())+26)
		out = append(out, `"data:image/jpeg;base64,`...)
		out = base64.StdEncoding.AppendEncode(out, buf.Bytes())
		return append(out, '"')
	}
	return nil
}

// Compare reconstructed RGB to the decoded source. Global MSE <= 25
// (PSNR >= 34.15 dB), plus a local limit for small high-contrast details.
func similar(src image.Image, enc []byte) bool {
	target, err := jpeg.Decode(bytes.NewReader(enc))
	if err != nil {
		return false
	}
	dst, ok := target.(*image.YCbCr)
	if !ok || dst.Bounds() != src.Bounds() {
		return false
	}
	var pix []byte
	var stride int
	switch s := src.(type) {
	case *image.RGBA:
		pix, stride = s.Pix, s.Stride
	case *image.NRGBA:
		pix, stride = s.Pix, s.Stride
	default:
		return false
	}
	b := dst.Bounds()
	var sum int64
	for y0 := 0; y0 < b.Dy(); y0 += 32 {
		for x0 := 0; x0 < b.Dx(); x0 += 32 {
			x1, y1 := min(x0+32, b.Dx()), min(y0+32, b.Dy())
			tile := 0
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					i := y*stride + x*4
					r, g, blue, _ := dst.YCbCrAt(x, y).RGBA()
					a, c, d := int(pix[i])-int(r>>8), int(pix[i+1])-int(g>>8), int(pix[i+2])-int(blue>>8)
					tile += a*a + c*c + d*d
				}
			}
			if tile > 3*144*(x1-x0)*(y1-y0) {
				return false
			}
			sum += int64(tile)
		}
	}
	return sum <= int64(3*25*b.Dx()*b.Dy())
}

// Accept only 8-bit PNG files whose optional EXIF carries resolution tags alone.
func safePNG(b []byte) bool {
	if len(b) < 26 || b[24] != 8 || (b[25] != 2 && b[25] != 6) {
		return false
	}
	for b = b[8:]; len(b) >= 12; {
		n := int(binary.BigEndian.Uint32(b))
		if n < 0 || n > len(b)-12 {
			return false
		}
		switch string(b[4:8]) {
		case "acTL", "iCCP", "cICP", "tRNS":
			return false
		case "IEND":
			return n == 0
		case "eXIf":
			d := b[8 : 8+n]
			if len(d) < 8 || string(d[:4]) != "MM\x00*" {
				return false
			}
			i := int(binary.BigEndian.Uint32(d[4:]))
			if i < 8 || i > n-6 {
				return false
			}
			count := int(binary.BigEndian.Uint16(d[i:]))
			i += 2
			if i+count*12+4 != n {
				return false
			}
			for j := 0; j < count; j++ {
				tag := binary.BigEndian.Uint16(d[i:])
				if tag != 0x11a && tag != 0x11b && tag != 0x128 {
					return false
				}
				i += 12
			}
			if binary.BigEndian.Uint32(d[i:]) != 0 {
				return false
			}
		}
		b = b[12+n:]
	}
	return false
}
