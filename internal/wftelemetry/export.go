package wftelemetry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Exporter receives finished events. Export runs on the store's flush path, so
// an implementation must not block for long.
type Exporter interface {
	Export(ctx context.Context, events []Event) error
}

// JSONL writes one JSON object per event using only schema attributes. It is the
// offline inspection path and the shape the golden tests pin.
type JSONL struct{ W io.Writer }

func (j JSONL) Export(_ context.Context, events []Event) error {
	enc := json.NewEncoder(j.W)
	for _, e := range events {
		if err := enc.Encode(Line(e)); err != nil {
			return err
		}
	}
	return nil
}

// Line is the exported form of one event: identifiers, timing and typed
// attributes only.
func Line(e Event) map[string]any {
	attrs, _ := sanitize(e)
	doc := map[string]any{}
	for k, v := range attrs {
		doc[k] = attrJSON(v)
	}
	start := e.Start
	if start.IsZero() {
		start = time.Unix(0, 0)
	}
	return map[string]any{
		"session_id": e.Session,
		"turn_id":    e.Turn,
		"kind":       string(e.Kind),
		"name":       e.Name,
		"start_ms":   start.UnixMilli(),
		"dur_ms":     e.Dur.Milliseconds(),
		"attrs":      doc,
	}
}

// OTLP posts OTLP/HTTP JSON to a collector. It is off by default: nothing leaves
// the process unless an endpoint is configured.
type OTLP struct {
	Endpoint string
	Headers  map[string]string
	Client   *http.Client
}

func (o OTLP) Export(ctx context.Context, events []Event) error {
	if o.Endpoint == "" || len(events) == 0 {
		return nil
	}
	client := o.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	body, err := json.Marshal(map[string]any{"resourceSpans": []any{map[string]any{
		"scopeSpans": []any{map[string]any{
			"scope": map[string]any{"name": "wonderful"},
			"spans": OTelSpans(events),
		}},
	}}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range o.Headers {
		req.Header.Set(k, v)
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("otlp: status %d", res.StatusCode)
	}
	return nil
}

// OTelSpans maps events to OTLP span JSON. Trace and span ids are derived from
// the event's identity so the mapping is deterministic for a golden.
func OTelSpans(events []Event) []any {
	out := make([]any, 0, len(events))
	for _, e := range events {
		out = append(out, OTelSpan(e))
	}
	return out
}

// OTelSpan maps one event. The attribute values are the OTel AnyValue shape.
func OTelSpan(e Event) map[string]any {
	start := e.Start
	if start.IsZero() {
		start = time.Unix(0, 0)
	}
	end := start.Add(e.Dur)
	attrs, _ := sanitize(e)
	keys := AttrKeys(attrs)
	list := make([]any, 0, len(keys))
	for _, k := range keys {
		list = append(list, map[string]any{
			"key":   k,
			"value": anyValue(attrs[k]),
		})
	}
	code := "STATUS_CODE_UNSET"
	if v, ok := attrs["ok"]; ok && !v.B {
		code = "STATUS_CODE_ERROR"
	}
	return map[string]any{
		"traceId":           traceID(e),
		"spanId":            spanID(e),
		"name":              string(e.Kind) + " " + e.Name,
		"kind":              "SPAN_KIND_INTERNAL",
		"startTimeUnixNano": fmt.Sprint(start.UnixNano()),
		"endTimeUnixNano":   fmt.Sprint(end.UnixNano()),
		"attributes":        list,
		"status":            map[string]any{"code": code},
	}
}

func anyValue(v Attr) map[string]any {
	switch v.K {
	case AttrBool:
		return map[string]any{"boolValue": v.B}
	case AttrInt:
		return map[string]any{"intValue": fmt.Sprint(v.I)}
	default:
		return map[string]any{"stringValue": v.S}
	}
}

// traceID groups a session; spanID identifies the event within it.
func traceID(e Event) string {
	sum := sha256.Sum256([]byte("trace|" + e.Session))
	return hex.EncodeToString(sum[:16])
}

func spanID(e Event) string {
	sum := sha256.Sum256([]byte("span|" + e.Session + "|" + e.Turn + "|" + string(e.Kind) + "|" + e.Name + "|" + fmt.Sprint(e.Start.UnixNano())))
	return hex.EncodeToString(sum[:8])
}
