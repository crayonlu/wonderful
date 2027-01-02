package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/crayonlu/wonderful/tui/media"
	"github.com/crayonlu/wonderful/tui/reducer"
	"github.com/crayonlu/wonderful/tui/textutil"
)

// imageRefTarget describes a resolvable image for preview loading.
type imageRefTarget struct {
	key    string // unique cache identity
	source string // "local" (file path), "rpc" (session attachment store), "url"
	value  string // file path, sha/path lookup token, or http URL
	sid    string // session ID for RPC lookup
	sha    string // sha256 prefix for RPC lookup (kind "rpc" via sha)
	label  string
}

type attachmentChipSpan struct {
	y                 int
	x0, x1            int    // full chip clickable span (hover preview / open viewer)
	removeX0, removeX int    // [x] remove button span
	key               string // attachment key (session ID or "dash")
	index             int
	path              string
}

type imagePreviewCard struct {
	target  imageRefTarget
	img     image.Image
	loading bool
	err     string
	pinned  bool
	anchorX int
	anchorY int
	box     overlayBounds
}

type imageLoadedMsg struct {
	key string
	img image.Image
	err error
}

type hoverSettleMsg struct{ target imageRefTarget }

type clipboardImagePasteMsg struct {
	key       string // attachment target key ("dash" or session ID)
	imagePath string
	text      string
	err       error
}

type imageCopyResultMsg struct{ err error }

type imageOpenResultMsg struct{ err error }

func (m *Model) attachmentMapKey() string {
	if m.state.View == reducer.ViewDashboard {
		return "dash"
	}
	return m.activeSessionID()
}

func (m *Model) attachmentsFor(key string) []string {
	if m.promptAttachments == nil {
		return nil
	}
	return m.promptAttachments[key]
}

func (m *Model) addAttachment(key, path string) {
	path = strings.TrimSpace(path)
	if key == "" || path == "" {
		return
	}
	if m.promptAttachments == nil {
		m.promptAttachments = map[string][]string{}
	}
	for _, p := range m.promptAttachments[key] {
		if p == path {
			m.setNotice("Image already attached: " + filepath.Base(path))
			return
		}
	}
	if len(m.promptAttachments[key]) >= 10 {
		m.setNotice("Maximum 10 images per message")
		return
	}
	m.promptAttachments[key] = append(m.promptAttachments[key], path)
	n := len(m.promptAttachments[key])
	m.setNotice("Attached image: " + filepath.Base(path) + " (" + itoa(n) + " total) · Enter to send · Backspace on empty draft removes")
}

func (m *Model) removeLastAttachment(key string) bool {
	if len(m.promptAttachments[key]) == 0 {
		return false
	}
	m.promptAttachments[key] = m.promptAttachments[key][:len(m.promptAttachments[key])-1]
	m.setNotice("Removed image attachment (" + itoa(len(m.promptAttachments[key])) + " left)")
	return true
}

func itoa(n int) string { return strconv.Itoa(n) }

// pastedImagePaths returns image file paths when every non-empty line of pasted
// text is an existing local image file (e.g. copying image files in Finder).
func pastedImagePaths(content, cwd string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		line = strings.Trim(strings.TrimSpace(line), `"'`)
		if line == "" {
			continue
		}
		p, ok := media.ResolveLocalPath(line, cwd)
		if !ok || !media.IsImagePath(p) {
			return nil
		}
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			return nil
		}
		out = append(out, p)
	}
	if len(out) == 0 || len(out) > 10 {
		return nil
	}
	return out
}

func (m *Model) attachImageByPathArg(sid, arg string) {
	arg = strings.Trim(strings.TrimSpace(arg), `"'`)
	if arg == "" {
		m.setNotice("Usage: /attach <image path> (or Alt+V paste image)")
		return
	}
	cwd := m.sessionCwdForMedia(sid)
	if m.state.View == reducer.ViewDashboard {
		cwd = m.dashboardCompletionCwd()
	}
	p, ok := media.ResolveLocalPath(arg, cwd)
	if !ok || !media.IsImagePath(p) {
		m.setNotice("Not a supported image path (png/jpg/jpeg/gif/webp): " + arg)
		return
	}
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		m.setNotice("Image file not found: " + p)
		return
	}
	m.addAttachment(m.attachmentMapKey(), p)
}

