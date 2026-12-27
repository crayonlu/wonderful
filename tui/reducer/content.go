package reducer

import (
	"encoding/json"
	"fmt"
	"strings"
)

// contentBlock is the subset of an ACP content block needed to render text and
// image placeholders. Data is deliberately never decoded: raw base64 image
// bytes must never reach the terminal (0207 AC-207-06).
type contentBlock struct {
	Type      string         `json:"type"`
	Text      string         `json:"text"`
	MimeType  string         `json:"mimeType"`
	MediaType string         `json:"mediaType"`
	URI       string         `json:"uri"`
	Name      string         `json:"name"`
	Meta      map[string]any `json:"_meta"`
	Resource  *struct {
		URI      string `json:"uri"`
		MimeType string `json:"mimeType"`
	} `json:"resource"`
}

func textFromContent(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var one contentBlock
	if json.Unmarshal(raw, &one) == nil {
		return contentBlockText(one)
	}
	var arr []contentBlock
	if json.Unmarshal(raw, &arr) == nil {
		var b strings.Builder
		for _, it := range arr {
			t := contentBlockText(it)
			if t == "" {
				continue
			}
			if isImageContent(it) && b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(t)
		}
		return b.String()
	}
	return ""
}

func isImageContent(b contentBlock) bool {
	if b.Type == "image" {
		return true
	}
	return b.Type == "resource" && strings.HasPrefix(resourceMime(b), "image/")
}

func contentBlockText(b contentBlock) string {
	if isImageContent(b) {
		return imagePlaceholder(b)
	}
	return b.Text
}

// imagePlaceholder formats a deterministic, human-readable line such as
// "[image: image/png shot.png 640x480]" or "[image: image/png a1b2c3d4]".
func imagePlaceholder(b contentBlock) string {
	mime := firstNonEmptyStr(b.MimeType, b.MediaType, resourceMime(b))
	uri := firstNonEmptyStr(b.URI, b.Name, resourceURI(b))
	sha, width, height := "", uint32(0), uint32(0)
	if b.Meta != nil {
		sha, _ = b.Meta["com.wonderful/sha256"].(string)
		width = metaUint32(b.Meta["com.wonderful/width"])
		height = metaUint32(b.Meta["com.wonderful/height"])
	}
	if uri == "" || uri == "." {
		uri = shortSHA(sha)
	}
	var parts []string
	if mime != "" {
		parts = append(parts, mime)
	}
	if uri != "" {
		parts = append(parts, uri)
	}
	if width > 0 && height > 0 {
		parts = append(parts, fmt.Sprintf("%dx%d", width, height))
	}
	if len(parts) == 0 {
		return "[image]"
	}
	return "[image: " + strings.Join(parts, " ") + "]"
}

func resourceMime(b contentBlock) string {
	if b.Resource != nil {
		return b.Resource.MimeType
	}
	return ""
}

func resourceURI(b contentBlock) string {
	if b.Resource != nil {
		return b.Resource.URI
	}
	return ""
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func metaUint32(v any) uint32 {
	switch n := v.(type) {
	case float64:
		if n > 0 {
			return uint32(n)
		}
	case uint32:
		return n
	case int:
		if n > 0 {
			return uint32(n)
		}
	}
	return 0
}

func shortSHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}
