package wfprovider

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
)

// normalizeToolArgs cleans common OpenAI-compatible provider quirks on tool
// call arguments while preserving genuinely malformed JSON as an encoded JSON
// string so schema validation rejects it explicitly instead of collapsing it
// into an empty {} call.
func normalizeToolArgs(input string) json.RawMessage {
	raw := strings.TrimSpace(strings.TrimPrefix(input, "\ufeff"))
	if raw == "" || raw == "null" {
		return json.RawMessage(`{}`)
	}
	if json.Valid([]byte(raw)) {
		if unwrapped, ok := unwrapJSONStringArgs(raw); ok {
			return unwrapped
		}
		return json.RawMessage(raw)
	}
	if unfenced, ok := stripJSONFence(raw); ok {
		return unfenced
	}
	if merged, ok := decodeConcatenatedObjects(raw); ok {
		return merged
	}
	encoded, _ := json.Marshal(raw)
	return encoded
}

// unwrapJSONStringArgs handles providers that double-encode tool arguments as
// a JSON string (e.g. `"{\"path\":\"a.go\"}"`) or emit `""` / `"   "` for
// zero-argument tools. Non-object JSON strings are returned untouched.
func unwrapJSONStringArgs(raw string) (json.RawMessage, bool) {
	if raw[0] != '"' {
		return nil, false
	}
	var inner string
	if err := json.Unmarshal([]byte(raw), &inner); err != nil {
		return nil, false
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(inner, "\ufeff"))
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage(`{}`), true
	}
	if trimmed[0] == '{' && json.Valid([]byte(trimmed)) {
		return json.RawMessage(trimmed), true
	}
	return nil, false
}

// stripJSONFence unwraps a single markdown ```json ... ``` fence when its body
// is a valid JSON object.
func stripJSONFence(raw string) (json.RawMessage, bool) {
	if !strings.HasPrefix(raw, "```") || !strings.HasSuffix(raw, "```") {
		return nil, false
	}
	nl := strings.IndexByte(raw, '\n')
	if nl < 0 || nl >= len(raw)-3 {
		return nil, false
	}
	inner := strings.TrimSpace(raw[nl+1 : len(raw)-3])
	if inner == "" {
		return nil, false
	}
	if inner[0] == '{' && json.Valid([]byte(inner)) {
		return json.RawMessage(inner), true
	}
	return nil, false
}

// decodeConcatenatedObjects recovers two unambiguous streaming gateway quirks:
// a leading empty placeholder `{}` followed by the real object (`{}{"a":1}`),
// or a duplicated final object (`{"a":1}{"a":1}`). Two distinct non-empty
// objects are never merged or dropped.
func decodeConcatenatedObjects(raw string) (json.RawMessage, bool) {
	if !strings.HasPrefix(raw, "{") {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	var first, second json.RawMessage
	if err := dec.Decode(&first); err != nil {
		return nil, false
	}
	if err := dec.Decode(&second); err != nil {
		return nil, false
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false
	}
	f := bytes.TrimSpace(first)
	s := bytes.TrimSpace(second)
	if len(f) == 0 || f[0] != '{' || len(s) == 0 || s[0] != '{' {
		return nil, false
	}
	fc, ok1 := compactJSON(f)
	sc, ok2 := compactJSON(s)
	if !ok1 || !ok2 {
		return nil, false
	}
	if bytes.Equal(fc, []byte("{}")) {
		return s, true
	}
	if bytes.Equal(fc, sc) {
		return f, true
	}
	return nil, false
}

func compactJSON(b []byte) ([]byte, bool) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, b); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}