// preparePromptWithAttachments merges chip attachments and @image.png tokens
// into ACP prompt blocks. Plain prompts without images return unchanged text.
func (m *Model) preparePromptWithAttachments(sid, text string) (string, []map[string]any) {
	cwd := m.sessionCwdForMedia(sid)
	_, tokenPaths := media.ExtractImageTokens(text, cwd)
	chipPaths := m.attachmentsFor(sid)
	if len(chipPaths) == 0 && len(tokenPaths) == 0 {
		return text, []map[string]any{{"type": "text", "text": text}}
	}
	cleanText, _ := media.ExtractImageTokens(text, cwd)
	var paths []string
	seen := map[string]bool{}
	for _, p := range append(append([]string(nil), chipPaths...), tokenPaths...) {
		if !seen[p] && len(paths) < 10 {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return text, []map[string]any{{"type": "text", "text": text}}
	}
	if m.promptAttachments != nil {
		delete(m.promptAttachments, sid)
	}
	if cleanText == "" {
		cleanText = "Describe the attached image(s)."
	}
	blocks := []map[string]any{{"type": "text", "text": cleanText}}
	for _, p := range paths {
		blocks = append(blocks, map[string]any{
			"type":     "image",
			"uri":      filepath.Base(p),
			"mimeType": media.MimeForPath(p),
			"name":     filepath.Base(p),
			"_meta":    map[string]any{"com.wonderful/localPath": p},
		})
	}
	return cleanText, blocks
}

// imageTargetForRef resolves a parsed media.Ref to a loadable target using local
// file access first and session-scoped image RPC fallback for stored attachments.
func (m *Model) imageTargetForRef(ref media.Ref, sid, cwd string) (imageRefTarget, bool) {
	switch ref.Kind {
	case "url":
		return imageRefTarget{key: "url:" + ref.Value, source: "url", value: ref.Value, label: ref.Label}, true
	case "sha":
		return imageRefTarget{key: "sha:" + sid + ":" + ref.Value, source: "rpc", value: ref.Value, sha: ref.Value, sid: sid, label: ref.Label}, true
	default: // path
		if p, ok := media.ResolveLocalPath(ref.Value, cwd); ok {
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
				return imageRefTarget{key: "file:" + p, source: "local", value: p, label: firstNonEmpty(ref.Label, filepath.Base(p))}, true
			}
		}
		// Stored session attachment (original file moved or live basename ref).
		return imageRefTarget{key: "rpcp:" + sid + ":" + ref.Value, source: "rpc", value: ref.Value, sid: sid, label: ref.Label}, true
	}
}

type badgeScreenSpan struct {
	ry, ey  int
	startX  int
	endX    int
	lastW   int
	tokText string
}

// stripTranscriptInset removes leading spaces and a transcript band glyph
// ("│ " or "▎ ") so wrapped badge fragments can be joined without border text.
func stripTranscriptInset(s string) (string, int) {
	left := len(s) - len(strings.TrimLeft(s, " "))
	rest := s[left:]
	if strings.HasPrefix(rest, "│") || strings.HasPrefix(rest, "▎") {
		rest = rest[3:]
		sp := len(rest) - len(strings.TrimLeft(rest, " "))
		left += 3 + sp
		rest = rest[sp:]
	}
	return rest, textutil.Width(s[:left])
}

func refHasConcreteTarget(r media.Ref) bool {
	switch r.Kind {
	case "url", "sha":
		return r.Value != ""
	default:
		return strings.Contains(r.Value, "/") || strings.HasPrefix(r.Value, "file://") || media.IsImagePath(r.Value)
	}
}

func (s badgeScreenSpan) hit(x, y int) bool {
	if y < s.ry || y > s.ey {
		return false
	}
	switch {
	case s.ry == s.ey:
		return x >= s.startX-1 && x <= s.endX+1
	case y == s.ry:
		return x >= s.startX-1
	case y == s.ey:
		return x <= s.lastW+1
	default:
		return true
	}
}

