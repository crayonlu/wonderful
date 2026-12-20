package wfmessage_test

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
	goaiprovider "github.com/zendev-sh/goai/provider"
)

func toolCall(id string, gen message.Generation) message.ItemToolCall {
	return message.ItemToolCall{ID: message.ToolCallID(id), Name: "read_file", Arguments: json.RawMessage(`{"path":"x"}`), Gen: gen}
}

func toolResult(id string, gen message.Generation) message.ItemToolResult {
	return message.ItemToolResult{ID: message.ToolCallID(id), Content: []message.Content{{Text: "ok"}}, Gen: gen}
}

func TestToolCallWithoutResultIsRejected(t *testing.T) {
	b := message.NewTurnBuilder(1)
	if err := b.AddToolCall(toolCall("c1", 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Finish(); wfcore.CodeOf(err) != wfcore.WF4001 {
		t.Fatalf("want WF4001, got %v", err)
	}
}

func TestErroredToolStillProducesResult(t *testing.T) {
	b := message.NewTurnBuilder(1)
	_ = b.AddToolCall(toolCall("c1", 1))
	if err := b.AddToolResult(message.ErrorToolResult("c1", 1, "boom")); err != nil {
		t.Fatal(err)
	}
	turn, err := b.Finish()
	if err != nil {
		t.Fatalf("errored tool result should satisfy pairing: %v", err)
	}
	if !message.IsPaired(turn) {
		t.Fatal("turn should be paired")
	}
	if tr := turn.Items[1].(message.ItemToolResult); !tr.IsError {
		t.Fatal("IsError must be true")
	}
}

func TestTruncatedArgumentsYieldErrorResult(t *testing.T) {
	// A truncated argument payload has no valid JSON; the only legal move is an
	// explicitly IsError=true ToolResult for the same id.
	b := message.NewTurnBuilder(7)
	_ = b.AddToolCall(message.ItemToolCall{ID: "t1", Name: "write_file", Arguments: json.RawMessage(`{"path":"a`), Gen: 7})
	_ = b.AddToolResult(message.ErrorToolResult("t1", 7, "arguments truncated by token limit"))
	turn, err := b.Finish()
	if err != nil || !message.IsPaired(turn) {
		t.Fatalf("truncated args must be answered with an error result: %v", err)
	}
}

func TestDuplicateResultIDIsWF4002(t *testing.T) {
	b := message.NewTurnBuilder(1)
	_ = b.AddToolCall(toolCall("c1", 1))
	_ = b.AddToolResult(toolResult("c1", 1))
	if err := b.AddToolResult(toolResult("c1", 1)); wfcore.CodeOf(err) != wfcore.WF4002 {
		t.Fatalf("want WF4002 for duplicate result, got %v", err)
	}
	// a result without any call is the same error
	b2 := message.NewTurnBuilder(1)
	if err := b2.AddToolResult(toolResult("nope", 1)); wfcore.CodeOf(err) != wfcore.WF4002 {
		t.Fatalf("want WF4002 for orphan result, got %v", err)
	}
}

func TestSystemPrefixBytesStableAcrossSummary(t *testing.T) {
	src := []byte("You are wonderful.\n")
	s := message.NewSystemPrompt(src)
	src[0] = 'X' // caller mutates its slice: must not affect the frozen prompt
	if string(s.Bytes()) != "You are wonderful.\n" {
		t.Fatalf("SystemPrompt bytes mutated: %q", s.Bytes())
	}
	cp := s.Bytes()
	cp[0] = 'Y'
	if !s.Equal(message.NewSystemPrompt([]byte("You are wonderful.\n"))) {
		t.Fatal("Bytes() leaked internal slice")
	}
	if err := message.CheckSystemPrefix(s, message.NewSystemPrompt([]byte("You are wonderful.\n"))); err != nil {
		t.Fatal(err)
	}
	if wfcore.CodeOf(message.CheckSystemPrefix(s, message.NewSystemPrompt([]byte("changed")))) != wfcore.WF4003 {
		t.Fatal("changed prefix must be WF4003")
	}
}

func TestValidateTurnBasics(t *testing.T) {
	ok := &message.Turn{Gen: 1, Items: []message.Item{toolCall("c1", 1), toolResult("c1", 1)}}
	if err := message.ValidateTurn(ok); err != nil {
		t.Fatalf("valid turn rejected: %v", err)
	}
	bad := &message.Turn{Gen: 1, Items: []message.Item{toolCall("c1", 1)}}
	if wfcore.CodeOf(message.ValidateTurn(bad)) != wfcore.WF4001 {
		t.Fatal("missing result must be WF4001")
	}
	wrongGen := &message.Turn{Gen: 2, Items: []message.Item{toolCall("c1", 1), toolResult("c1", 1)}}
	if wfcore.CodeOf(message.ValidateTurn(wrongGen)) != wfcore.WF4004 {
		t.Fatal("wrong generation must be WF4004")
	}
	if wfcore.CodeOf(message.ValidateDeltaGeneration(2, 1)) != wfcore.WF4004 {
		t.Fatal("stale delta must be WF4004")
	}
}

func TestProjectIsPure(t *testing.T) {
	turn1 := &message.Turn{Gen: 1, Items: []message.Item{message.ItemUser{ID: "u1", Content: []message.Content{{Text: "hi"}}, Gen: 1}}}
	turn2 := &message.Turn{Gen: 2, Items: []message.Item{toolCall("c1", 2), toolResult("c1", 2)}}
	log := []message.SessionEvent{{Kind: "turn", Turn: turn1}, {Kind: "turn", Turn: turn2}}
	p1, err := message.Project(log)
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := message.Project(log)
	b1, _ := json.Marshal(p1.Messages())
	b2, _ := json.Marshal(p2.Messages())
	if string(b1) != string(b2) {
		t.Fatal("Project is not pure (byte difference)")
	}
}

func TestProjectNeverDropsItems(t *testing.T) {
	turn := &message.Turn{Gen: 1, Items: []message.Item{message.ItemUser{ID: "u", Gen: 1}, toolCall("c", 1), toolResult("c", 1), message.ItemAssistant{ID: "a", Gen: 1}}}
	p, err := message.Project([]message.SessionEvent{{Kind: "turn", Turn: turn}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Messages()) != len(turn.Items) {
		t.Fatalf("Project dropped items: in=%d out=%d", len(turn.Items), len(p.Messages()))
	}
}

func TestNoOrphanToolCallsOverRandomHistories(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 10000; i++ {
		n := rng.Intn(10) + 1
		items := make([]message.Item, 0, n*2)
		calls := map[string]bool{}
		for j := 0; j < n; j++ {
			id := strings.Repeat("c", 1) + string(rune('a'+j))
			if rng.Intn(2) == 0 {
				items = append(items, toolCall(id, 1))
				calls[id] = true
				if rng.Intn(2) == 0 {
					items = append(items, toolResult(id, 1))
					delete(calls, id)
				}
			} else {
				items = append(items, message.ItemUser{ID: message.MessageID(id), Gen: 1})
			}
		}
		err := message.ValidateTurn(&message.Turn{Gen: 1, Items: items})
		valid := err == nil
		expectValid := len(calls) == 0
		if valid != expectValid {
			t.Fatalf("case %d: valid=%v want %v err=%v", i, valid, expectValid, err)
		}
	}
}

func TestCodecCanonicalRoundtrip(t *testing.T) {
	// Two wire formats (OpenAI-compatible, Anthropic) both decode to the same
	// canonical Message list; downstream never sees either wire shape.
	canon := []message.Message{message.ItemUser{ID: "u1", Content: []message.Content{{Text: "hi"}}, Gen: 1}}
	openai := stubCodec{name: message.WireOpenAICompatible, out: canon}
	anthropic := stubCodec{name: message.WireAnthropicMessages, out: canon}
	reg := message.NewCodecRegistry()
	if err := reg.Register(openai); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(anthropic); err != nil {
		t.Fatal(err)
	}
	for _, name := range []message.WireFormat{message.WireOpenAICompatible, message.WireAnthropicMessages} {
		c, ok := reg.Codec(name)
		if !ok {
			t.Fatalf("missing codec %s", name)
		}
		msgs, err := c.Decode([]byte("whatever"))
		if err != nil || len(msgs) != 1 || msgs[0].(message.ItemUser).ID != "u1" {
			t.Fatalf("codec %s gave %v %v", name, msgs, err)
		}
		back, _ := json.Marshal(msgs)
		want, _ := json.Marshal(canon)
		if string(back) != string(want) {
			t.Fatalf("codec %s did not produce canonical", name)
		}
	}
}

type stubCodec struct {
	name message.WireFormat
	out  []message.Message
}

func (c stubCodec) Name() message.WireFormat { return c.name }
func (c stubCodec) Decode([]byte) ([]message.Message, error) {
	return append([]message.Message{}, c.out...), nil
}
func (c stubCodec) Encode(msgs []message.Message) ([]byte, error) { return json.Marshal(msgs) }

func TestAllWireFormatsCoverMajorFamilies(t *testing.T) {
	all := message.AllWireFormats()
	if len(all) < 13 {
		t.Fatalf("only %d wire formats: %v", len(all), all)
	}
	want := []message.WireFormat{
		message.WireOpenAIChatCompletions, message.WireOpenAIResponses, message.WireAnthropicMessages,
		message.WireBedrockConverse, message.WireGoogleGenerativeAI, message.WireGoogleVertex,
		message.WireGoogleInteractions, message.WireMistralConversations, message.WireOllamaChat,
		message.WireCohereV2, message.WireOpenAICodexResponses, message.WireAzureOpenAIResponses,
	}
	have := map[message.WireFormat]bool{}
	for _, f := range all {
		have[f] = true
	}
	for _, f := range want {
		if !have[f] {
			t.Fatalf("missing wire format %q", f)
		}
	}
}

func TestGoAIBridgeIsThinCanonicalMapping(t *testing.T) {
	// goai's provider.Message is the external multi-provider contract (ADR 0004).
	// The bridge only maps fields; the canonical result is our Message sum type.
	m := goaiprovider.Message{
		Role: goaiprovider.RoleAssistant,
		Content: []goaiprovider.Part{
			{Type: goaiprovider.PartText, Text: "hello"},
			{Type: goaiprovider.PartToolCall, ToolCallID: "call_1", ToolName: "read_file", ToolInput: json.RawMessage(`{}`)},
		},
	}
	msgs, err := message.FromGoAIMessage(m, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("got %d msgs, want 2", len(msgs))
	}
	if _, ok := msgs[1].(message.ItemToolCall); !ok {
		t.Fatalf("second msg is %T, want ItemToolCall", msgs[1])
	}
}
