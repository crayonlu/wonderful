package app

import (
	"image"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/crayonlu/wonderful/tui/shortcuts"
	"github.com/crayonlu/wonderful/tui/textutil"
)

func filepathBaseName(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// renderAttachmentChips builds the attachment chip row for `live` and records
// exact screen-X hit spans with a relative live-line index token for later Y resolution.
func (m *Model) renderAttachmentChips(key string, innerW, pad, totalW, liveIdx int) string {
	paths := m.attachmentsFor(key)
	if len(paths) == 0 || innerW < 12 {
		return ""
	}
	m.liveChipSpans = nil
	var b strings.Builder
	pos := 0
	writePlain := func(s, styled string) {
		b.WriteString(styled)
		pos += textutil.Width(s)
	}
	writePlain("Images: ", paint(m.cfg.Theme, "muted", false, "Images: "))
	for i, p := range paths {
		base := filepathBaseName(p)
		label := itoa(i+1) + ":" + textutil.Truncate(base, 18)
		chipPlain := "▣ " + label + " ×"
		if pos > 8 && pos+textutil.Width(chipPlain)+4 >= innerW {
			rem := "+" + itoa(len(paths)-i) + " more"
			writePlain(rem, paint(m.cfg.Theme, "muted", false, rem))
			break
		}
		if i > 0 {
			writePlain("  ", "  ")
		}
		start := pos
		namePart := "▣ " + label
		writePlain(namePart, paint(m.cfg.Theme, "accent", false, namePart))
		writePlain(" ", " ")
		rmStart := pos
		writePlain("×", paint(m.cfg.Theme, "muted", false, "×"))
		m.liveChipSpans = append(m.liveChipSpans, attachmentChipSpan{
			y: -(liveIdx + 1), x0: pad + start, x1: pad + pos - 1,
			removeX0: pad + rmStart, removeX: pad + rmStart + 1,
			key: key, index: i, path: p,
		})
	}
	return insetLine(textutil.Truncate(b.String(), innerW), pad, totalW)
}

func (m *Model) chipSpanAtResolved(x, y int) (attachmentChipSpan, bool) {
	for _, c := range m.chipSpans {
		sy := c.y
		if sy < 0 {
			sy = m.liveScreenStartY - sy - 1
		}
		if sy == y && x >= c.x0 && x <= c.x1 {
			c.y = sy
			return c, true
		}
	}
	return attachmentChipSpan{}, false
}

func (m *Model) handleImageViewerKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	card := m.imgViewer
	if card == nil {
		return m, nil
	}
	switch {
	case isSettingsEsc(k) || k.String() == "q":
		m.imgViewer = nil
		return m, nil
	case isSubmitKey(k) || k.String() == "o":
		return m, m.openCardInSystemViewerCmd(card)
	case k.String() == "y":
		return m, m.copyCardImageCmd(card)
	case k.String() == "p":
		return m, m.copyCardPathCmd(card)
	}
	return m, nil
}

func (m *Model) handleImageViewerClick(v tea.MouseClickMsg) tea.Cmd {
	card := m.imgViewer
	if card == nil {
		return nil
	}
	b := card.box
	if v.Y < b.Y || v.Y >= b.Y+b.H || v.X < b.X || v.X >= b.X+b.W {
		m.imgViewer = nil
		return nil
	}
	// Top-right [✗] close.
	if v.Y == b.Y && v.X >= m.viewerCloseX0 && v.X < m.viewerCloseX1 {
		m.imgViewer = nil
		return nil
	}
	if v.Y == m.viewerBtnY {
		switch {
		case v.X >= m.viewerOpenX0 && v.X < m.viewerOpenX1:
			return m.openCardInSystemViewerCmd(card)
		case v.X >= m.viewerCopyX0 && v.X < m.viewerCopyX1:
			return m.copyCardImageCmd(card)
		case v.X >= m.viewerPathX0 && v.X < m.viewerPathX1:
			return m.copyCardPathCmd(card)
		}
	}
	return nil
}

func (m *Model) imageViewerFooterHints() []shortcuts.Hint {
	return []shortcuts.Hint{
		{Keys: "Enter/o", Label: "open", Pinned: true},
		{Keys: "y", Label: "copy image"},
		{Keys: "p", Label: "copy path"},
		{Keys: "Esc", Label: "close", Pinned: true},
	}
}

