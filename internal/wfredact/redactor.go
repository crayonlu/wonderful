// Package wfredact implements redact.default (issue 0504): one redactor that
// turns secrets into stable placeholders and can restore them on the write-back
// path. The tool registry is the single choke point that calls Redact.
package wfredact

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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

var placeholderRE = regexp.MustCompile(`\[REDACTED:([a-z0-9_]+):(\d+)\]`)

// Redactor is goroutine-safe.
type Redactor struct {
	mu       sync.Mutex
	disabled bool
	// extra are exact values (for example from env) not covered by a pattern.
	extra []string

	byPlaceholder map[string]string
	bySecret      map[string]string
	counters      map[string]int
	counts        map[string]int
}

// New builds a redactor. enabled=false returns an identity redactor that still
// reports Disabled so callers can emit WF6201.
func New(enabled bool, extra []string) *Redactor {
	return &Redactor{
		disabled:      !enabled,
		extra:         append([]string(nil), extra...),
		byPlaceholder: map[string]string{},
		bySecret:      map[string]string{},
		counters:      map[string]int{},
		counts:        map[string]int{},
	}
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
		s = strings.ReplaceAll(s, v, r.placeholderLocked("env", v))
	}
	return s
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
	r.counts[kind]++
	return p
}

// Restore replaces placeholders with their original values. Unknown
// placeholders are an error so a write-back never silently keeps a marker.
func (r *Redactor) Restore(s string) (string, error) {
	if r.disabled || s == "" {
		return s, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var unknown string
	out := placeholderRE.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := r.byPlaceholder[m]; ok {
			return v
		}
		unknown = m
		return m
	})
	if unknown != "" {
		return "", &wfcore.WFError{Code: wfcore.WF6202, Op: "restore_collision",
			Msg:  "unknown redaction placeholder " + unknown,
			Hint: "redact and restore in the same process/vault"}
	}
	return out, nil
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
