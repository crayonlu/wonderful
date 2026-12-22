package tokens

import (
	"unicode/utf8"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// CJK runes carry roughly one token per 1.5 runes versus one per four ASCII
// bytes. Encoding the difference as weighted bytes keeps one calibrated ratio
// valid for every script, so a Chinese prompt is not underestimated by the
// bytes/4 rule (grok and pi both use a fixed bytes/4).
const (
	cjkWeight   = 2.4
	otherWeight = 1.4
	// JSON is denser than prose: punctuation and short keys put it near two
	// bytes per token (Claude Code uses 2; deepseek prices per block).
	jsonWeight = 2.0
	// Structural framing. deepseek charges 4 tokens per block and 4 per role;
	// expressed as weighted bytes at the default 0.25 tokens/unit.
	blockUnits = 16.0
	roleUnits  = 16.0
)

// textUnits returns weighted bytes: 1 per ASCII byte, cjkWeight per CJK rune
// and otherWeight per other non-ASCII rune.
func textUnits(s string) float64 {
	var units float64
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case size == 1:
			units += 1
		case isCJK(r):
			units += cjkWeight
		default:
			units += otherWeight
		}
		i += size
	}
	return units
}

func isCJK(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x11FF: // Hangul Jamo
		return true
	case r >= 0x2E80 && r <= 0x9FFF: // CJK radicals, kana, unified ideographs
		return true
	case r >= 0xA960 && r <= 0xA97F: // Hangul Jamo Extended-A
		return true
	case r >= 0xAC00 && r <= 0xD7AF: // Hangul syllables
		return true
	case r >= 0xF900 && r <= 0xFAFF: // CJK compatibility ideographs
		return true
	case r >= 0xFF00 && r <= 0xFFEF: // halfwidth/fullwidth forms
		return true
	case r >= 0x20000 && r <= 0x3FFFF: // CJK extensions B..
		return true
	}
	return false
}

// itemUnits estimates one canonical message in weighted bytes, including the
// per-role and per-block framing every wire pays.
func itemUnits(m message.Message, imageTokens int) float64 {
	u := roleUnits
	switch v := m.(type) {
	case message.ItemUser:
		for _, c := range v.Content {
			u += blockUnits + textUnits(c.Text)
		}
		u += float64(len(v.Attachments)*imageTokens) / 0.25
	case message.ItemAssistant:
		for _, b := range v.Content {
			u += blockUnits + textUnits(b.Text)
		}
	case message.ItemToolCall:
		u += blockUnits + textUnits(v.Name) + jsonWeight*float64(len(v.Arguments))
	case message.ItemToolResult:
		for _, c := range v.Content {
			u += blockUnits + textUnits(c.Text)
		}
	case message.ItemSummary:
		u += blockUnits + textUnits(v.Text)
	case message.ItemUnknown:
		u += blockUnits + float64(len(v.Raw))
	}
	return u
}

// messagesUnits sums the weighted bytes of a conversation view.
func messagesUnits(msgs []message.Message, imageTokens int) float64 {
	var u float64
	for _, m := range msgs {
		u += itemUnits(m, imageTokens)
	}
	return u
}
