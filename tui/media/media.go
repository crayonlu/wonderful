// Package media provides safe image reference parsing, guarded decoding, and
// cross-platform clipboard image helpers for the TUI (ADR-0011). It never
// hand-writes terminal graphics protocols: preview rendering uses Bubble Tea's
// native tea.Image support.
package media

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	MaxFileBytes int64 = 32 << 20 // 32 MiB raw file cap
	MaxPixels    int64 = 64 << 20 // 64 MP decode cap (bomb guard)
)

// Ref describes an image reference found in transcript text or attachment chips.
type Ref struct {
	Kind   string // "path" (local file), "sha" (session attachment hash), "url" (http/https)
	Value  string // resolved path/uri for path, hex prefix for sha, URL for url
	Label  string // human display name
	Width  int    // optional pixel dimensions from metadata
	Height int
	Token  string // literal matched token in source text (for column span hit-testing)
}

var imageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
	".webp": true, ".bmp": true, ".tif": true, ".tiff": true,
}

// IsImagePath reports whether path/URI has a known raster image extension.
func IsImagePath(p string) bool {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, "file://") {
		if i := strings.IndexAny(p, "?#"); i >= 0 {
			p = p[:i]
		}
	}
	ext := strings.ToLower(filepath.Ext(p))
	return imageExts[ext]
}

// MimeForPath maps file extension to its image MIME type.
func MimeForPath(p string) string {
	switch strings.ToLower(filepath.Ext(strings.SplitN(p, "?", 2)[0])) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	case ".tif", ".tiff":
		return "image/tiff"
	default:
		return "application/octet-stream"
	}
}

// ResolveLocalPath converts a file:// URI or path into an absolute cleaned path,
// resolving relative paths against cwd and expanding a leading ~.
func ResolveLocalPath(uri, cwd string) (string, bool) {
	uri = strings.TrimSpace(strings.Trim(uri, `"`))
	if uri == "" || strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") || strings.HasPrefix(uri, "data:") {
		return "", false
	}
	if strings.HasPrefix(uri, "file://") {
		uri = strings.TrimPrefix(uri, "file://")
	}
	if uri == "~" || strings.HasPrefix(uri, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			uri = filepath.Join(home, strings.TrimPrefix(uri, "~"))
		}
	}
	if !filepath.IsAbs(uri) {
		if cwd == "" {
			return "", false
		}
		uri = filepath.Join(cwd, uri)
	}
	return filepath.Clean(uri), true
}

// DecodeFile decodes a local raster image with size and pixel bomb guards.
func DecodeFile(path string) (image.Image, error) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("WF8120: image file not readable: %s", path)
	}
	if st.Size() <= 0 || st.Size() > MaxFileBytes {
		return nil, fmt.Errorf("WF8121: image file size %d exceeds limit", st.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("WF8120: read image: %w", err)
	}
	return DecodeBytes(data)
}

