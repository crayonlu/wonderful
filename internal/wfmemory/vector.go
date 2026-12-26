package wfmemory

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Vector retrieval adapter (issue 0204, BF-0204-VECTOR).
//
// FTS5 + the CJK LIKE fallback stay the primary, always-on retrieval path.
// When [plugins.options.memory.search.vector] enabled = true the store also
// embeds each entry through an Embedder and answers a query with the rows FTS
// could not match lexically (paraphrases, synonyms). Everything vector-related
// is additive and fail-open: an embedding error leaves the FTS result intact,
// and with the adapter disabled no vector table exists and no request is made.

// Embedder is the embedding-provider seam. It is deliberately tiny so a test
// or a local gateway can implement it without pulling in an SDK.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// HTTPEmbedder calls an OpenAI-compatible POST /embeddings endpoint.
type HTTPEmbedder struct {
	Endpoint string
	Model    string
	APIKey   string
	Client   *http.Client
}

// Embed implements Embedder.
func (e *HTTPEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if e.Endpoint == "" {
		return nil, errors.New("vector: empty embeddings endpoint")
	}
	client := e.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	body, err := json.Marshal(map[string]any{"model": e.Model, "input": texts})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if e.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+e.APIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vector: embeddings endpoint returned %d", resp.StatusCode)
	}
	var out struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("vector: decode embeddings: %w", err)
	}
	if len(out.Data) != len(texts) {
		return nil, fmt.Errorf("vector: got %d embeddings for %d inputs", len(out.Data), len(texts))
	}
	vecs := make([][]float32, len(texts))
	for _, d := range out.Data {
		if d.Index < 0 || d.Index >= len(vecs) {
			return nil, errors.New("vector: embedding index out of range")
		}
		vecs[d.Index] = d.Embedding
	}
	for i, v := range vecs {
		if len(v) == 0 {
			return nil, fmt.Errorf("vector: empty embedding at %d", i)
		}
	}
	return vecs, nil
}

// SetEmbedder injects an embedding provider (tests or a host-built gateway).
// With the adapter enabled it creates the vector table on demand.
func (s *Store) SetEmbedder(e Embedder) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.embedder = e
	if s.cfg.Search.Vector.Enabled && e != nil {
		return s.idx.ensureVectorTable()
	}
	return nil
}

func (s *Store) vectorEnabled() bool {
	return s.cfg.Search.Vector.Enabled && s.embedder != nil
}

// initVector wires the configured embedder and vector table at Open time.
func (s *Store) initVector() error {
	v := s.cfg.Search.Vector
	if !v.Enabled {
		return nil
	}
	if err := s.idx.ensureVectorTable(); err != nil {
		return err
	}
	if s.embedder == nil && v.Endpoint != "" {
		key := ""
		if v.APIKeyEnv != "" {
			key = os.Getenv(v.APIKeyEnv)
		}
		s.embedder = &HTTPEmbedder{Endpoint: v.Endpoint, Model: v.Model, APIKey: key}
	}
	return nil
}

func (x *index) ensureVectorTable() error {
	if _, err := x.db.Exec(`CREATE TABLE IF NOT EXISTS entries_vec(
  entry_id INTEGER PRIMARY KEY,
  dim INTEGER NOT NULL,
  vec BLOB NOT NULL
)`); err != nil {
		return err
	}
	x.vec = true
	return nil
}

// indexVectors embeds the entries of one replaced file and stores their
// vectors. Any embedder failure is swallowed: FTS stays authoritative.
func (s *Store) indexVectors(ctx context.Context, ids []int64, entries []Entry) {
	if !s.vectorEnabled() || len(ids) == 0 || len(ids) != len(entries) {
		return
	}
	texts := make([]string, len(entries))
	for i, e := range entries {
		texts[i] = strings.TrimSpace(e.Title + "\n" + e.Body)
	}
	vecs, err := s.embedder.Embed(ctx, texts)
	if err != nil || len(vecs) != len(ids) {
		return
	}
	for i, id := range ids {
		_ = s.idx.putVector(ctx, id, vecs[i])
	}
}

func (x *index) putVector(ctx context.Context, entryID int64, vec []float32) error {
	blob := encodeVec(vec)
	_, err := x.db.ExecContext(ctx,
		`INSERT INTO entries_vec(entry_id,dim,vec) VALUES(?,?,?)
		 ON CONFLICT(entry_id) DO UPDATE SET dim=excluded.dim, vec=excluded.vec`,
		entryID, len(vec), blob)
	return err
}

// vectorSearch returns the entries whose embedding is close to the query
// embedding, ordered by cosine similarity (Rank = round(sim*1000), higher is
// better, matching the FTS rank direction).
func (s *Store) vectorSearch(ctx context.Context, q string, scope *Scope, limit int) ([]Hit, error) {
	if !s.vectorEnabled() {
		return nil, nil
	}
	qv, err := s.embedder.Embed(ctx, []string{q})
	if err != nil || len(qv) != 1 {
		return nil, nil
	}
	query := `SELECT e.scope, e.path, e.line, e.title, e.body, v.dim, v.vec
	          FROM entries_vec v JOIN entries e ON e.id = v.entry_id WHERE 1=1`
	args := []any{}
	if scope != nil {
		query += ` AND e.scope = ?`
		args = append(args, string(*scope))
	}
	if s.cfg.SessionID != "" {
		query += ` AND (e.session = '' OR e.session = ?)`
		args = append(args, s.cfg.SessionID)
	}
	rows, err := s.idx.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF4305, Op: "search_vector", Msg: err.Error()}
	}
	defer rows.Close()
	floor := s.cfg.Search.Vector.MinScore
	var out []Hit
	for rows.Next() {
		var h Hit
		var dim int
		var blob []byte
		if err := rows.Scan(&h.Scope, &h.Path, &h.Line, &h.Title, &h.Body, &dim, &blob); err != nil {
			return nil, err
		}
		sim := cosine(qv[0], decodeVec(blob, dim))
		if sim < floor {
			continue
		}
		h.Rank = int(math.Round(sim * 1000))
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Rank != out[j].Rank {
			return out[i].Rank > out[j].Rank
		}
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Line < out[j].Line
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func encodeVec(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(f))
	}
	return b
}

func decodeVec(b []byte, dim int) []float32 {
	if dim <= 0 || len(b) < 4*dim {
		return nil
	}
	v := make([]float32, dim)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v
}

func cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

func hitKey(h Hit) string { return fmt.Sprintf("%s|%s|%d", h.Scope, h.Path, h.Line) }
