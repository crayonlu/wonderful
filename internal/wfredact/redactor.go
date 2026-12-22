// Package wfredact implements redact.default (issue 0504): one redactor that
// turns secrets into stable placeholders and can restore them on the write-back
// path. The tool registry is the single choke point that calls Redact.
package wfredact

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

type detector struct {
	kind string
	re   *regexp.Regexp
}

// The order matters: anthropic keys also start with "sk-", so they are matched
// before the generic OpenAI shape.
var detectors = []detector{
	{"anthropic_key", regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{20,}`)},
	{"openai_key", regexp.MustCompile(`sk-[A-Za-z0-9]{20,}`)},
	{"aws_access_key", regexp.MustCompile(`AKIA[0-9A-Z]{16}`)},
	{"github_token", regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{36,}`)},
	{"github_pat", regexp.MustCompile(`github_pat_[A-Za-z0-9_]{22,}`)},
	{"google_api_key", regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`)},
	{"slack_token", regexp.MustCompile(`xox[abprs]-[A-Za-z0-9-]{10,}`)},
	{"jwt", regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
	{"private_key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]+?-----END [A-Z ]*PRIVATE KEY-----`)},
}

var (
	placeholderRE = regexp.MustCompile(`\[REDACTED:([a-z0-9_]+):(\d+)\]`)
	entropyRE     = regexp.MustCompile(`[A-Za-z0-9+/=_-]{32,}`)
)

// Redactor is goroutine-safe.
type Redactor struct {
	mu       sync.Mutex
	disabled bool
	// extra are exact values (for example from env) not covered by a pattern.
	extra []string

	byPlaceholder map[string]string
	bySecret      map[string]string
	origins       map[string]string // placeholder -> "env:NAME" (no secret text)
	envOrigins    map[string]string // exact value -> origin
	resolvers     map[string]func(ref string) (string, bool)
	counters      map[string]int
	counts        map[string]int
}

// New builds a redactor. enabled=false returns an identity redactor that still
// reports Disabled so callers can emit WF6201.
func New(enabled bool, extra []string) *Redactor {
	values := make(map[string]string, len(extra))
	for _, v := range extra {
		values[v] = ""
	}
	return NewWithOrigins(enabled, values)
}

// NewWithOrigins adds the origin of each exact value (for example env:NAME), so
// a later process can restore it without persisting the secret.
func NewWithOrigins(enabled bool, values map[string]string) *Redactor {
	r := &Redactor{
		disabled:      !enabled,
		byPlaceholder: map[string]string{},
		bySecret:      map[string]string{},
		origins:       map[string]string{},
		envOrigins:    map[string]string{},
		resolvers:     map[string]func(ref string) (string, bool){},
		counters:      map[string]int{},
		counts:        map[string]int{},
	}
	for v, origin := range values {
		r.extra = append(r.extra, v)
		if origin != "" {
			r.envOrigins[v] = origin
		}
	}
	return r
}

// Disabled reports whether redaction was turned off.
func (r *Redactor) Disabled() bool { return r.disabled }

// Redact replaces every detected secret with a stable placeholder. It is
// idempotent: placeholders do not match any detector.
func (r *Redactor) Redact(s string) string {
	if r.disabled || s == "" {
		return s
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range detectors {
		s = d.re.ReplaceAllStringFunc(s, func(m string) string {
			return r.placeholderLocked(d.kind, m)
		})
	}
	// Longer exact values first so a short value cannot shadow a longer one.
	extra := append([]string(nil), r.extra...)
	sort.Slice(extra, func(i, j int) bool { return len(extra[i]) > len(extra[j]) })
	for _, v := range extra {
		if len(v) < 8 || !strings.Contains(s, v) {
			continue
		}
		s = strings.ReplaceAll(s, v, r.placeholderLocked(r.kindForLocked(v), v))
	}
	s = entropyRE.ReplaceAllStringFunc(s, func(m string) string {
		if isPlaceholder(m) || shannon(m) < 4.5 {
			return m
		}
		return r.placeholderLocked("high_entropy", m)
	})
	return s
}

func isPlaceholder(s string) bool {
	return strings.HasPrefix(s, "REDACTED") || strings.Contains(s, "REDACTED:")
}

// shannon returns bits per character; random base64 lands near 5-6, a hex SHA
// near 4, so 4.5 keeps hashes and words while catching key material.
func shannon(s string) float64 {
	if s == "" {
		return 0
	}
	var counts [256]int
	for i := 0; i < len(s); i++ {
		counts[s[i]]++
	}
	var h float64
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / float64(len(s))
		h -= p * math.Log2(p)
	}
	return h
}