// DecodeBytes decodes encoded image bytes after validating dimensions.
func DecodeBytes(data []byte) (image.Image, error) {
	if len(data) == 0 || int64(len(data)) > MaxFileBytes {
		return nil, fmt.Errorf("WF8121: image byte size %d invalid or over limit", len(data))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("WF8122: unsupported or corrupt image data: %w", err)
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return nil, fmt.Errorf("WF8123: image dimensions %dx%d exceed pixel limit", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("WF8122: decode image: %w", err)
	}
	return img, nil
}

func parseDims(tok string) (int, int, bool) {
	wStr, hStr, ok := strings.Cut(tok, "x")
	if !ok || wStr == "" || hStr == "" {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(wStr)
	h, err2 := strconv.Atoi(hStr)
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

func looksSHA(s string) bool {
	if len(s) < 6 || len(s) > 64 || strings.ContainsAny(s, "/\\.") {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

// ParseImageRefs extracts [image: ...] badges and markdown ![alt](target) links
// from plain or markdown text into structured image references.
func ParseImageRefs(text string) []Ref {
	var out []Ref
	// 1. [image: ...] badges.
	rest := text
	for {
		i := strings.Index(rest, "[image:")
		if i < 0 {
			break
		}
		end := strings.IndexByte(rest[i:], ']')
		if end < 0 {
			break
		}
		tok := rest[i : i+end+1]
		inner := strings.TrimSpace(rest[i+len("[image:") : i+end])
		fields := strings.Fields(inner)
		ref := Ref{Kind: "path", Token: tok, Label: "image"}
		for fi := 0; fi < len(fields); fi++ {
			f := fields[fi]
			if strings.HasPrefix(f, "image/") {
				continue
			}
			if w, h, ok := parseDims(f); ok {
				ref.Width, ref.Height = w, h
				continue
			}
			// First non-mime non-dims field is uri/name/sha.
			if ref.Kind == "path" && ref.Value == "" && ref.Label == "image" {
				switch {
				case strings.HasPrefix(f, "http://") || strings.HasPrefix(f, "https://"):
					ref.Kind, ref.Value, ref.Label = "url", f, filepath.Base(f)
				case looksSHA(f):
					ref.Kind, ref.Value, ref.Label = "sha", f, "img-"+f
				default:
					ref.Kind, ref.Value = "path", f
					ref.Label = filepath.Base(strings.TrimSuffix(f, "/"))
				}
			}
		}
		if ref.Kind == "sha" && ref.Value == "" {
			continue
		}
		if ref.Label == "image" && ref.Value != "" {
			ref.Label = filepath.Base(ref.Value)
		}
		// Glamour renders "![alt](url)" as "[image: alt] url" (URL immediately after
		// the badge in Entry.Text, wrapped only at render time). Associate that
		// adjacent image path/URL as the load target while keeping the badge token.
		after := strings.TrimLeft(rest[i+end+1:], " \t")
		nextTok := after
		if sp := strings.IndexAny(nextTok, " \t\n\r"); sp >= 0 {
			nextTok = nextTok[:sp]
		}
		nextClean := strings.TrimRight(nextTok, ",;")
		isImgRef := strings.HasPrefix(nextClean, "http://") || strings.HasPrefix(nextClean, "https://") ||
			strings.HasPrefix(nextClean, "file://") || IsImagePath(nextClean)
		if isImgRef {
			if strings.HasPrefix(nextClean, "http://") || strings.HasPrefix(nextClean, "https://") {
				ref.Kind, ref.Value = "url", nextClean
			} else {
				ref.Kind, ref.Value = "path", nextClean
			}
			ref.Label = filepath.Base(strings.SplitN(nextClean, "?", 2)[0])
		}
		out = append(out, ref)
		rest = rest[i+end+1:]
	}

	// 2. Markdown ![alt](target) links.
	rest = text
	for {
		i := strings.Index(rest, "![")
		if i < 0 {
			break
		}
		closeAlt := strings.IndexByte(rest[i:], ']')
		if closeAlt < 0 || i+closeAlt+1 >= len(rest) || rest[i+closeAlt+1] != '(' {
			rest = rest[i+2:]
			continue
		}
		closeParen := strings.IndexByte(rest[i+closeAlt+2:], ')')
		if closeParen < 0 {
			break
		}
		alt := rest[i+2 : i+closeAlt]
		inside := strings.TrimSpace(rest[i+closeAlt+2 : i+closeAlt+2+closeParen])
		token := rest[i : i+closeAlt+2+closeParen+1]
		target := inside
		if strings.HasPrefix(target, "<") {
			if gt := strings.IndexByte(target, '>'); gt > 0 {
				target = target[1:gt]
			}
		} else if f := strings.Fields(target); len(f) > 0 {
			target = f[0]
		}
		rest = rest[i+closeAlt+2+closeParen+1:]
		if target == "" {
			continue
		}
		ref := Ref{Token: token, Label: alt}
		switch {
		case strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://"):
			ref.Kind, ref.Value = "url", target
		default:
			ref.Kind, ref.Value = "path", target
		}
		if ref.Label == "" || ref.Label == target {
			ref.Label = filepath.Base(strings.SplitN(target, "?", 2)[0])
		}
		out = append(out, ref)
	}
	return out
}

// ExtractImageTokens pulls @path.png tokens that resolve to existing local image
// files out of prompt text and returns cleaned prompt text plus absolute paths.
func ExtractImageTokens(text, cwd string) (string, []string) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return text, nil
	}
	var paths []string
	kept := make([]string, 0, len(fields))
	for _, f := range fields {
		if strings.HasPrefix(f, "@") && len(f) > 1 {
			raw := strings.TrimPrefix(f, "@")
			if p, ok := ResolveLocalPath(raw, cwd); ok && IsImagePath(p) {
				if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
					paths = append(paths, p)
					continue
				}
			}
		}
		kept = append(kept, f)
	}
	return strings.Join(kept, " "), paths
}
