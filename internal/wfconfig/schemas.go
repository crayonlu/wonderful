package wfconfig

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// schemas is the built-in config surface. Plugins without options use the
// permissive object schema; the catalog still lists them so the set is explicit.
var schemas = map[string]json.RawMessage{
	"provider.goai": json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
		"default_wire":{"type":"string"},"default_model":{"type":"string"},
		"providers":{"type":"object","additionalProperties":{"type":"object"}}}}`),
	"context.tokens": json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
		"calibrate":{"type":"boolean"},"default_ratio":{"type":"number"},
		"image_tokens":{"type":"integer"},"warn_pct":{"type":"array","items":{"type":"integer"}},
		"cache_ttl_secs":{"type":"integer"},"miss_noise_floor":{"type":"integer"},
		"context_window":{"type":"integer"},"count_tokens":{"type":"string"},
		"count_tokens_threshold_pct":{"type":"integer"},"ledger":{"type":"string"},
		"budget":{"type":"object"}}}`),
	"tool.todo": json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
		"todo_gate_nudges":{"type":"integer"}}}`),
	"tool.registry": json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
		"fold_threshold":{"type":"integer"},"always_visible":{"type":"array","items":{"type":"string"}}}}`),
	"redact.default": json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
		"enabled":{"type":"boolean"},"extra_env":{"type":"array","items":{"type":"string"}},
		"vault_path":{"type":"string"}}}`),
	"session.sqlite": json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
		"dir":{"type":"string"},"path":{"type":"string"},"session_id":{"type":"string"}}}`),
	"schedule.cron": json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
		"state_path":{"type":"string"},"default_ttl_days":{"type":"integer"},
		"goal_default_max_rounds":{"type":"integer"},"blocked_after_rounds":{"type":"integer"}}}`),
	"team.taskboard": json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
		"max_tasks":{"type":"integer"},"members":{"type":"array","items":{"type":"string"}}}}`),
	"workflow.dag": json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
		"max_layer_width":{"type":"integer"},"state_dir":{"type":"string"}}}`),
}

// SchemaFor returns the schema for one plugin, or a permissive object schema.
func SchemaFor(id string) json.RawMessage {
	if s, ok := schemas[id]; ok {
		return s
	}
	return json.RawMessage(`{"type":"object"}`)
}

// CatalogEntry is one auditable config surface row.
type CatalogEntry struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Features []string `json:"features,omitempty"`
	Schema   string   `json:"schema"`
}

// Catalog is the deterministic catalog (sorted by id).
func Catalog() []CatalogEntry {
	metas := wfcore.RegisteredMeta()
	out := make([]CatalogEntry, 0, len(metas))
	for _, m := range metas {
		schema := "{}"
		if s, ok := schemas[string(m.ID)]; ok {
			var buf bytes.Buffer
			if json.Compact(&buf, s) == nil {
				schema = buf.String()
			}
		}
		out = append(out, CatalogEntry{
			ID: string(m.ID), Kind: string(m.Kind), Features: m.Features.Names(), Schema: schema,
		})
	}
	return out
}

// CatalogJSON renders the catalog with stable indentation.
func CatalogJSON() ([]byte, error) {
	payload := struct {
		Plugins []CatalogEntry `json:"plugins"`
	}{Plugins: Catalog()}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// ValidateValue validates one value against a schema. Required-key misses are
// WF1010; every other schema failure is WF1009. The message never echoes values.
func ValidateValue(schema json.RawMessage, value any, path string) error {
	var head struct {
		Required []string `json:"required"`
	}
	_ = json.Unmarshal(schema, &head)
	if m, ok := value.(map[string]any); ok {
		for _, k := range head.Required {
			if _, present := m[k]; !present {
				return cfgErr("WF1010", path+"."+k, "required key", "", "")
			}
		}
	}
	var doc any
	if err := json.Unmarshal(schema, &doc); err != nil {
		return cfgErr("WF1009", path, "valid schema", "", "")
	}
	compiler := jsonschema.NewCompiler()
	url := "wf://config/" + path + ".json"
	if err := compiler.AddResource(url, doc); err != nil {
		return cfgErr("WF1009", path, "valid schema", "", "")
	}
	sch, err := compiler.Compile(url)
	if err != nil {
		return cfgErr("WF1009", path, "valid schema", "", "")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return cfgErr("WF1009", path, "JSON-encodable value", "", "")
	}
	var v any
	if err := json.Unmarshal(buf.Bytes(), &v); err != nil {
		return cfgErr("WF1009", path, "JSON-encodable value", "", "")
	}
	if err := sch.Validate(v); err != nil {
		if strings.Contains(err.Error(), "additional properties") {
			return cfgErr("WF1008", path, "no unknown keys", "run wf config catalog", "")
		}
		return cfgErr("WF1009", path, "a value matching the plugin schema",
			"run wf config catalog", "")
	}
	return nil
}

// validateOptions applies each plugin's schema to
// [plugins.options.<id>] when present.
func validateOptions(options map[string]any) error {
	for _, m := range wfcore.RegisteredMeta() {
		id := string(m.ID)
		v, ok := getPath(options, id)
		if !ok {
			continue
		}
		if err := ValidateValue(SchemaFor(id), v, "plugins.options."+id); err != nil {
			return err
		}
	}
	return nil
}
