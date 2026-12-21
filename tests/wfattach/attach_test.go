package wfattach_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfattach"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

func pngBytes(t *testing.T, w, h int, fill func(x, y int) color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, fill(x, y))
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func code(err error) wfcore.WFCode { return wfcore.CodeOf(err) }

// AC-207-01: the ref carries the digest, mime, original path and downscaled size.
func TestIngestDownscaleAndDigest(t *testing.T) {
	data := pngBytes(t, 3000, 100, func(x, y int) color.Color { return color.RGBA{uint8(x), uint8(y), 10, 255} })
	path := writeTemp(t, "wide.png", data)
	a := wfattach.New(wfattach.DefaultConfig())
	refs, err := a.Ingest(context.Background(), path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 {
		t.Fatalf("refs = %d", len(refs))
	}
	ref := refs[0]
	if ref.Width > 2000 || ref.Height > 2000 {
		t.Fatalf("size = %dx%d", ref.Width, ref.Height)
	}
	sum := sha256.Sum256(ref.Bytes)
	if ref.Sha256 != hex.EncodeToString(sum[:]) {
		t.Fatal("sha256 does not match the stored bytes")
	}
	if ref.Mime != "image/png" || ref.OriginalPath != path {
		t.Fatalf("ref = %+v", ref)
	}
	if _, err := png.Decode(bytes.NewReader(ref.Bytes)); err != nil {
		t.Fatalf("stored bytes are not decodable: %v", err)
	}
}

// AC-207-03: input bytes and decoded pixels are capped.
func TestImageLimits(t *testing.T) {
	a := wfattach.New(wfattach.DefaultConfig())
	big := writeTemp(t, "big.png", bytes.Repeat([]byte{0}, 17<<20))
	if _, err := a.Ingest(context.Background(), big, nil); code(err) != wfcore.WF7101 {
		t.Fatalf("16MB limit: %v", err)
	}

	// A PNG header claiming 10000x10000 pixels must be rejected before decode.
	huge := pngHeader(10000, 10000)
	_, err := a.IngestBytes(huge, "huge.png", nil)
	if code(err) != wfcore.WF7101 || !strings.Contains(err.Error(), "pixels") {
		t.Fatalf("pixel limit: %v", err)
	}
}

// pngHeader builds a valid PNG signature + IHDR for the given dimensions.
func pngHeader(w, h uint32) []byte {
	var b bytes.Buffer
	b.Write([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8] = 8
	ihdr[9] = 6
	binary.Write(&b, binary.BigEndian, uint32(len(ihdr)))
	b.WriteString("IHDR")
	b.Write(ihdr)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(append([]byte("IHDR"), ihdr...)))
	return b.Bytes()
}

// AC-207-08: truncated JPEG and corrupt PNG are rejected.
func TestCorruptImagesRejected(t *testing.T) {
	a := wfattach.New(wfattach.DefaultConfig())
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, img, nil); err != nil {
		t.Fatal(err)
	}
	truncated := jb.Bytes()[:len(jb.Bytes())-8]
	if _, err := a.IngestBytes(truncated, "t.jpg", nil); code(err) != wfcore.WF7101 {
		t.Fatalf("truncated JPEG: %v", err)
	}

	good := pngBytes(t, 64, 64, func(x, y int) color.Color { return color.RGBA{1, 2, 3, 255} })
	// Flip a byte inside IDAT so the CRC no longer matches.
	i := bytes.Index(good, []byte("IDAT"))
	good[i+10] ^= 0xFF
	if _, err := a.IngestBytes(good, "c.png", nil); code(err) != wfcore.WF7101 {
		t.Fatalf("corrupt PNG: %v", err)
	}
}

// AC-207-04: the encoded image stays under the byte budget.
func TestEncodedBudget(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	data := pngBytes(t, 1600, 1600, func(x, y int) color.Color {
		return color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255}
	})
	a := wfattach.New(wfattach.DefaultConfig())
	ref, err := a.IngestBytes(data, "noise.png", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ref.Bytes) > 4<<20 {
		t.Fatalf("encoded = %d bytes", len(ref.Bytes))
	}
	if ref.Width > 2000 || ref.Height > 2000 {
		t.Fatalf("size = %dx%d", ref.Width, ref.Height)
	}
	if ref.Mime != "image/png" && ref.Mime != "image/jpeg" {
		t.Fatalf("mime = %s", ref.Mime)
	}
}

