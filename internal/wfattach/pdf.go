package wfattach

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// PdfRenderer turns PDF pages into PNG bytes. The default shells out to
// poppler; a deployment can inject another renderer without changing the
// pipeline.
type PdfRenderer interface {
	PageCount(ctx context.Context, path string) (int, error)
	RenderPage(ctx context.Context, path string, page int) ([]byte, error)
}

// ExecRenderer runs pdfinfo and pdftoppm.
type ExecRenderer struct {
	Command string // pdftoppm
	DPI     int
}

func (e ExecRenderer) pdfinfo() string {
	dir := filepath.Dir(e.Command)
	return filepath.Join(dir, "pdfinfo")
}

// PageCount reads the page count with pdfinfo.
func (e ExecRenderer) PageCount(ctx context.Context, path string) (int, error) {
	out, err := exec.CommandContext(ctx, e.pdfinfo(), path).Output()
	if err != nil {
		return 0, renderErr("cannot run pdfinfo (configure pdf_renderer): %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "Pages:") {
			n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "Pages:")))
			if err != nil {
				return 0, renderErr("pdfinfo pages: %v", err)
			}
			return n, nil
		}
	}
	return 0, renderErr("pdfinfo did not report a page count")
}

// RenderPage renders one page to PNG.
func (e ExecRenderer) RenderPage(ctx context.Context, path string, page int) ([]byte, error) {
	dir, err := os.MkdirTemp("", "wf-pdf-")
	if err != nil {
		return nil, renderErr("temp dir: %v", err)
	}
	defer os.RemoveAll(dir)
	dpi := e.DPI
	if dpi <= 0 {
		dpi = 150
	}
	out := filepath.Join(dir, "page")
	cmd := exec.CommandContext(ctx, e.Command,
		"-png", "-r", strconv.Itoa(dpi), "-f", strconv.Itoa(page), "-l", strconv.Itoa(page),
		"-singlefile", path, out)
	if b, err := cmd.CombinedOutput(); err != nil {
		return nil, renderErr("pdftoppm failed: %v (%s)", err, strings.TrimSpace(string(b)))
	}
	return os.ReadFile(out + ".png")
}

// ingestPDF validates the range and renders each page through the image
// pipeline.
func (a *Attacher) ingestPDF(ctx context.Context, path string, pages *PageRange) ([]message.ImageRef, error) {
	r := a.renderer
	if r == nil {
		r = ExecRenderer{Command: a.cfg.PdfRenderer}
	}
	total, err := r.PageCount(ctx, path)
	if err != nil {
		return nil, err
	}
	if pages == nil {
		pages = &PageRange{Start: 1, End: minInt(total, a.cfg.PdfMaxPagesPerRead)}
	}
	if err := ValidatePageRange(pages, total, a.cfg.PdfMaxPagesPerRead); err != nil {
		return nil, err
	}
	var out []message.ImageRef
	for p := pages.Start; p <= pages.End; p++ {
		png, err := r.RenderPage(ctx, path, p)
		if err != nil {
			return nil, err
		}
		page := uint16(p)
		ref, err := a.IngestBytes(png, path, &page)
		if err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, nil
}

func renderErr(format string, args ...any) error {
	return &wfcore.WFError{Code: wfcore.WF4107, Op: "pdf_render",
		Msg: fmt.Sprintf(format, args...), Hint: "install poppler or set pdf_renderer"}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