// renderHoverCardOverlay draws the floating non-modal hover preview card above
// the transcript/composer and records its image area rectangle for tea.Image.
func (m *Model) renderHoverCardOverlay(lines []string, width, height int) {
	card := m.hoverCard
	if card == nil || m.imgViewer != nil || m.modalOverlayCapturingKeys() || m.paletteKind != paletteNone {
		return
	}
	inner := m.contentWidth(width)
	pad := m.layoutPad(width)
	maxAreaW := minInt(48, maxInt(inner-6, 12))
	maxAreaH := minInt(12, maxInt(m.composerTop-8, 3))
	areaW := minInt(maxAreaW, maxInt(inner/2, 20))
	if width < 50 {
		areaW = maxAreaW
	}
	areaH := maxAreaH
	if areaH > 10 {
		areaH = 10
	}
	cardH := areaH + 4 // top border + image rows + caption + bottom border
	cardW := areaW + 4
	innerCardW := cardW - 2
	if cardH >= m.composerTop-2 || cardW >= width-2 {
		return // screen too small for floating hover preview
	}

	// Place above the hovered point when possible, otherwise below.
	y0 := m.hoverY - cardH - 1
	if y0 < 2 {
		y0 = m.hoverY + 1
	}
	minY := 2
	maxY := maxInt(minY, m.composerTop-cardH-1)
	y0 = minInt(maxInt(y0, minY), maxY)
	x0 := minInt(maxInt(m.hoverX-areaW/2, pad), maxInt(pad, width-pad-cardW))

	th := m.cfg.Theme
	borderPaint := func(s string) string { return paint(th, "border", false, s) }
	title := card.target.label
	if title == "" {
		title = "image preview"
	}
	titleShow := textutil.Truncate(title, maxInt(cardW-10, 4))
	titleW := textutil.Width(titleShow)
	dashes := maxInt(cardW-6-titleW, 1)
	topBorder := borderPaint("┌─ ") + paint(th, "accent", true, titleShow) +
		borderPaint(" "+strings.Repeat("─", dashes)+"─┐")

	for i := 0; i < cardH; i++ {
		y := y0 + i
		if y < 0 || y >= len(lines)-1 {
			continue
		}
		var content string
		switch {
		case i == 0:
			lines[y] = overlayBgLine(th, insetLine(topBorder, x0, width), width)
			continue
		case i == cardH-1:
			lines[y] = overlayBgLine(th, insetLine(borderPaint("└"+strings.Repeat("─", innerCardW)+"┘"), x0, width), width)
			continue
		case i == cardH-2:
			capText := "Click to pin preview"
			if card.loading {
				capText = "Loading image…"
			} else if card.err != "" {
				capText = textutil.Truncate(card.err, innerCardW-2)
			} else if card.img != nil {
				b := card.img.Bounds()
				capText = itoa(b.Dx()) + "x" + itoa(b.Dy()) + " · Click to pin · Esc hide"
			}
			slot := "muted"
			if card.err != "" {
				slot = "danger"
			}
			content = borderPaint("│") + paint(th, slot, false, textutil.Pad(" "+textutil.Truncate(capText, maxInt(innerCardW-2, 1)), innerCardW)) + borderPaint("│")
		default:
			content = borderPaint("│") + strings.Repeat(" ", innerCardW) + borderPaint("│")
		}
		lines[y] = overlayBgLine(th, insetLine(content, x0, width), width)
	}

	card.box = overlayBounds{X: x0, Y: y0, W: cardW, H: cardH}
	if card.img != nil && !card.loading {
		r := image.Rect(x0+2, y0+1, x0+2+maxInt(innerCardW-2, 1), y0+1+areaH)
		m.hoverImgRect = &r
	}
}

