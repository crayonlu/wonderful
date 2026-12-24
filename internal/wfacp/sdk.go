package wfacp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcontrol"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// SDKServer is the JSON-RPC 2.0 SDK surface. It shares the session machinery
// with ACP and routes typed control operations through wfcontrol.Dispatch, so
// ACP, SDK and `wf op` never drift into three command surfaces.
type SDKServer struct {
	acp *Server
	// Control returns the ControlCtx for this connection.
	Control func() *wfcontrol.ControlCtx
	mu      sync.Mutex
	out     io.Writer
	enc     *json.Encoder
}

// NewSDK builds the SDK server on top of an ACP server.
func NewSDK(acp *Server) *SDKServer {
	return &SDKServer{acp: acp}
}

// Serve reads JSON-RPC lines until EOF.
func (s *SDKServer) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	s.mu.Lock()
	s.out, s.enc = out, json.NewEncoder(out)
	s.mu.Unlock()

	// Reuse the ACP server for session methods while routing op/* locally: read
	// lines ourselves so op calls are handled here.
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	// Wrap the ACP session handler for session/* and handle op/* here.
	// Simplest correct approach: handle inline per line via acp.ServeSync for
	// non-streaming session methods, and stream prompts through a per-call pipe.
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			s.reply(nil, nil, rpcError{Code: CodeParse, Message: "parse error"})
			continue
		}
		switch req.Method {
		case "op/list":
			res, err := s.callControl(ctx, "op.list", json.RawMessage(`{}`))
			s.sendResultOrError(req.ID, res, err)
		case "op/call":
			var p struct {
				Op   string          `json:"op"`
				Args json.RawMessage `json:"args"`
			}
			if err := json.Unmarshal(req.Params, &p); err != nil {
				s.reply(req.ID, nil, rpcError{Code: CodeParams, Message: "invalid params"})
				continue
			}
			res, err := s.callControl(ctx, p.Op, p.Args)
			s.sendResultOrError(req.ID, res, err)
		default:
			// Delegate session methods to the ACP handler for one request.
			var sub bytes.Buffer
			if err := s.acp.Serve(ctx, strings.NewReader(string(line)+"\n"), &sub); err != nil {
				s.reply(req.ID, nil, rpcError{Code: CodeInternal, Message: err.Error()})
				continue
			}
			s.mu.Lock()
			_, _ = s.out.Write(sub.Bytes())
			s.mu.Unlock()
		}
	}
	return sc.Err()
}

func (s *SDKServer) callControl(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	cx := s.Control
	if cx == nil {
		return nil, &wfcore.WFError{Code: wfcore.WF8103, Op: op, Msg: "control context not configured"}
	}
	return wfcontrol.Dispatch(ctx, op, args, cx())
}

func (s *SDKServer) sendResultOrError(id json.RawMessage, res json.RawMessage, err error) {
	if err != nil {
		code := wfcore.CodeOf(err)
		if code == "" {
			code = wfcore.WF8100
		}
		s.reply(id, nil, rpcError{Code: CodeInternal, Message: string(code) + ": " + err.Error()})
		return
	}
	s.reply(id, res, rpcError{})
}

func (s *SDKServer) reply(id json.RawMessage, res json.RawMessage, e rpcError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[string]any{"jsonrpc": "2.0", "id": id}
	if e.Code != 0 {
		m["error"] = e
	} else {
		m["result"] = res
	}
	_ = s.enc.Encode(m)
}
