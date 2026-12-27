package reducer_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/tui/reducer"
)

const base64Sentinel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII="

func chunkUpdate(sid string, seq uint64, body string, replay bool) reducer.ServerUpdateMsg {
	return reducer.ServerUpdateMsg{
		SessionID: sid, Update: json.RawMessage(body), Seq: seq, IsReplay: replay,
	}
}

func TestUserMessageChunkImagePlaceholder(t *testing.T) {
	imageBlock := `{"type":"image","mimeType":"image/png","uri":"shot.png",` +
		`"data":"` + base64Sentinel + `",` +
		`"_meta":{"com.wonderful/sha256":"deadbeefcafe","com.wonderful/width":640,"com.wonderful/height":480}}`

	cases := []struct {
		name    string
		content string
		replay  bool
		want    string
	}{
		{
			name:    "live image object",
			content: imageBlock,
			want:    "[image: image/png shot.png 640x480]",
		},
		{
			name:    "replayed image object",
			content: imageBlock,
			replay:  true,
			want:    "[image: image/png shot.png 640x480]",
		},
		{
			name:    "sha fallback without uri",
			content: `{"type":"image","mimeType":"image/png","data":"` + base64Sentinel + `","_meta":{"com.wonderful/sha256":"a1b2c3d4e5f6","com.wonderful/width":640,"com.wonderful/height":480}}`,
			replay:  true,
			want:    "[image: image/png a1b2c3d4 640x480]",
		},
		{
			name:    "minimal image block",
			content: `{"type":"image","mimeType":"image/jpeg","name":"photo.jpg","data":"` + base64Sentinel + `"}`,
			want:    "[image: image/jpeg photo.jpg]",
		},
		{
			name:    "image resource",
			content: `{"type":"resource","resource":{"uri":"file:///tmp/cat.png","mimeType":"image/png"},"data":"` + base64Sentinel + `"}`,
			want:    "[image: image/png file:///tmp/cat.png]",
		},
		{
			name:    "text plus image array",
			content: `[{"type":"text","text":"describe this"},` + imageBlock + `]`,
			replay:  true,
			want:    "describe this\n[image: image/png shot.png 640x480]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"sessionUpdate":"user_message_chunk","content":` + tc.content + `}`
			base := reducer.NewState()
			before, err := json.Marshal(base)
			if err != nil {
				t.Fatal(err)
			}
			var seq uint64
			if !tc.replay {
				seq = 1
			}
			st, _ := reducer.Reduce(base, chunkUpdate("s1", seq, body, tc.replay))
			after, err := json.Marshal(base)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(before) {
				t.Fatalf("Reduce mutated input state: before=%s after=%s", before, after)
			}
			sm := sessionOf(t, st, "s1")
			if len(sm.Entries) != 1 || sm.Entries[0].Kind != reducer.EntryUser {
				t.Fatalf("entries = %+v, want one EntryUser", sm.Entries)
			}
			got := sm.Entries[0].Text
			if got != tc.want {
				t.Fatalf("EntryUser text = %q, want %q", got, tc.want)
			}
			if strings.Contains(got, base64Sentinel) || strings.Contains(got, "iVBOR") {
				t.Fatalf("base64 image data leaked into terminal text: %q", got)
			}
		})
	}
}