// renderImageViewerOverlay builds a centered pinned image modal overlay and
// records exact image/button rectangles for tea.Image and mouse clicks.
func (m *Model) renderImageViewerOverlay(width, height int) []string {
	th := m.cfg.Theme
	card := m.imgViewer
	m.modalBounds = overlayBounds{}
	avail := modalAvailHeight(height, m.composerTop)
	boxW := modalWidthCapped(width, modalMaxWidth+6)
	if boxW < 24 {
		// Tiny width: plain compact summary above composer.
		out := make([]string, height)
		top := maxInt(2, avail-4)
		msg := "Image preview (too narrow for thumbnail)"
		if card.err != "" {
			msg = card.err
		}
		out[top] = textutil.Truncate(msg, width)
		out[top+1] = textutil.Truncate("Enter open · y copy · Esc close", width)
		return out
	}
	left := maxInt((width-boxW)/2, 0)
	top := 2
	limitY := modalAvailHeight(height, m.composerTop)
	boxH := maxInt(limitY-top-1, 8)
	if top+boxH > limitY {
		boxH = maxInt(limitY-top, 6)
	}
	innerW := boxW - 2
	innerCount := maxInt(boxH-2, 4)
	// Inner rows: i=0 blank, i=1 title/source, i=2 blank, image rows (imgAreaH),
	// then 1 blank, 1 button row, 1 trailing blank -> total innerCount.
	imgAreaH := maxInt(innerCount-6, 2)
	imgAreaW := maxInt(innerW-4, 4)

	borderPaint := func(s string) string { return paint(th, "border", false, s) }
	// Build exact top border using same math as settings for crisp alignment.
	title := card.target.label
	if title == "" {
		title = "image"
	}
	suffixW := textutil.Width(" [✗] ─┐")
	titleShow := textutil.Truncate(title, maxInt(boxW-14, 4))
	titleW := textutil.Width(titleShow)
	dCount := maxInt(boxW-4-titleW-suffixW, 1)
	topBorder := leftSpaces(left) + borderPaint("┌─ ") + paint(th, "", true, titleShow) +
		borderPaint(" "+strings.Repeat("─", dCount)) + paint(th, "muted", false, " [✗]") + borderPaint(" ─┐")
	m.viewerCloseX0 = left + boxW - suffixW + 1
	m.viewerCloseX1 = m.viewerCloseX0 + 3

	out := make([]string, height)
	out[top] = topBorder

	m.viewerImgRect = nil
	imgStartRow := top + 4 // after i=0 blank, i=1 title, i=2 blank
	for i := 0; i < innerCount; i++ {
		y := top + 1 + i
		if y < 0 || y >= len(out)-1 {
			continue
		}
		var row string
		switch {
		case i == 1: // title / source label row
			sub := card.target.source
			if sub == "local" {
				sub = card.target.value
			}
			row = "  " + paint(th, "muted", false, textutil.Truncate(title+" · "+sub, innerW-4))
		case i == innerCount-2: // button row (after image rows + 1 blank)
			openLbl := "[Open]"
			copyLbl := "[Copy image]"
			pathLbl := "[Copy path]"
			m.viewerBtnY = y
			relStart := 3
			m.viewerOpenX0 = left + 1 + relStart
			m.viewerOpenX1 = m.viewerOpenX0 + textutil.Width(openLbl)
			relCopy := relStart + textutil.Width(openLbl) + 3
			m.viewerCopyX0 = left + 1 + relCopy
			m.viewerCopyX1 = m.viewerCopyX0 + textutil.Width(copyLbl)
			relPath := relCopy + textutil.Width(copyLbl) + 3
			m.viewerPathX0 = left + 1 + relPath
			m.viewerPathX1 = m.viewerPathX0 + textutil.Width(pathLbl)
			row = paint(th, "accent", true, "   "+openLbl) + paint(th, "muted", false, "   ") +
				paint(th, "accent", false, copyLbl) + paint(th, "muted", false, "   ") +
				paint(th, "accent", false, pathLbl) + paint(th, "muted", false, "   Esc close")
		default:
			row = ""
		}
		padded := textutil.Pad(textutil.Truncate(row, innerW), innerW)
		out[y] = leftSpaces(left) + borderPaint("│") + padded + borderPaint("│")
	}
	bottomY := top + boxH - 1
	if bottomY < len(out) {
		out[bottomY] = leftSpaces(left) + borderPaint("└"+strings.Repeat("─", innerW)+"┘")
	}

	if card.loading {
		msg := "Loading image…"
		y := imgStartRow + imgAreaH/2
		if y < len(out) {
			out[y] = leftSpaces(left) + borderPaint("│") + centerLine(th, "muted", false, msg, innerW) + borderPaint("│")
		}
	} else if card.err != "" {
		y := imgStartRow + imgAreaH/2
		if y < len(out) {
			out[y] = leftSpaces(left) + borderPaint("│") + centerLine(th, "danger", false, textutil.Truncate(card.err, innerW-4), innerW) + borderPaint("│")
		}
	} else if card.img != nil {
		r := image.Rect(left+3, imgStartRow, left+3+imgAreaW, imgStartRow+imgAreaH)
		m.viewerImgRect = &r
	}
	card.box = overlayBounds{X: left, Y: top, W: boxW, H: boxH}
	return out
}

// viewImages builds Bubble Tea native image overlays for visible previews.
func (m *Model) viewImages() []tea.Image {
	w, h := m.size.Width, m.size.Height
	if w < 1 || h < 1 {
		return nil
	}
	screen := image.Rect(0, 0, w, h)
	var out []tea.Image
	add := func(img image.Image, key string, r *image.Rectangle) {
		if img == nil || r == nil {
			return
		}
		clip := r.Intersect(screen)
		if clip.Empty() {
			return
		}
		out = append(out, tea.Image{
			Image: img, Key: key,
			X: r.Min.X, Y: r.Min.Y, Width: r.Dx(), Height: r.Dy(),
			Fit: tea.FitContain, Clip: &clip,
		})
	}
	if m.imgViewer != nil {
		add(m.imgViewer.img, m.imgViewer.target.key, m.viewerImgRect)
	} else if m.hoverCard != nil {
		add(m.hoverCard.img, m.hoverCard.target.key, m.hoverImgRect)
	}
	return out
}
