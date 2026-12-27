package app

import "strings"

// imageContentBlock builds a metadata-only ACP image content block for
// session/update notifications (issue 0207 / AC-207-06). Raw image bytes or
// base64 data are never placed on the wire; clients render a placeholder.
func imageContentBlock(mimeType, uri, shaHex string, width, height uint32) map[string]any {
	block := map[string]any{"type": "image"}
	if mimeType != "" {
		block["mimeType"] = mimeType
	}
	short := shortSha(shaHex)
	if uri != "" {
		block["uri"] = uri
	} else if short != "" {
		block["uri"] = short
	}
	block["_meta"] = map[string]any{
		"com.wonderful/sha256": short,
		"com.wonderful/width":  width,
		"com.wonderful/height": height,
	}
	return block
}

// userImageUpdate wraps an image content block as an ACP user_message_chunk.
func userImageUpdate(sessionID string, content map[string]any) map[string]any {
	return map[string]any{
		"sessionId": sessionID,
		"update": map[string]any{
			"sessionUpdate": "user_message_chunk",
			"content":       content,
		},
	}
}

// shortSha returns the 8-character digest prefix used by placeholders.
func shortSha(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 8 {
		return s[:8]
	}
	return s
}
