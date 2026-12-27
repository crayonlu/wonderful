package wire_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/server/proto"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func schemaDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../../specs/server")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func loadCompilers(t *testing.T) *jsonschema.Compiler {
	t.Helper()
	c := jsonschema.NewCompiler()
	dir := schemaDir(t)
	for _, name := range []string{"frame.schema.json", "methods.schema.json", "roster-entry.schema.json", "error-data.schema.json"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		var obj any
		if err := json.Unmarshal(b, &obj); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		id := "https://github.com/crayonlu/wonderful/specs/server/" + name
		if err := c.AddResource(id, obj); err != nil {
			t.Fatalf("add %s: %v", name, err)
		}
	}
	return c
}

func TestWireSchemasCompile(t *testing.T) {
	c := loadCompilers(t)
	for _, name := range []string{"frame.schema.json", "methods.schema.json", "roster-entry.schema.json", "error-data.schema.json"} {
		id := "https://github.com/crayonlu/wonderful/specs/server/" + name
		if _, err := c.Compile(id); err != nil {
			t.Fatalf("compile %s: %v", name, err)
		}
	}
}

func TestWireExamplesMatchGolden(t *testing.T) {
	c := loadCompilers(t)
	frame := mustCompile(t, c, "frame.schema.json")
	roster := mustCompile(t, c, "roster-entry.schema.json")
	errData := mustCompile(t, c, "error-data.schema.json")
	b, err := os.ReadFile(filepath.Join(schemaDir(t), "examples.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cat struct {
		Wire     string `json:"wire"`
		Examples []struct {
			Name   string          `json:"name"`
			Valid  bool            `json:"valid"`
			Schema string          `json:"schema"`
			Frame  json.RawMessage `json:"frame"`
		} `json:"examples"`
	}
	if err := json.Unmarshal(b, &cat); err != nil {
		t.Fatal(err)
	}
	if cat.Wire != proto.WireSchema {
		t.Fatalf("catalog wire = %q, want %q", cat.Wire, proto.WireSchema)
	}
	if len(cat.Examples) < 80 {
		t.Fatalf("expected >= 80 examples, got %d", len(cat.Examples))
	}
	for _, ex := range cat.Examples {
		sch := frame
		switch ex.Schema {
		case "roster-entry.schema.json":
			sch = roster
		case "error-data.schema.json":
			sch = errData
		}
		err := sch.Validate(mustDecode(t, ex.Frame))
		if ex.Valid && err != nil {
			t.Errorf("%s: expected schema-valid, got %v", ex.Name, err)
		}
		if !ex.Valid && err == nil {
			t.Errorf("%s: expected schema-invalid, passed", ex.Name)
		}
		// Every frame example must also agree with the runtime envelope check.
		if ex.Schema == "" {
			_, perr := proto.ParseMessage(ex.Frame)
			if ex.Valid && perr != nil {
				t.Errorf("%s: ParseMessage rejected valid example: %v", ex.Name, perr)
			}
			if !ex.Valid && perr == nil {
				t.Errorf("%s: ParseMessage accepted invalid example", ex.Name)
			}
		}
	}
}

func mustCompile(t *testing.T, c *jsonschema.Compiler, name string) *jsonschema.Schema {
	t.Helper()
	s, err := c.Compile("https://github.com/crayonlu/wonderful/specs/server/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mustDecode(t *testing.T, raw json.RawMessage) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestWireFrameRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	msgs := []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1}},
		{"jsonrpc": "2.0", "id": "s2", "result": map[string]any{"ok": true}},
		{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": "s1"}},
		{"jsonrpc": "2.0", "id": 9, "method": "session/prompt", "params": map[string]any{"payload": strings.Repeat("中", 4000)}},
	}
	var stream bytes.Buffer
	w := proto.NewLengthWriter(&stream)
	for _, m := range msgs {
		if err := w.WriteFrame(context.Background(), m); err != nil {
			t.Fatal(err)
		}
	}
	// Feed random 1B..64KB slices to prove framing does not depend on read sizes.
	raw := stream.Bytes()
	r := proto.NewLengthReader(&chunkReader{data: raw, rng: rng, max: 64 * 1024})
	for i, want := range msgs {
		got, err := r.ReadFrame(context.Background())
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		var g, wm map[string]any
		if err := json.Unmarshal(got, &g); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(want)
		_ = json.Unmarshal(b, &wm)
		if g["method"] != wm["method"] || g["jsonrpc"] != "2.0" {
			t.Fatalf("frame %d = %v, want %v", i, g, wm)
		}
		if p, ok := wm["params"].(map[string]any); ok {
			if gp, ok := g["params"].(map[string]any); !ok || gp["sessionId"] != p["sessionId"] && p["sessionId"] != nil {
				t.Fatalf("frame %d params = %v", i, g["params"])
			}
		}
	}
	if _, err := r.ReadFrame(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("EOF expected, got %v", err)
	}
}

type chunkReader struct {
	data []byte
	rng  *rand.Rand
	max  int
	off  int
}

func (c *chunkReader) Read(p []byte) (int, error) {
	if c.off >= len(c.data) {
		return 0, io.EOF
	}
	n := 1 + c.rng.Intn(c.max)
	if n > len(p) {
		n = len(p)
	}
	if c.off+n > len(c.data) {
		n = len(c.data) - c.off
	}
	copy(p, c.data[c.off:c.off+n])
	c.off += n
	return n, nil
}

func TestWireFrameRejectsOversize(t *testing.T) {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], proto.MaxFrameBytes+1)
	r := proto.NewLengthReader(bytes.NewReader(hdr[:]))
	if _, err := r.ReadFrame(context.Background()); !errors.Is(err, proto.ErrFrameTooLarge) {
		t.Fatalf("got %v, want ErrFrameTooLarge", err)
	}
	w := proto.NewLengthWriter(io.Discard)
	if err := w.WriteFrame(context.Background(), map[string]any{"x": strings.Repeat("a", int(proto.MaxFrameBytes)+1)}); !errors.Is(err, proto.ErrFrameTooLarge) {
		t.Fatalf("writer got %v, want ErrFrameTooLarge", err)
	}
}

