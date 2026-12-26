package wfmemory_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfmemory"
)

// toyEmbedder is a deterministic keyword-axis embedder: texts sharing a topic
// axis get parallel vectors, texts on different axes are orthogonal. It lets
// the tests measure lexical (FTS) recall against semantic (vector) recall.
type toyEmbedder struct {
	mu    sync.Mutex
	calls int
	fail  bool
}

var toyAxes = [][]string{
	{"deploy", "deploying", "release", "releases", "ship", "shipping", "production", "launch"},
	{"database", "postgres", "postgresql", "sql", "storage", "migration"},
	{"auth", "login", "oauth", "token", "password", "session"},
}

func toyVector(text string) []float32 {
	v := make([]float32, len(toyAxes))
	low := strings.ToLower(text)
	for a, words := range toyAxes {
		for _, w := range words {
			if strings.Contains(low, w) {
				v[a]++
			}
		}
	}
	return v
}

func (e *toyEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	e.mu.Lock()
	e.calls++
	fail := e.fail
	e.mu.Unlock()
	if fail {
		return nil, errors.New("embedder down")
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = toyVector(t)
	}
	return out, nil
}

func countVectorObjects(t *testing.T, indexPath string) int {
	t.Helper()
	db, err := sql.Open("sqlite", indexPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name LIKE '%vec%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// AC-7 (default off): with vector.enabled=false no vector table exists and a
// paraphrase FTS cannot match returns nothing.
func TestVectorAdapterDisabledByDefault(t *testing.T) {
	s, cfg := newStore(t, nil)
	ctx := context.Background()
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "deploying releases carefully"); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(ctx, "ship production", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Fatalf("FTS-only store matched a paraphrase: %+v", hits)
	}
	if n := countVectorObjects(t, filepath.Join(cfg.Root, "index.sqlite")); n != 0 {
		t.Fatalf("vector objects = %d, want 0", n)
	}
}

// BF-0204-VECTOR: enabled adapter embeds entries and recalls the semantically
// related memory for a query with no lexical overlap.
func TestVectorSearchFindsSemanticMatch(t *testing.T) {
	s, cfg := newStore(t, func(c *wfmemory.Config) { c.Search.Vector.Enabled = true })
	ctx := context.Background()
	emb := &toyEmbedder{}
	if err := s.SetEmbedder(emb); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "deploying releases carefully"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "postgres migration notes"); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(ctx, "ship production", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || !strings.Contains(hits[0].Body, "deploying releases") {
		t.Fatalf("vector search missed the semantic match: %+v", hits)
	}
	if hits[0].Rank <= 0 {
		t.Fatalf("vector hit rank = %d, want > 0 (similarity-derived)", hits[0].Rank)
	}
	if n := countVectorObjects(t, filepath.Join(cfg.Root, "index.sqlite")); n == 0 {
		t.Fatal("enabled adapter created no vector table")
	}
	if emb.calls == 0 {
		t.Fatal("embedder was never called")
	}
}

// BF-0204-VECTOR: recall comparison on paraphrased queries — FTS-only finds
// none, the vector adapter finds all.
func TestVectorRecallComparison(t *testing.T) {
	ctx := context.Background()
	memories := []string{
		"deploying releases carefully",
		"postgres migration notes",
		"oauth token rotation",
	}
	queries := []string{"ship production", "sql storage", "login password"}
	want := []string{"deploying releases", "postgres migration", "oauth token"}

	ftsStore, _ := newStore(t, nil)
	for _, m := range memories {
		if _, err := ftsStore.Remember(ctx, wfmemory.ScopeUser, m); err != nil {
			t.Fatal(err)
		}
	}
	ftsRecall := 0
	for i, q := range queries {
		hits, err := ftsStore.Search(ctx, q, nil, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			if strings.Contains(h.Body, want[i]) {
				ftsRecall++
				break
			}
		}
	}

	vecStore, _ := newStore(t, func(c *wfmemory.Config) { c.Search.Vector.Enabled = true })
	if err := vecStore.SetEmbedder(&toyEmbedder{}); err != nil {
		t.Fatal(err)
	}
	for _, m := range memories {
		if _, err := vecStore.Remember(ctx, wfmemory.ScopeUser, m); err != nil {
			t.Fatal(err)
		}
	}
	vecRecall := 0
	for i, q := range queries {
		hits, err := vecStore.Search(ctx, q, nil, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			if strings.Contains(h.Body, want[i]) {
				vecRecall++
				break
			}
		}
	}
	if ftsRecall != 0 {
		t.Fatalf("paraphrase queries should miss FTS-only, got recall %d/3", ftsRecall)
	}
	if vecRecall != len(queries) {
		t.Fatalf("vector recall = %d/%d, want all", vecRecall, len(queries))
	}
}

// BF-0204-VECTOR: an embedder outage is fail-open — FTS keeps answering.
func TestVectorDegradesToFTSOnEmbedderFailure(t *testing.T) {
	s, _ := newStore(t, func(c *wfmemory.Config) { c.Search.Vector.Enabled = true })
	ctx := context.Background()
	emb := &toyEmbedder{fail: true}
	if err := s.SetEmbedder(emb); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "deploy pipeline notes"); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(ctx, "deploy", nil, 10)
	if err != nil {
		t.Fatalf("search failed while embedder was down: %v", err)
	}
	if len(hits) == 0 || !strings.Contains(hits[0].Body, "deploy pipeline") {
		t.Fatalf("FTS result lost on embedder failure: %+v", hits)
	}
}

// BF-0204-VECTOR: the configured OpenAI-compatible HTTP embedder is used when
// vector.enabled = true, with the model, bearer key and input batch on the wire.
func TestHTTPEmbedderRoundTrip(t *testing.T) {
	var mu sync.Mutex
	var calls int
	var sawModel, sawAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		calls++
		sawModel, sawAuth = body.Model, r.Header.Get("Authorization")
		mu.Unlock()
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		resp := struct {
			Data []item `json:"data"`
		}{}
		for i, in := range body.Input {
			resp.Data = append(resp.Data, item{Index: i, Embedding: toyVector(in)})
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	t.Setenv("WF_TEST_EMBED_KEY", "test-key")
	s, _ := newStore(t, func(c *wfmemory.Config) {
		c.Search.Vector = wfmemory.VectorConfig{
			Enabled: true, Endpoint: srv.URL + "/v1/embeddings", Model: "toy-embed", APIKeyEnv: "WF_TEST_EMBED_KEY",
		}
	})
	ctx := context.Background()
	if _, err := s.Remember(ctx, wfmemory.ScopeUser, "deploying releases carefully"); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(ctx, "ship production", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || !strings.Contains(hits[0].Body, "deploying releases") {
		t.Fatalf("HTTP embedder did not enable semantic recall: %+v", hits)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls == 0 || sawModel != "toy-embed" || sawAuth != "Bearer test-key" {
		t.Fatalf("embedding request: calls=%d model=%q auth=%q", calls, sawModel, sawAuth)
	}
}
