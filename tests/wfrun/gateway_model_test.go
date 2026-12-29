package wfrun_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcli"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfheadless"
	"github.com/crayonlu/wonderful/internal/wfprovider"
	"github.com/crayonlu/wonderful/internal/wfrun"
	"github.com/crayonlu/wonderful/internal/wftestkit"
)

// TestZeroConfigRunUsesRemoteGatewayModel proves a real zero-config turn sends
// the gateway's default (or WF_MODEL) instead of the unknown gpt-4o (0861).
func TestZeroConfigRunUsesRemoteGatewayModel(t *testing.T) {
	const secret = "magpie-secret-key"
	for _, tc := range []struct {
		name, wfModel, wantModel string
	}{
		{"remote default", "", "auto/hy4.1-flash"},
		{"WF_MODEL override", "gateway/alias", "gateway/alias"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var catalogHits, chatHits int
			var chatModel, chatAuth string
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
					catalogHits++
					if auth := r.Header.Get("Authorization"); auth != "Bearer "+secret {
						t.Errorf("catalogue Authorization = %q, want Bearer <key>", auth)
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"auto/hy4.1-flash"}]}`))
					return
				}
				chatHits++
				var body struct {
					Model string `json:"model"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				chatModel = body.Model
				chatAuth = r.Header.Get("Authorization")
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte(wftestkit.SSEOpenAIText("gateway-pong", "stop", nil)))
			}))
			defer gateway.Close()

			home := t.TempDir()
			wfHome := filepath.Join(home, ".wonderful")
			t.Setenv("HOME", home)
			t.Setenv("WF_HOME", wfHome)
			t.Setenv("WF_CONFIG", "")
			t.Setenv("WF_NO_AUTODISCOVER", "")
			t.Setenv("OPENAI_API_KEY", secret)
			t.Setenv("OPENAI_BASE_URL", gateway.URL+"/v1")
			t.Setenv("WF_MODEL", tc.wfModel)
			t.Setenv("WF_SESSION_DIR", filepath.Join(t.TempDir(), "sessions"))
			t.Setenv("WF_CREDENTIALS_PATH", filepath.Join(t.TempDir(), "credentials.toml"))
			t.Setenv("WF_USAGE_LEDGER", filepath.Join(t.TempDir(), "usage.sqlite"))
			t.Setenv("WF_WORKSPACE", t.TempDir())
			t.Setenv("WF_HOOKS_CONFIG", "")
			t.Setenv("WF_ASK_HEADLESS_POLICY", "no_response")
			for _, k := range []string{
				"ANTHROPIC_API_KEY", "DEEPSEEK_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY",
				"OPENROUTER_API_KEY", "XAI_API_KEY", "OLLAMA_HOST",
			} {
				t.Setenv(k, "")
			}

			wfprovider.ResetModelsForTest()
			defer wfprovider.ResetModelsForTest()

			var out bytes.Buffer
			w := wfheadless.NewWriter(wfheadless.FormatJSON, &out, "s-gateway")
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			resp, err := wfrun.Run(ctx, wfcli.HeadlessRequest{Prompt: "hi", SessionID: "s-gateway", Sink: w})
			if err != nil {
				t.Fatalf("wfrun.Run = %v", err)
			}
			if resp.Exit != wfcore.ExitStop {
				t.Fatalf("exit = %s", resp.Exit)
			}
			if _, err := w.Result(wfheadless.StopReasonFromExit(resp.Exit), resp.Usage); err != nil {
				t.Fatal(err)
			}
			var rr wfheadless.RunResult
			if err := json.Unmarshal(out.Bytes(), &rr); err != nil {
				t.Fatalf("not JSON: %v\n%s", err, out.String())
			}
			if rr.Text != "gateway-pong" {
				t.Fatalf("text = %q, want gateway-pong", rr.Text)
			}
			mu.Lock()
			defer mu.Unlock()
			if catalogHits == 0 || chatHits != 1 {
				t.Fatalf("catalogue hits = %d, chat hits = %d, want >=1 and 1", catalogHits, chatHits)
			}
			if chatModel != tc.wantModel {
				t.Fatalf("chat model = %q, want %q", chatModel, tc.wantModel)
			}
			if chatAuth != "Bearer "+secret {
				t.Fatalf("chat Authorization = %q, want Bearer <key>", chatAuth)
			}
			if _, err := os.Stat(filepath.Join(wfHome, "config.toml")); !os.IsNotExist(err) {
				t.Fatalf("config.toml must not exist, stat = %v", err)
			}
		})
	}
}