// AC-207-05: page ranges are 1-indexed, capped and validated.
func TestPageRangeValidation(t *testing.T) {
	r, err := wfattach.ParsePageRange("2-4")
	if err != nil || r.Start != 2 || r.End != 4 {
		t.Fatalf("parse: %+v %v", r, err)
	}
	if err := wfattach.ValidatePageRange(wfRange(1, 21), 100, 20); code(err) != wfcore.WF4107 {
		t.Fatalf("cap: %v", err)
	}
	if err := wfattach.ValidatePageRange(wfRange(0, 3), 100, 20); code(err) != wfcore.WF4107 {
		t.Fatalf("zero: %v", err)
	}
	if err := wfattach.ValidatePageRange(wfRange(5, 6), 5, 20); code(err) != wfcore.WF4107 {
		t.Fatalf("past end: %v", err)
	}
	if err := wfattach.ValidatePageRange(wfRange(1, 2), 5, 20); err != nil {
		t.Fatalf("valid range rejected: %v", err)
	}
}

func wfRange(a, b int) *wfattach.PageRange { return &wfattach.PageRange{Start: a, End: b} }

type fakeRenderer struct {
	pages int
	png   []byte
}

func (f fakeRenderer) PageCount(context.Context, string) (int, error) { return f.pages, nil }
func (f fakeRenderer) RenderPage(context.Context, string, int) ([]byte, error) {
	return f.png, nil
}

// AC-207-05: PDF pages go through the same pipeline and keep the page number.
func TestPDFIngest(t *testing.T) {
	pdf := writeTemp(t, "doc.pdf", append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{0}, 32)...))
	page := pngBytes(t, 100, 100, func(x, y int) color.Color { return color.RGBA{9, 9, 9, 255} })
	a := wfattach.New(wfattach.DefaultConfig())
	a.SetPdfRenderer(fakeRenderer{pages: 5, png: page})

	refs, err := a.Ingest(context.Background(), pdf, wfRange(2, 3))
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0].PdfPage == nil || *refs[0].PdfPage != 2 || *refs[1].PdfPage != 3 {
		t.Fatalf("refs = %+v", refs)
	}
	if _, err := a.Ingest(context.Background(), pdf, wfRange(4, 9)); code(err) != wfcore.WF4107 {
		t.Fatalf("range beyond the document: %v", err)
	}
}

// AC-207-02/07: the provider view is rebuilt from the persisted bytes, and an
// old transcript without attachments still maps to text.
func TestProviderBlocksFromRef(t *testing.T) {
	data := pngBytes(t, 40, 40, func(x, y int) color.Color { return color.RGBA{7, 8, 9, 255} })
	a := wfattach.New(wfattach.DefaultConfig())
	ref, err := a.IngestBytes(data, "x.png", nil)
	if err != nil {
		t.Fatal(err)
	}
	msg := message.ItemUser{ID: "u1", Gen: 1, Content: []message.Content{{Type: "text", Text: "look"}}, Attachments: []message.ImageRef{ref}}
	parts, err := message.ToGoAIMessages([]message.Message{msg})
	if err != nil {
		t.Fatal(err)
	}
	want := "data:" + ref.Mime + ";base64," + base64.StdEncoding.EncodeToString(ref.Bytes)
	found := false
	for _, p := range parts[0].Content {
		if p.URL == want {
			found = true
		}
	}
	if !found {
		t.Fatal("image part does not carry the recorded bytes")
	}

	legacy := message.ItemUser{ID: "u2", Gen: 1, Content: []message.Content{{Type: "text", Text: "old"}}}
	legacyParts, err := message.ToGoAIMessages([]message.Message{legacy})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range legacyParts[0].Content {
		if p.Type == "image" {
			t.Fatal("legacy text transcript gained an image part")
		}
	}
}

// The placeholder is visible and names the reason.
func TestPlaceholder(t *testing.T) {
	a := wfattach.New(wfattach.DefaultConfig())
	p := a.Placeholder("/tmp/x.png", "too_large")
	if !strings.Contains(p, "omitted") || !strings.Contains(p, "too_large") {
		t.Fatalf("placeholder = %q", p)
	}
}

// BenchmarkAttach measures ingest of a 1600x1200 PNG.
func BenchmarkAttach(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	for y := 0; y < 1200; y++ {
		for x := 0; x < 1600; x++ {
			img.Set(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 100, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		b.Fatal(err)
	}
	data := buf.Bytes()
	a := wfattach.New(wfattach.DefaultConfig())
	b.ResetTimer()
	var size int
	for i := 0; i < b.N; i++ {
		ref, err := a.IngestBytes(data, "bench.png", nil)
		if err != nil {
			b.Fatal(err)
		}
		size = len(ref.Bytes)
	}
	b.ReportMetric(float64(size), "encoded-bytes")
}
