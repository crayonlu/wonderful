package wfcontrol

import (
	"bufio"
	"context"
	"encoding/json"
	"io"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// WireRequest is one call on the control wire.
type WireRequest struct {
	Control string          `json:"control"`
	ID      any             `json:"id"`
	Op      string          `json:"op"`
	Args    json.RawMessage `json:"args"`
}

// WireResponse is one reply on the control wire.
type WireResponse struct {
	ID     any             `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *ControlError   `json:"error,omitempty"`
}

// Call dispatches one wire request and returns its response.
func Call(ctx context.Context, raw []byte, cx *ControlCtx) WireResponse {
	var req WireRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return failure(nil, wfcore.WF8102, "request is not valid JSON")
	}
	if req.Control != ControlSchema {
		return failure(req.ID, wfcore.WF8102, "control field must be "+ControlSchema)
	}
	if req.Op == "" {
		return failure(req.ID, wfcore.WF8101, "op is required")
	}
	res, err := Dispatch(ctx, req.Op, req.Args, cx)
	if err != nil {
		code := wfcore.CodeOf(err)
		if code == "" {
			code = wfcore.WF8100
		}
		msg, hint := err.Error(), ""
		if we, ok := err.(*wfcore.WFError); ok {
			msg, hint = we.Msg, we.Hint
		}
		return WireResponse{ID: req.ID, OK: false, Error: &ControlError{
			Code: string(code), Message: msg, Hint: hint,
		}}
	}
	return WireResponse{ID: req.ID, OK: true, Result: res}
}

func failure(id any, code wfcore.WFCode, msg string) WireResponse {
	return WireResponse{ID: id, OK: false, Error: &ControlError{Code: string(code), Message: msg}}
}

// ServeJSONLines serves the control wire over a line-delimited stream. It is
// used by `wf op serve` and by the SDK bridge; ACP wraps the same Dispatch.
func ServeJSONLines(ctx context.Context, in io.Reader, out io.Writer, makeCtx func() *ControlCtx) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var cx *ControlCtx
		if makeCtx != nil {
			cx = makeCtx()
		}
		resp := Call(ctx, line, cx)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return sc.Err()
}