// imageTokenSpanAt resolves a click/hover on an image badge or markdown link in
// the transcript, tolerating badges and URLs that wrap across multiple rows.
func (m *Model) imageTokenSpanAt(x, y int) (imageRefTarget, bool) {
	if y < 0 || y >= len(m.lastRenderedLines) || m.state.View != reducer.ViewSession {
		return imageRefTarget{}, false
	}
	sid := m.activeSessionID()
	cwd := m.sessionCwdForMedia(sid)
	entryID := m.transcriptRowEntry[y]
	lo, hi := y, y
	if entryID != "" {
		for lo > 0 && m.transcriptRowEntry[lo-1] == entryID {
			lo--
		}
		for hi+1 < len(m.lastRenderedLines) && m.transcriptRowEntry[hi+1] == entryID {
			hi++
		}
	}
	contents := make([]string, 0, hi-lo+1)
	x0s := make([]int, 0, hi-lo+1)
	rows := make([]int, 0, hi-lo+1)
	for r := lo; r <= hi; r++ {
		c, off := stripTranscriptInset(xansi.Strip(m.lastRenderedLines[r]))
		contents = append(contents, strings.TrimRight(c, " "))
		x0s = append(x0s, off)
		rows = append(rows, r)
	}

	var text string
	sm := m.state.Sessions[sid]
	if sm != nil && entryID != "" {
		for i := range sm.Entries {
			if sm.Entries[i].ID == entryID {
				text = sm.Entries[i].Text
				break
			}
		}
	}
	erefs := media.ParseImageRefs(text)

	var spans []badgeScreenSpan
	for i := 0; i < len(contents); i++ {
		startByte := strings.Index(contents[i], "[image:")
		closeCh := byte(']')
		if startByte < 0 {
			startByte = strings.Index(contents[i], "![")
			closeCh = ')'
		}
		if startByte < 0 {
			continue
		}
		var b strings.Builder
		ey := i
		lastFrag := ""
		endByte := -1
		for j := i; j < len(contents) && j <= i+16; j++ {
			part := contents[j]
			if j == i {
				part = part[startByte:]
			} else {
				part = strings.TrimLeft(part, " ")
			}
			if end := strings.IndexByte(part, closeCh); end >= 0 {
				b.WriteString(part[:end+1])
				ey = j
				lastFrag = part[:end+1]
				endByte = end + 1
				break
			}
			b.WriteString(part)
		}
		if endByte < 0 {
			continue
		}
		sx := x0s[i] + textutil.Width(contents[i][:startByte])
		ex := sx + textutil.Width(lastFrag)
		if ey != i {
			trimmedLeft := strings.TrimLeft(contents[ey], " ")
			leftW := textutil.Width(contents[ey]) - textutil.Width(trimmedLeft)
			ex = x0s[ey] + leftW + textutil.Width(lastFrag)
		}
		spans = append(spans, badgeScreenSpan{
			ry: rows[i], ey: rows[ey], startX: sx, endX: ex, lastW: ex, tokText: b.String(),
		})
	}

	for bi, sp := range spans {
		if !sp.hit(x, y) {
			continue
		}
		var chosen media.Ref
		hasChosen := false
		if srefs := media.ParseImageRefs(sp.tokText); len(srefs) > 0 {
			chosen, hasChosen = srefs[0], true
		}
		// Prefer the source Entry.Text ref (holds adjacent URL for Glamour's
		// "[image: alt] url" rendering, or raw markdown target in raw mode).
		matchIdx := -1
		for ei, er := range erefs {
			if er.Label == chosen.Label && refHasConcreteTarget(er) {
				matchIdx = ei
				break
			}
		}
		if matchIdx < 0 {
			concreteCount := 0
			for _, er := range erefs {
				if !refHasConcreteTarget(er) {
					continue
				}
				if concreteCount == bi {
					matchIdx = -2
					chosen = er
					hasChosen = true
					break
				}
				concreteCount++
			}
		}
		if matchIdx >= 0 {
			er := erefs[matchIdx]
			if chosen.Width > 0 {
				er.Width, er.Height = chosen.Width, chosen.Height
			}
			er.Token = sp.tokText
			chosen = er
			hasChosen = true
		}
		if hasChosen {
			return m.imageTargetForRef(chosen, sid, cwd)
		}
	}
	return imageRefTarget{}, false
}

func (m *Model) sessionCwdForMedia(sid string) string {
	if row, ok := m.state.Roster[sid]; ok && row.Cwd != "" {
		return row.Cwd
	}
	return m.cfg.Cwd
}

func (m *Model) chipSpanAt(x, y int) (attachmentChipSpan, bool) {
	return m.chipSpanAtResolved(x, y)
}

// previewTargetAt finds a previewable image target under (x, y) across
// attachment chips and transcript image tokens.
func (m *Model) previewTargetAt(x, y int) (imageRefTarget, bool) {
	if c, ok := m.chipSpanAt(x, y); ok {
		return imageRefTarget{
			key: "file:" + c.path, source: "local", value: c.path,
			label: filepath.Base(c.path),
		}, true
	}
	return m.imageTokenSpanAt(x, y)
}

