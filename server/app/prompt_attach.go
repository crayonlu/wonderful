package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/server/proto"
)

const maxPromptImageBytes = 16 << 20 // matches wfattach DefaultConfig MaxInputBytes

// collectPromptImagePaths turns session/prompt image blocks into local file
// paths for runtime ingestion. Base64 data (when present) is decoded to a temp
// file cleaned up after the turn; uri local paths are resolved against cwd.
func collectPromptImagePaths(blocks []promptBlock, cwd string) (paths []string, cleanup func()) {
	var temps []string
	cleanup = func() {
		for _, t := range temps {
			_ = os.Remove(t)
		}
	}
	for _, b := range blocks {
		if b.Type != "image" {
			continue
		}
		if b.Meta != nil {
			if lp, ok := b.Meta["com.wonderful/localPath"].(string); ok {
				if p := localImagePath(lp, cwd); p != "" {
					paths = append(paths, p)
					continue
				}
			}
		}
		if strings.TrimSpace(b.Data) != "" {
			raw, err := base64.StdEncoding.DecodeString(b.Data)
			if err != nil || len(raw) == 0 || len(raw) > maxPromptImageBytes {
				continue
			}
			ext := ".png"
			if b.MimeType == "image/jpeg" {
				ext = ".jpg"
			} else if b.MimeType == "image/webp" {
				ext = ".webp"
			}
			tmp, err := os.CreateTemp("", "wf-prompt-img-*"+ext)
			if err != nil {
				continue
			}
			if _, err := tmp.Write(raw); err != nil {
				_ = tmp.Close()
				_ = os.Remove(tmp.Name())
				continue
			}
			_ = tmp.Close()
			temps = append(temps, tmp.Name())
			paths = append(paths, tmp.Name())
			continue
		}
		if p := localImagePath(b.URI, cwd); p != "" {
			paths = append(paths, p)
		}
	}
	return paths, cleanup
}

func localImagePath(uri, cwd string) string {
	uri = strings.TrimSpace(uri)
	if uri == "" || strings.HasPrefix(uri, "data:") || strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") {
		return ""
	}
	if strings.HasPrefix(uri, "file://") {
		u, err := url.Parse(uri)
		if err != nil || u.Path == "" {
			return ""
		}
		uri = u.Path
	}
	if !filepath.IsAbs(uri) {
		if cwd == "" {
			return ""
		}
		uri = filepath.Join(cwd, uri)
	}
	uri = filepath.Clean(uri)
	st, err := os.Stat(uri)
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > maxPromptImageBytes {
		return ""
	}
	return uri
}

// rpcSessionImage serves one session-owned persisted attachment image by sha
// prefix or OriginalPath basename on explicit client request (ADR-0011).
// Never reads arbitrary filesystem paths and never broadcasts base64 updates.
func (s *Server) rpcSessionImage(raw json.RawMessage) (any, *proto.Error) {
	var p struct {
		SessionID string `json:"sessionId"`
		SHA256    string `json:"sha256"`
		Path      string `json:"path"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || strings.TrimSpace(p.SessionID) == "" ||
		(len(strings.TrimSpace(p.SHA256)) < 6 && strings.TrimSpace(p.Path) == "") {
		return nil, RPCError(-32602, "WF8110", "session/image", "sessionId and sha256 (>=6 hex) or path required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	drv, ok := s.reg.Driver(p.SessionID)
	if !ok {
		if err := s.reg.Resume(ctx, p.SessionID, ""); err != nil {
			return nil, RPCError(-32603, "WF8111", "session/image", "image not found on session")
		}
		drv, ok = s.reg.Driver(p.SessionID)
	}
	if !ok || drv == nil {
		return nil, RPCError(-32603, "WF8111", "session/image", "session unavailable")
	}
	sess := controlSessionOf(drv)
	if sess == nil {
		return nil, RPCError(-32603, "WF8111", "session/image", "session store unavailable")
	}
	wantSHA := strings.ToLower(strings.TrimSpace(p.SHA256))
	wantBase := ""
	if strings.TrimSpace(p.Path) != "" {
		wantBase = filepath.Base(filepath.Clean(strings.TrimSpace(p.Path)))
	}

	find := func(exactSHA bool) *message.ImageRef {
		for _, e := range sess.Entries(wfdurable.RootConversationID) {
			for _, item := range e.Model {
				u, ok := item.(message.ItemUser)
				if !ok {
					continue
				}
				for i := range u.Attachments {
					att := &u.Attachments[i]
					matchSHA := false
					if wantSHA != "" {
						if exactSHA {
							matchSHA = strings.EqualFold(att.Sha256, wantSHA)
						} else {
							matchSHA = strings.HasPrefix(strings.ToLower(att.Sha256), wantSHA)
						}
					}
					if matchSHA || (wantBase != "" && att.OriginalPath != "" && filepath.Base(att.OriginalPath) == wantBase) {
						return att
					}
				}
			}
		}
		return nil
	}
	var att *message.ImageRef
	if len(wantSHA) == 64 {
		att = find(true)
	}
	if att == nil {
		att = find(false)
	}
	if att == nil || len(att.Bytes) == 0 || len(att.Bytes) > 8<<20 {
		return nil, RPCError(-32603, "WF8111", "session/image", "image not found on session")
	}
	return map[string]any{
		"data":     base64.StdEncoding.EncodeToString(att.Bytes),
		"mimeType": att.Mime,
		"width":    att.Width,
		"height":   att.Height,
		"sha256":   att.Sha256,
	}, nil
}
