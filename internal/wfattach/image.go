package wfattach

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	"golang.org/x/image/draw"
)

// mimeOf maps a registered image format to its MIME type.
func mimeOf(format string) string {
	switch format {
	case "png":
		return "image/png"
	case "jpeg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "bmp":
		return "image/bmp"
	case "tiff":
		return "image/tiff"
	}
	return ""
}

func (a *Attacher) allowed(mime string) bool {
	for _, m := range a.cfg.AllowedMime {
		if m == mime {
			return true
		}
	}
	return false
}

// decode validates and fully decodes one image, guarding against bombs.
func (a *Attacher) decode(data []byte) (image.Image, string, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", attachErr("wrong_format", "cannot identify the image: %v", err)
	}
	mime := mimeOf(format)
	if mime == "" || !a.allowed(mime) {
		return nil, "", attachErr("wrong_format", "unsupported image type %q", format)
	}
	if int64(cfg.Width)*int64(cfg.Height) > a.cfg.MaxDecodePixels {
		return nil, "", attachErr("too_many_pixels",
			"%dx%d exceeds %d pixels", cfg.Width, cfg.Height, a.cfg.MaxDecodePixels)
	}
	if format == "jpeg" && !hasJPEGEOI(data) {
		return nil, "", attachErr("bad_crc", "JPEG is truncated (missing EOI marker)")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", attachErr("bad_crc", "image data is corrupt: %v", err)
	}
	return img, mime, nil
}

// hasJPEGEOI rejects JPEGs whose last marker is missing.
func hasJPEGEOI(data []byte) bool {
	if len(data) < 2 {
		return false
	}
	tail := data
	if len(tail) > 64 {
		tail = tail[len(tail)-64:]
	}
	return bytes.Contains(tail, []byte{0xFF, 0xD9})
}

// downscale shrinks the long edge to maxEdge, preserving aspect ratio.
func downscale(img image.Image, maxEdge int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxEdge && h <= maxEdge {
		return img
	}
	long := w
	if h > long {
		long = h
	}
	scale := float64(maxEdge) / float64(long)
	nw, nh := int(float64(w)*scale), int(float64(h)*scale)
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	return dst
}

// encode picks the smallest encoding under the byte budget: PNG first (alpha
// safe), then JPEG when the image is opaque, then progressively smaller copies.
func encode(img image.Image, maxBytes int) ([]byte, string, error) {
	best, mime := encodePNG(img)
	if len(best) > maxBytes && isOpaque(img) {
		for _, q := range []int{85, 70, 50} {
			if cand, err := encodeJPEG(img, q); err == nil && len(cand) < len(best) {
				best, mime = cand, "image/jpeg"
			}
			if len(best) <= maxBytes {
				break
			}
		}
	}
	if len(best) <= maxBytes {
		return best, mime, nil
	}
	cur := img
	for i := 0; i < 8; i++ {
		b := cur.Bounds()
		long := b.Dx()
		if b.Dy() > long {
			long = b.Dy()
		}
		next := long * 3 / 4
		if next < 2 {
			break
		}
		cur = downscale(cur, next)
		cand, m := encodePNG(cur)
		if len(cand) > maxBytes && isOpaque(cur) {
			if j, err := encodeJPEG(cur, 70); err == nil && len(j) < len(cand) {
				cand, m = j, "image/jpeg"
			}
		}
		best, mime = cand, m
		if len(best) <= maxBytes {
			return best, mime, nil
		}
	}
	return nil, "", attachErr("too_large", "image cannot be encoded under %d bytes", maxBytes)
}

func encodePNG(img image.Image) ([]byte, string) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, "image/png"
	}
	return buf.Bytes(), "image/png"
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// isOpaque reports whether every pixel is fully opaque (JPEG is then lossless
// enough to be a candidate).
func isOpaque(img image.Image) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a != 0xFFFF {
				return false
			}
		}
	}
	return true
}

// dataURL renders the inline form the provider receives.
func dataURL(mime string, b []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
}