func (m *Model) loadImageCmd(t imageRefTarget) tea.Cmd {
	if m.imgInflight == nil {
		m.imgInflight = map[string]bool{}
	}
	if m.imgCache != nil {
		if _, ok := m.imgCache[t.key]; ok {
			return nil // already cached; caller uses cached image immediately
		}
	}
	if m.imgInflight[t.key] {
		return nil // already fetching
	}
	m.imgInflight[t.key] = true

	switch t.source {
	case "local":
		val := t.value
		return func() tea.Msg {
			img, err := media.DecodeFile(val)
			return imageLoadedMsg{key: t.key, img: img, err: err}
		}
	case "rpc":
		tr := m.tr
		sid, val, sha := t.sid, t.value, t.sha
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			params := map[string]any{"sessionId": sid}
			if sha != "" {
				params["sha256"] = sha
			} else {
				params["path"] = val
			}
			var res struct {
				Data string `json:"data"`
			}
			if err := tr.Call(ctx, "_com.wonderful/session/image", params, &res); err != nil {
				return imageLoadedMsg{key: t.key, err: err}
			}
			raw, err := base64.StdEncoding.DecodeString(res.Data)
			if err != nil {
				return imageLoadedMsg{key: t.key, err: err}
			}
			img, err := media.DecodeBytes(raw)
			return imageLoadedMsg{key: t.key, img: img, err: err}
		}
	default: // remote http(s) URL
		u := t.value
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			if err != nil {
				return imageLoadedMsg{key: t.key, err: err}
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return imageLoadedMsg{key: t.key, err: err}
			}
			defer resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return imageLoadedMsg{key: t.key, err: errors.New("image download status " + resp.Status)}
			}
			raw, err := io.ReadAll(io.LimitReader(resp.Body, media.MaxFileBytes))
			if err != nil {
				return imageLoadedMsg{key: t.key, err: err}
			}
			img, err := media.DecodeBytes(raw)
			return imageLoadedMsg{key: t.key, img: img, err: err}
		}
	}
}

func (m *Model) handleImageLoaded(v imageLoadedMsg) {
	if m.imgInflight != nil {
		delete(m.imgInflight, v.key)
	}
	if v.img != nil && v.err == nil {
		if m.imgCache == nil {
			m.imgCache = map[string]image.Image{}
		}
		if len(m.imgCache) >= 16 {
			for k := range m.imgCache {
				delete(m.imgCache, k)
				break
			}
		}
		m.imgCache[v.key] = v.img
	}
	for _, card := range []*imagePreviewCard{m.hoverCard, m.imgViewer} {
		if card != nil && card.target.key == v.key {
			card.loading = false
			card.img = v.img
			if v.err != nil {
				card.err = oneLineText(v.err.Error())
			}
		}
	}
}

func (m *Model) handleMouseMotion(v tea.MouseMotionMsg) tea.Cmd {
	m.hoverX, m.hoverY = v.X, v.Y
	if !m.hoverPreviewOn || m.overlayCapturesMouse() || m.helpOpen || m.settings != nil ||
		m.imgViewer != nil || m.paletteKind != paletteNone {
		m.hoverCard = nil
		m.hoverKey = ""
		return nil
	}
	t, ok := m.previewTargetAt(v.X, v.Y)
	if !ok {
		m.hoverCard = nil
		m.hoverKey = ""
		return nil
	}
	if t.key == m.hoverKey {
		return nil // already previewing or settle timer already armed
	}
	m.hoverKey = t.key
	m.hoverCard = nil
	// Cached images preview instantly; uncached previews settle after 120 ms so
	// fast pointer sweeps do not flash cards across the screen.
	if m.imgCache != nil {
		if _, cached := m.imgCache[t.key]; cached {
			m.showHoverCard(t)
			return nil
		}
	}
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return hoverSettleMsg{target: t} })
}

func (m *Model) showHoverCard(t imageRefTarget) {
	card := &imagePreviewCard{
		target: t, pinned: false, anchorX: m.hoverX, anchorY: m.hoverY,
	}
	if m.imgCache != nil {
		if img, ok := m.imgCache[t.key]; ok {
			card.img = img
			card.loading = false
		} else {
			card.loading = true
		}
	} else {
		card.loading = true
	}
	m.hoverCard = card
}

func (m *Model) handleHoverSettle(v hoverSettleMsg) tea.Cmd {
	if !m.hoverPreviewOn || m.hoverKey != v.target.key || m.overlayCapturesMouse() || m.imgViewer != nil {
		return nil
	}
	m.showHoverCard(v.target)
	return m.loadImageCmd(v.target)
}

func (m *Model) openImageViewer(t imageRefTarget) tea.Cmd {
	m.hoverCard = nil
	m.hoverKey = ""
	card := &imagePreviewCard{target: t, pinned: true, loading: true}
	if m.imgCache != nil {
		if img, ok := m.imgCache[t.key]; ok {
			card.img = img
			card.loading = false
		}
	}
	m.imgViewer = card
	return m.loadImageCmd(t)
}