// kindForLocked labels an exact value by its origin, so a placeholder tells the
// operator which store holds the real value.
func (r *Redactor) kindForLocked(value string) string {
	if strings.HasPrefix(r.envOrigins[value], "credential:") {
		return "credential"
	}
	return "env"
}

func (r *Redactor) placeholderLocked(kind, secret string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + secret))
	fp := hex.EncodeToString(sum[:8])
	if p, ok := r.bySecret[fp]; ok {
		r.counts[kind]++
		return p
	}
	n := r.counters[kind]
	r.counters[kind] = n + 1
	p := fmt.Sprintf("[REDACTED:%s:%d]", kind, n)
	r.bySecret[fp] = p
	r.byPlaceholder[p] = secret
	if origin := r.envOrigins[secret]; origin != "" {
		r.origins[p] = origin
	}
	r.counts[kind]++
	return p
}

// Restore replaces placeholders with their original values. Unknown
// placeholders are an error so a write-back never silently keeps a marker.
// Resolvers run outside the lock: a store lookup must not deadlock the redactor.
func (r *Redactor) Restore(s string) (string, error) {
	if r.disabled || s == "" {
		return s, nil
	}
	r.mu.Lock()
	pending := map[string]string{}
	var unknown string
	out := placeholderRE.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := r.byPlaceholder[m]; ok {
			return v
		}
		if origin, ok := r.origins[m]; ok {
			pending[m] = origin
			return m
		}
		unknown = m
		return m
	})
	r.mu.Unlock()
	for m, origin := range pending {
		if v := r.resolveOrigin(origin); v != "" {
			out = strings.ReplaceAll(out, m, v)
			continue
		}
		unknown = m
	}
	if unknown != "" {
		return "", &wfcore.WFError{Code: wfcore.WF6202, Op: "restore_collision",
			Msg:  "unknown redaction placeholder " + unknown,
			Hint: "redact and restore in the same process/vault"}
	}
	return out, nil
}

// RegisterSecret adds an exact value (for example a credential-store entry) so
// an accidental echo is redacted. origin is a non-secret label.
func (r *Redactor) RegisterSecret(value, origin string) {
	if r.disabled || len(value) < 8 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.extra {
		if v == value {
			return
		}
	}
	r.extra = append(r.extra, value)
	if origin != "" {
		r.envOrigins[value] = origin
	}
}

// RegisterOriginResolver lets the owning store restore its own placeholders, so
// the persisted vault holds labels rather than values.
func (r *Redactor) RegisterOriginResolver(prefix string, fn func(ref string) (string, bool)) {
	if prefix == "" || fn == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resolvers[prefix] = fn
}

func (r *Redactor) resolveOrigin(origin string) string {
	if v, ok := strings.CutPrefix(origin, "env:"); ok {
		return os.Getenv(v)
	}
	r.mu.Lock()
	resolvers := make(map[string]func(string) (string, bool), len(r.resolvers))
	for k, v := range r.resolvers {
		resolvers[k] = v
	}
	r.mu.Unlock()
	for prefix, fn := range resolvers {
		if ref, ok := strings.CutPrefix(origin, prefix); ok {
			if v, found := fn(ref); found {
				return v
			}
		}
	}
	return ""
}

// Counts returns hits per kind; it never contains matched text.
func (r *Redactor) Counts() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]int, len(r.counts))
	for k, v := range r.counts {
		out[k] = v
	}
	return out
}