func TestWireCancelSafePartialFrame(t *testing.T) {
	// A pipe delivers header + half of payload, then stalls. Cancelling the
	// first ReadFrame must retain every byte so the next call completes.
	pr, pw := io.Pipe()
	r := proto.NewLengthReader(pr)
	payload := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
	half := len(payload) / 2
	go func() {
		_, _ = pw.Write(append(append([]byte(nil), hdr[:]...), payload[:half]...))
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := r.ReadFrame(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want deadline timeout, got %v", err)
	}
	retained := r.Buffered()
	if retained != 4+half {
		t.Fatalf("retained = %d, want %d", retained, 4+half)
	}
	go func() {
		_, _ = pw.Write(payload[half:])
	}()
	got, err := r.ReadFrame(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("got %s, want %s", got, payload)
	}
	_ = pw.Close()
}

func TestWireRejectsNullOrFloatID(t *testing.T) {
	for _, raw := range []string{
		`{"jsonrpc":"2.0","id":null,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":1.5,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":true,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":"","method":"initialize"}`,
	} {
		if _, err := proto.ParseMessage(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted bad id: %s", raw)
		}
	}
}

func TestWireNotificationNeverGetsResponse(t *testing.T) {
	for _, raw := range []string{
		`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s1"}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1"}}`,
	} {
		m, err := proto.ParseMessage(json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		if !m.IsNotification() || m.IsResponse || len(m.ID) != 0 {
			t.Fatalf("expected notification, got %+v", m)
		}
	}
}

func TestWireExtensionNamesUseUnderscore(t *testing.T) {
	if !proto.IsExtensionMethod("_com.wonderful/roster/list") {
		t.Fatal("official extension name rejected")
	}
	for _, bad := range []string{"x.ai/sessions/list", "_com.wonderful/Roster", "_custom/foo", "session/unknown"} {
		if proto.IsExtensionMethod(bad) || proto.IsKnownMethod(bad) {
			t.Errorf("accepted non-conforming method %q", bad)
		}
	}
}

func TestWireSchemaRejectsRootExtraField(t *testing.T) {
	sch := mustCompile(t, loadCompilers(t), "frame.schema.json")
	frame := `{"jsonrpc":"2.0","id":1,"method":"initialize","com.wonderful/extra":"no"}`
	if err := sch.Validate(mustDecode(t, json.RawMessage(frame))); err == nil {
		t.Fatal("root-level custom field accepted")
	}
	if _, err := proto.ParseMessage(json.RawMessage(frame)); err == nil {
		t.Fatal("ParseMessage accepted root-level custom field")
	}
}

func TestSpecLockRecordsACPRetrievalDate(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(schemaDir(t), "../SPEC_LOCK.json"))
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		Specs []struct {
			Name        string `json:"name"`
			URL         string `json:"url"`
			RetrievedAt string `json:"retrieved_at"`
		} `json:"specs"`
	}
	if err := json.Unmarshal(b, &lock); err != nil {
		t.Fatal(err)
	}
	acp := 0
	for _, s := range lock.Specs {
		if strings.HasPrefix(s.Name, "acp-v1-") {
			acp++
			if !strings.HasPrefix(s.URL, "https://agentclientprotocol.com/") {
				t.Errorf("%s url = %q", s.Name, s.URL)
			}
			if s.RetrievedAt != "2026-12-27" {
				t.Errorf("%s retrieved_at = %q", s.Name, s.RetrievedAt)
			}
		}
	}
	if acp < 5 {
		t.Fatalf("expected >=5 ACP lock entries, got %d", acp)
	}
}

func TestWireLineFraming(t *testing.T) {
	var buf bytes.Buffer
	w := proto.NewLineWriter(&buf)
	r := proto.NewLineReader(&buf)
	want := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"}
	if err := w.WriteFrame(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	got, err := r.ReadFrame(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := proto.ParseMessage(got); err != nil {
		t.Fatal(err)
	}
}