func (m *Model) mediaTempFileFor(card *imagePreviewCard) (string, error) {
	if card == nil {
		return "", errors.New("WF8127: no image to open")
	}
	if card.target.source == "local" {
		if st, err := os.Stat(card.target.value); err == nil && st.Mode().IsRegular() {
			return card.target.value, nil
		}
	}
	if card.img == nil {
		return "", errors.New("WF8127: image is still loading")
	}
	if m.imgTempDir == "" {
		dir, err := os.MkdirTemp("", "wf-tui-media-*")
		if err != nil {
			return "", err
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", err
		}
		m.imgTempDir = dir
	}
	name := "preview-" + shortSafeName(card.target.label) + "-" + itoa(len(m.imgCache)+1) + ".png"
	path := filepath.Join(m.imgTempDir, name)
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	err = png.Encode(f, card.img)
	_ = f.Close()
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func shortSafeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
	if len(s) > 24 {
		s = s[:24]
	}
	if s == "" {
		s = "image"
	}
	return s
}

func (m *Model) openCardInSystemViewerCmd(card *imagePreviewCard) tea.Cmd {
	path, err := m.mediaTempFileFor(card)
	if err != nil {
		m.setNotice(err.Error())
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var cmd *exec.Cmd
		if runtime.GOOS == "darwin" {
			cmd = exec.CommandContext(ctx, "open", path)
		} else {
			cmd = exec.CommandContext(ctx, "xdg-open", path)
		}
		err := cmd.Run()
		return imageOpenResultMsg{err: err}
	}
}

func (m *Model) copyCardImageCmd(card *imagePreviewCard) tea.Cmd {
	if card == nil || card.img == nil {
		return nil
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, card.img); err != nil {
		m.setNotice(err.Error())
		return nil
	}
	data := buf.Bytes()
	return func() tea.Msg {
		err := media.WriteImagePNG(context.Background(), data)
		return imageCopyResultMsg{err: err}
	}
}

func (m *Model) copyCardPathCmd(card *imagePreviewCard) tea.Cmd {
	path := card.target.value
	if card.target.source == "rpc" || card.target.source == "url" {
		if p, err := m.mediaTempFileFor(card); err == nil {
			path = p
		}
	}
	return m.copyTextCmd(path, "Copied image path")
}

func (m *Model) copyTextCmd(text, okNotice string) tea.Cmd {
	fn := m.cfg.CopyFunc
	if fn == nil {
		fn = defaultCopyFunc
	}
	if err := fn(text); err != nil {
		m.setNotice("WF0842: clipboard unavailable — " + err.Error())
		return nil
	}
	m.setNotice(okNotice)
	return nil
}

// pasteClipboardMediaCmd handles Alt+V: prefers clipboard image (saved to a
// per-TUI temp dir), otherwise pastes plain clipboard text into the draft.
func (m *Model) pasteClipboardMediaCmd(key string) tea.Cmd {
	if m.imgTempDir == "" {
		if dir, err := os.MkdirTemp("", "wf-tui-clip-*"); err == nil {
			m.imgTempDir = dir
		}
	}
	dir := m.imgTempDir
	pasteFn := m.cfg.PasteMediaFunc
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if pasteFn != nil {
			data, txt, err := pasteFn(ctx)
			if len(data) > 0 && dir != "" {
				tmp := filepath.Join(dir, "clip-"+itoa(time.Now().Nanosecond())+".png")
				if werr := os.WriteFile(tmp, data, 0o600); werr == nil {
					return clipboardImagePasteMsg{key: key, imagePath: tmp}
				}
			}
			if strings.TrimSpace(txt) != "" {
				return clipboardImagePasteMsg{key: key, text: txt}
			}
			if err != nil {
				return clipboardImagePasteMsg{key: key, err: err}
			}
			return clipboardImagePasteMsg{key: key, err: errors.New("WF8124: clipboard is empty")}
		}
		data, imgErr := media.ReadImagePNG(ctx)
		if imgErr == nil && len(data) > 0 && dir != "" {
			tmp := filepath.Join(dir, "clip-"+itoa(time.Now().Nanosecond())+".png")
			if err := os.WriteFile(tmp, data, 0o600); err == nil {
				return clipboardImagePasteMsg{key: key, imagePath: tmp}
			}
		}
		txt, txtErr := media.ReadTextClipboard(ctx)
		if txtErr == nil && strings.TrimSpace(txt) != "" {
			return clipboardImagePasteMsg{key: key, text: txt}
		}
		if imgErr != nil {
			return clipboardImagePasteMsg{key: key, err: imgErr}
		}
		return clipboardImagePasteMsg{key: key, err: errors.New("WF8124: clipboard is empty")}
	}
}
