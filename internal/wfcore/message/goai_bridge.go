package message

import (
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
