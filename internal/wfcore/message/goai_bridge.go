package message

import (
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/zendev-sh/goai/provider"
)

// This file is the only place goai's unified provider types touch our canonical
// model (ADR 0004). All per-provider wire encoding/decoding stays inside goai;
// we do a field-level mapping only.

// FromGoAIMessage converts one goai provider.Message into canonical items.
func FromGoAIMessage(m provider.Message, gen Generation) ([]Message, error) {
	switch m.Role {
	case provider.RoleUser:
		out := make([]Content, 0, len(m.Content))
		for _, p := range m.Content {
			out = append(out, contentFromGoAIPart(p))
		}
		return []Message{ItemUser{Content: out, Gen: gen}}, nil
	case provider.RoleAssistant:
		blocks := make([]AssistantBlock, 0)
		out := make([]Message, 0)
		for _, p := range m.Content {
			switch p.Type {
			case provider.PartToolCall:
				out = append(out, ItemToolCall{ID: ToolCallID(p.ToolCallID), Name: p.ToolName, Arguments: p.ToolInput, Gen: gen})
			case provider.PartReasoning:
				blocks = append(blocks, AssistantBlock{Type: "reasoning", Text: p.Text})
			default:
				blocks = append(blocks, AssistantBlock{Type: string(p.Type), Text: p.Text})
			}
		}
		out = append([]Message{ItemAssistant{Content: blocks, Gen: gen}}, out...)
		return out, nil
	case provider.RoleTool:
		out := make([]Message, 0, len(m.Content))
		for _, p := range m.Content {
			if p.Type == provider.PartToolResult {
				out = append(out, ItemToolResult{ID: ToolCallID(p.ToolCallID), Content: []Content{{Text: p.ToolOutput}}, Gen: gen})
			}
		}
		return out, nil
	case provider.RoleSystem:
		return nil, fmt.Errorf("message: goai system message must be Conversation.System, not a Message")
	default:
		return nil, fmt.Errorf("message: unknown goai role %q", m.Role)
	}
}

func contentFromGoAIPart(p provider.Part) Content {
	return Content{
		Type:            string(p.Type),
		Text:            p.Text,
		MediaType:       p.MediaType,
		URL:             p.URL,
		Filename:        p.Filename,
		ProviderOptions: p.ProviderOptions,
	}
}

// ToGoAIMessages converts canonical messages to goai's unified wire input.
// Adjacent canonical items that belong to the same assistant/tool turn are
// merged: an assistant message plus its tool calls becomes ONE assistant
// message with text/reasoning parts before tool-call parts, and consecutive
// tool results share one tool-role carrier (goai expands each PartToolResult
// into its own tool result). User messages stay separate on OpenAI-compatible
// wires; goai's Anthropic/Bedrock path already merges adjacent user roles.
// Pure-reasoning/empty assistant bubbles are dropped so strict gateways never
// see an empty assistant object.
func ToGoAIMessages(msgs []Message) ([]provider.Message, error) {
	out := make([]provider.Message, 0, len(msgs))
	for _, it := range msgs {
		pm, err := ToGoAIMessage(it)
		if err != nil {
			return nil, err
		}
		switch it.(type) {
		case ItemAssistant, ItemToolCall:
			if len(out) > 0 && out[len(out)-1].Role == provider.RoleAssistant {
				out[len(out)-1].Content = append(out[len(out)-1].Content, pm.Content...)
				continue
			}
		case ItemToolResult:
			if len(out) > 0 && out[len(out)-1].Role == provider.RoleTool {
				out[len(out)-1].Content = append(out[len(out)-1].Content, pm.Content...)
				continue
			}
		}
		out = append(out, pm)
	}
	kept := out[:0]
	for _, m := range out {
		if m.Role == provider.RoleAssistant && !assistantWireNonEmpty(m.Content) {
			continue
		}
		kept = append(kept, m)
	}
	return kept, nil
}

func assistantWireNonEmpty(parts []provider.Part) bool {
	for _, p := range parts {
		switch p.Type {
		case provider.PartToolCall, provider.PartImage, provider.PartFile:
			return true
		case provider.PartText:
			if p.Text != "" {
				return true
			}
		}
	}
	return false
}

// ToGoAIMessage maps one canonical item to one goai provider.Message.
func ToGoAIMessage(it Message) (provider.Message, error) {
	switch v := it.(type) {
	case ItemUser:
		parts := contentToGoAIParts(v.Content)
		// Attachments travel as inline data URLs so the bytes are exactly the
		// ones recorded in the session log (replay equals sent).
		for _, img := range v.Attachments {
			parts = append(parts, provider.Part{
				Type:      provider.PartImage,
				URL:       "data:" + img.Mime + ";base64," + base64.StdEncoding.EncodeToString(img.Bytes),
				MediaType: img.Mime,
			})
		}
		return provider.Message{Role: provider.RoleUser, Content: parts}, nil
	case ItemAssistant:
		parts := make([]provider.Part, 0, len(v.Content))
		for _, b := range v.Content {
			pt := provider.PartText
			if b.Type == "reasoning" {
				pt = provider.PartReasoning
			}
			parts = append(parts, provider.Part{Type: pt, Text: b.Text})
		}
		return provider.Message{Role: provider.RoleAssistant, Content: parts}, nil
	case ItemToolCall:
		args := v.Arguments
		if len(args) == 0 {
			args = json.RawMessage(`{}`)
		}
		return provider.Message{Role: provider.RoleAssistant, Content: []provider.Part{{
			Type: provider.PartToolCall, ToolCallID: string(v.ID), ToolName: v.Name, ToolInput: args,
		}}}, nil
	case ItemToolResult:
		textParts := make([]provider.Part, 0, len(v.Content))
		for _, c := range v.Content {
			textParts = append(textParts, provider.Part{Type: provider.PartToolResult, ToolCallID: string(v.ID), ToolOutput: c.Text})
		}
		return provider.Message{Role: provider.RoleTool, Content: textParts}, nil
	case ItemSummary:
		// A compaction summary is context for the model, not a turn of its own.
		return provider.Message{Role: provider.RoleUser, Content: []provider.Part{{
			Type: provider.PartText, Text: "<summary>\n" + v.Text + "\n</summary>",
		}}}, nil
	case ItemUnknown:
		return provider.Message{}, fmt.Errorf("message: ItemUnknown(%s/%s) has no goai mapping", v.Provider, v.Kind)
	default:
		return provider.Message{}, fmt.Errorf("message: item %T is not wire-mappable", it)
	}
}

func contentToGoAIParts(cs []Content) []provider.Part {
	out := make([]provider.Part, 0, len(cs))
	for _, c := range cs {
		pt := provider.PartType(c.Type)
		if pt == "" {
			pt = provider.PartText
		}
		out = append(out, provider.Part{Type: pt, Text: c.Text, URL: c.URL, MediaType: c.MediaType, Filename: c.Filename, ProviderOptions: c.ProviderOptions})
	}
	return out
}
