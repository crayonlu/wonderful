// Package wfattach implements image and PDF attachment ingestion (issue 0207).
//
// The bytes stored in an ImageRef are the downscaled, encoded bytes that were
// sent to the provider, so replay rebuilds the exact image parts from the
// session log without reading the original file again.
package wfattach

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// PluginID is the built-in attachment plugin id.
const PluginID wfcore.PluginID = "attach.image"

// Config holds the documented limits.
type Config struct {
	MaxInputBytes      int64    `toml:"max_input_bytes"`
	MaxDecodePixels    int64    `toml:"max_decode_pixels"`
	MaxEdge            int      `toml:"max_edge"`
	MaxEncodedBytes    int      `toml:"max_encoded_bytes"`
	MaxImagesPerMsg    int      `toml:"max_images_per_message"`
	PdfMaxPagesPerRead int      `toml:"pdf_max_pages_per_read"`
	AllowedMime        []string `toml:"allowed_mime"`
	PdfRenderer        string   `toml:"pdf_renderer"`
}

// DefaultConfig returns the issue defaults.
func DefaultConfig() Config {
	return Config{
		MaxInputBytes:      16 << 20,
		MaxDecodePixels:    64_000_000,
		MaxEdge:            2000,
		MaxEncodedBytes:    4 << 20,
		MaxImagesPerMsg:    10,
		PdfMaxPagesPerRead: 20,
		AllowedMime:        []string{"image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/tiff"},
		PdfRenderer:        "pdftoppm",
	}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.MaxInputBytes <= 0 {
		c.MaxInputBytes = d.MaxInputBytes
	}
	if c.MaxDecodePixels <= 0 {
		c.MaxDecodePixels = d.MaxDecodePixels
	}
	if c.MaxEdge <= 0 {
		c.MaxEdge = d.MaxEdge
	}
	if c.MaxEncodedBytes <= 0 {
		c.MaxEncodedBytes = d.MaxEncodedBytes
	}
	if c.MaxImagesPerMsg <= 0 {
		c.MaxImagesPerMsg = d.MaxImagesPerMsg
	}
	if c.PdfMaxPagesPerRead <= 0 {
		c.PdfMaxPagesPerRead = d.PdfMaxPagesPerRead
	}
	if len(c.AllowedMime) == 0 {
		c.AllowedMime = d.AllowedMime
	}
	if c.PdfRenderer == "" {
		c.PdfRenderer = d.PdfRenderer
	}
	return c
}

// PageRange selects PDF pages (1-indexed, inclusive).
type PageRange struct {
	Start int
	End   int
}

// ParsePageRange parses "1-5" or "3".
func ParsePageRange(s string) (*PageRange, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	var r PageRange
	if _, err := fmt.Sscanf(s, "%d-%d", &r.Start, &r.End); err != nil {
		if _, err := fmt.Sscanf(s, "%d", &r.Start); err != nil {
			return nil, pdfErr("pages must be N or N-M, got %q", s)
		}
		r.End = r.Start
	}
	return &r, nil
}

// ValidatePageRange checks 1-indexed bounds and the per-read page cap.
func ValidatePageRange(r *PageRange, total, maxPages int) error {
	if r == nil {
		return nil
	}
	if r.Start < 1 || r.End < r.Start {
		return pdfErr("page range %d-%d is invalid (1-indexed, start <= end)", r.Start, r.End)
	}
	if maxPages > 0 && r.End-r.Start+1 > maxPages {
		return pdfErr("page range %d-%d exceeds %d pages per read", r.Start, r.End, maxPages)
	}
	if total > 0 && r.End > total {
		return pdfErr("page range ends at %d but the PDF has %d pages", r.End, total)
	}
	return nil
}

// Attacher turns files into ImageRefs.
type Attacher struct {
	cfg      Config
	renderer PdfRenderer
}

// New builds an attacher.
func New(cfg Config) *Attacher {
	return &Attacher{cfg: cfg.withDefaults()}
}

// SetPdfRenderer injects a renderer (tests, or an out-of-process backend).
func (a *Attacher) SetPdfRenderer(r PdfRenderer) { a.renderer = r }

// Config exposes the effective configuration.
func (a *Attacher) Config() Config { return a.cfg }

// Ingest reads one path and returns the image refs to persist.
func (a *Attacher) Ingest(ctx context.Context, path string, pages *PageRange) ([]message.ImageRef, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, attachErr("missing", "cannot read %s: %v", path, err)
	}
	if info.IsDir() {
		return nil, attachErr("missing", "%s is a directory", path)
	}
	if info.Size() > a.cfg.MaxInputBytes {
		return nil, attachErr("too_large", "%s is %d bytes, limit is %d", path, info.Size(), a.cfg.MaxInputBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, attachErr("missing", "cannot open %s: %v", path, err)
	}
	defer f.Close()
	head := make([]byte, 8)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	if isPDF(head) {
		return a.ingestPDF(ctx, path, pages)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, attachErr("missing", "%s", err.Error())
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, attachErr("missing", "%s", err.Error())
	}
	ref, err := a.IngestBytes(data, path, nil)
	if err != nil {
		return nil, err
	}
	return []message.ImageRef{ref}, nil
}

// IngestBytes processes raw image bytes. page is set for PDF pages.
func (a *Attacher) IngestBytes(data []byte, originalPath string, page *uint16) (message.ImageRef, error) {
	if int64(len(data)) > a.cfg.MaxInputBytes {
		return message.ImageRef{}, attachErr("too_large", "%d bytes over the input limit", len(data))
	}
	img, _, err := a.decode(data)
	if err != nil {
		return message.ImageRef{}, err
	}
	scaled := downscale(img, a.cfg.MaxEdge)
	encoded, outMime, err := encode(scaled, a.cfg.MaxEncodedBytes)
	if err != nil {
		return message.ImageRef{}, err
	}
	sum := sha256.Sum256(encoded)
	b := scaled.Bounds()
	return message.ImageRef{
		Sha256:       hex.EncodeToString(sum[:]),
		Mime:         outMime,
		Bytes:        encoded,
		OriginalPath: originalPath,
		Width:        uint32(b.Dx()),
		Height:       uint32(b.Dy()),
		PdfPage:      page,
	}, nil
}

// Placeholder is the visible text substituted for a dropped attachment.
func (a *Attacher) Placeholder(name, reason string) string {
	return fmt.Sprintf("[attachment omitted: %s (%s)]", filepath.Base(name), reason)
}

// isPDF sniffs the PDF magic.
func isPDF(head []byte) bool { return len(head) >= 4 && string(head[:4]) == "%PDF" }

func attachErr(reason, format string, args ...any) error {
	return &wfcore.WFError{Code: wfcore.WF7101, Op: "attach_" + reason,
		Msg: fmt.Sprintf(format, args...)}
}

func pdfErr(format string, args ...any) error {
	return &wfcore.WFError{Code: wfcore.WF4107, Op: "pdf_range", Msg: fmt.Sprintf(format, args...)}
}
