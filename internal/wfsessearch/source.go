package wfsessearch

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore/message"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// sessionFile is one durable session database seen on disk.
type sessionFile struct {
	ID    string
	Path  string
	MTime int64
	Size  int64
}

func scanSessions(dir string) ([]sessionFile, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.db"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	out := make([]sessionFile, 0, len(paths))
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		out = append(out, sessionFile{
			ID:   strings.TrimSuffix(filepath.Base(p), ".db"),
			Path: p, MTime: st.ModTime().UnixNano(), Size: st.Size(),
		})
	}
	return out, nil
}

type sessionDoc struct {
	ID        string
	Cwd       string
	Title     string
	Content   string
	Hash      string
	UpdatedAt int64
	MTime     int64
	Size      int64
}

// readSession extracts one session's title and user prompts from its durable
// database. It never writes to the session file.
func readSession(f sessionFile) (sessionDoc, bool) {
	db, err := sql.Open("sqlite", f.Path)
	if err != nil {
		return sessionDoc{}, false
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`PRAGMA query_only=ON`); err != nil {
		return sessionDoc{}, false
	}
	doc := sessionDoc{ID: f.ID, MTime: f.MTime, Size: f.Size, UpdatedAt: f.MTime / int64(time.Second)}
	if v, ok := readCwd(db); ok {
		doc.Cwd = v
	}

	rows, err := db.Query(`SELECT model FROM wf_entries ORDER BY conv, seq, id`)
	if err != nil {
		return sessionDoc{}, false
	}
	defer rows.Close()
	var prompts []string
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return sessionDoc{}, false
		}
		prompts = append(prompts, userTexts(raw)...)
	}
	if err := rows.Err(); err != nil {
		return sessionDoc{}, false
	}
	if len(prompts) == 0 {
		return sessionDoc{}, false
	}
	doc.Title = firstLine(prompts[0], 120)
	doc.Content = truncate(strings.Join(prompts, "\n"), 64<<10)
	doc.Hash = sha256Hex(doc.Title + "\n" + doc.Content)
	return doc, true
}

func readCwd(db *sql.DB) (string, bool) {
	var raw []byte
	if err := db.QueryRow(`SELECT value FROM wf_documents WHERE kind='wf.agent' LIMIT 1`).Scan(&raw); err != nil {
		return "", false
	}
	var st struct {
		Cwd string `json:"cwd"`
	}
	if err := json.Unmarshal(raw, &st); err != nil || st.Cwd == "" {
		return "", false
	}
	return st.Cwd, true
}

// userTexts decodes one entry's tagged model array and returns user prompt
// texts. It reuses the durable codec so the index cannot drift from storage.
func userTexts(raw []byte) []string {
	items, err := wfdurable.UnmarshalItems(raw)
	if err != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		u, ok := it.(message.ItemUser)
		if !ok {
			continue
		}
		for _, c := range u.Content {
			if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
				out = append(out, c.Text)
			}
		}
	}
	return out
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return truncate(s, max)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && (s[cut]&0xc0) == 0x80 { // do not split a UTF-8 rune
		cut--
	}
	return s[:cut]
}

func snippet(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	return truncate(s, max)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
