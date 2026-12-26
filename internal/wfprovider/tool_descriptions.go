package wfprovider

import "encoding/json"

// toolDescription is only a fallback: tools carry their own summary through
// ToolDescriber -> ToolDoc.Description, and the registry fills it in. Anything
// reaching here is a test double or an external tool without a summary.
func toolDescription(name string, schema json.RawMessage) string {
	var m struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(schema, &m); err == nil && m.Description != "" {
		return m.Description
	}
	return "Tool " + name
}
