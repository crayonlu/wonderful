package wftelemetry

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
)

// PluginID is the built-in telemetry plugin id.
const PluginID wfcore.PluginID = "core.telemetry"

type Config struct {
	Enabled       bool   `toml:"enabled"`
	Dir           string `toml:"dir"`
	Exporter      string `toml:"exporter"` // none | jsonl | otlp
	JSONLPath     string `toml:"jsonl_path"`
	OTLPEndpoint  string `toml:"otlp_endpoint"`
	RetentionDays int    `toml:"retention_days"`
	QueueSize     int    `toml:"queue_size"`
}

func DefaultConfig() Config {
	return Config{Enabled: true, Exporter: "none", RetentionDays: 7}
}

// Service adapts the typed TelemetrySink calls to stored events.
type Service struct {
	store *Store
	cfg   Config
}

// Store exposes the underlying store (doctor/CLI).
func (s *Service) Store() *Store { return s.store }

func (s *Service) Tool(session, turn, tool string, d time.Duration, ok bool) {
	s.emit(Event{Session: session, Turn: turn, Kind: KindTool,
		Name: canonicalToolID(tool), Start: time.Now().Add(-d), Dur: d, Attrs: ToolAttrs(tool, ok)})
}

func (s *Service) LLM(session, turn string, d time.Duration, u wfcore.Usage) {
	s.emit(Event{Session: session, Turn: turn, Kind: KindLLM,
		Name: "model", Start: time.Now().Add(-d), Dur: d, Attrs: LLMAttrs(u)})
}

func (s *Service) Turn(session, turn string, d time.Duration, reason wfcore.ExitKind) {
	s.emit(Event{Session: session, Turn: turn, Kind: KindTurn,
		Name: "turn", Start: time.Now().Add(-d), Dur: d, Attrs: TurnAttrs(reason)})
}

func (s *Service) emit(e Event) {
	if s == nil || s.store == nil {
		return
	}
	s.store.Emit(e)
}

// Close flushes and closes the store.
func (s *Service) Close() error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.Close()
}

// NewService opens the store and returns a sink. An empty dir is a no-op
// service, so the plugin can be enabled without a writable location.
func NewService(cfg Config) (*Service, error) {
	if !cfg.Enabled || cfg.Dir == "" {
		return &Service{cfg: cfg}, nil
	}
	st, err := OpenStore(cfg.Dir, Options{QueueSize: cfg.QueueSize})
	if err != nil {
		return nil, err
	}
	return &Service{store: st, cfg: cfg}, nil
}

type plugin struct{ svc *Service }

func init() {
	wfcore.Register(wfcore.PluginRegistration{
		Meta: func() wfcore.PluginMeta { return (&plugin{}).Meta() },
		New:  func() wfcore.Plugin { return &plugin{} },
	})
}

func (p *plugin) Meta() wfcore.PluginMeta {
	return wfcore.PluginMeta{ID: PluginID, Version: "0.0.0", Kind: wfcore.KindTelemetrySink,
		ABI: wfcore.PluginABI}
}

func (p *plugin) Init(cx *wfcore.PluginCtx) error {
	cfg := LoadConfig(wfcore.ScopeString(cx.Context(), wfcore.ScopeConfigPath, "WF_CONFIG"))
	svc, err := NewService(cfg)
	if err != nil {
		// Telemetry must never stop a run: a broken store is a disabled sink.
		svc = &Service{cfg: cfg}
	}
	// The state dir default keeps telemetry out of the project tree.
	if svc.store != nil && cfg.RetentionDays > 0 {
		_ = prune(svc.store.Path(), cfg.RetentionDays)
		_, _ = svc.store.PruneOlderThan(time.Now().AddDate(0, 0, -cfg.RetentionDays))
	}
	p.svc = svc
	wfcore.Provide[wfcore.TelemetrySink](cx, svc)
	wfcore.Provide[*Service](cx, svc)
	return nil
}

func (p *plugin) Shutdown() {
	if p.svc != nil {
		_ = p.svc.Close()
	}
}

// prune removes a database untouched for longer than retention days.
func prune(path string, days int) error {
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if time.Since(st.ModTime()) > time.Duration(days)*24*time.Hour {
		return os.Remove(path)
	}
	return nil
}

// LoadConfig reads [plugins.options."core.telemetry"].
func LoadConfig(path string) Config {
	cfg := DefaultConfig()
	cfg.Dir = defaultDir()
	if path == "" {
		return cfg
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	var raw struct {
		Plugins struct {
			Options map[string]map[string]any `toml:"options"`
		} `toml:"plugins"`
	}
	if err := toml.Unmarshal(b, &raw); err != nil {
		return cfg
	}
	var doc map[string]any
	if err := toml.Unmarshal(b, &doc); err != nil {
		return cfg
	}
	sec, ok := wfconfig.PluginOptionsFromTable(doc, string(PluginID))
	if !ok {
		return cfg
	}
	if v, ok := sec["enabled"].(bool); ok {
		cfg.Enabled = v
	}
	if v, ok := sec["dir"].(string); ok && v != "" {
		cfg.Dir = v
	}
	if v, ok := sec["exporter"].(string); ok {
		cfg.Exporter = strings.ToLower(v)
	}
	if v, ok := sec["jsonl_path"].(string); ok {
		cfg.JSONLPath = v
	}
	if v, ok := sec["otlp_endpoint"].(string); ok {
		cfg.OTLPEndpoint = v
	}
	if v, ok := sec["retention_days"].(int64); ok {
		cfg.RetentionDays = int(v)
	}
	if v, ok := sec["queue_size"].(int64); ok {
		cfg.QueueSize = int(v)
	}
	return cfg
}

// defaultDir is $XDG_STATE_HOME/wonderful/telemetry, falling back to the user
// state dir; telemetry never writes into the workspace.
func defaultDir() string {
	if v := os.Getenv("WF_TELEMETRY_DIR"); v != "" {
		return v
	}
	if v := os.Getenv("XDG_STATE_HOME"); v != "" {
		return filepath.Join(v, "wonderful", "telemetry")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "state", "wonderful", "telemetry")
}

// ExporterFor builds the configured exporter. "none" (the default) returns nil,
// so a default run makes no outbound request and writes no export file.
func ExporterFor(cfg Config, w io.Writer) Exporter {
	switch cfg.Exporter {
	case "jsonl":
		if w == nil {
			return nil
		}
		return JSONL{W: w}
	case "otlp":
		if cfg.OTLPEndpoint == "" {
			return nil
		}
		return OTLP{Endpoint: cfg.OTLPEndpoint}
	}
	return nil
}

// ConfigForTest exposes the parsed config shape.
func ConfigForTest(path string) (enabled bool, exporter string, dir string) {
	c := LoadConfig(path)
	return c.Enabled, c.Exporter, c.Dir
}
