package wfmemory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/crayonlu/wonderful/internal/wfcore"
)

// Accept applies a pending proposal to the truth.
func (s *Store) Accept(ctx context.Context, id string) error {
	return s.decide(ctx, id, true)
}

// Reject marks a pending proposal rejected without touching the truth.
func (s *Store) Reject(ctx context.Context, id string) error {
	return s.decide(ctx, id, false)
}

func (s *Store) decide(ctx context.Context, id string, accept bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	scope, inbox, idx, err := s.locateLocked(id)
	if err != nil {
		return err
	}
	p := inbox[idx]
	if p.Status != StatusPending {
		return &wfcore.WFError{Code: wfcore.WF4304, Op: "already_decided",
			Msg: fmt.Sprintf("proposal %s is already %s", id, p.Status)}
	}
	if accept {
		if err := s.applyProposalLocked(ctx, scope, p); err != nil {
			return err
		}
		p.Status = StatusAccepted
	} else {
		p.Status = StatusRejected
	}
	p.DecidedTS = time.Now().UTC()
	inbox[idx] = p
	return s.writeInboxLocked(scope, inbox)
}

func (s *Store) applyProposalLocked(ctx context.Context, scope Scope, p Proposal) error {
	dir, err := s.scopeDir(scope)
	if err != nil {
		return err
	}
	indexPath := filepath.Join(dir, "MEMORY.md")
	before := shaOf(indexPath)
	index, _ := os.ReadFile(indexPath)

	if p.Action == ActionNone {
		return nil
	}
	title := titleOf(p.Text, p.Target)
	slug := p.Target
	if slug == "" {
		slug = slugify(title)
	}
	newIndex, topic := mergeAccepted(string(index), title, slug, p.Text, p.Action, time.Now().UTC())
	rel := filepath.Join("topics", slug+".md")
	if p.Action == ActionDelete {
		topicPath, err := SafeJoin(dir, rel)
		if err != nil {
			return err
		}
		_ = os.Remove(topicPath)
	} else {
		topicPath, err := SafeJoin(dir, rel)
		if err != nil {
			return err
		}
		if err := atomicWrite(topicPath, []byte(topic), 0o600); err != nil {
			return err
		}
	}
	if err := atomicWrite(indexPath, []byte(newIndex+"\n"), 0o600); err != nil {
		return err
	}
	if err := s.idx.appendEvent(ctx, Event{
		TS: time.Now().UTC(), Actor: ActorUser, Op: p.Action, Path: rel,
		BeforeSHA: before, AfterSHA: shaOf(indexPath), SessionID: s.indexSession(scope),
	}); err != nil {
		return err
	}
	return s.reindexFilesLocked(ctx, scope, []string{"MEMORY.md", rel})
}

func (s *Store) locateLocked(id string) (Scope, []Proposal, int, error) {
	scopes := []Scope{ScopeUser, ScopeProject}
	if s.cfg.SessionID != "" {
		scopes = append(scopes, ScopeSession)
	}
	for _, sc := range scopes {
		inbox, err := s.readInboxLocked(sc)
		if err != nil {
			return "", nil, 0, err
		}
		for i, p := range inbox {
			if p.ID == id {
				return sc, inbox, i, nil
			}
		}
	}
	return "", nil, 0, &wfcore.WFError{Code: wfcore.WF4303, Op: "proposal_not_found", Msg: id}
}

func (s *Store) inboxPath(scope Scope) (string, error) {
	dir, err := s.scopeDir(scope)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "inbox.jsonl"), nil
}

// readInboxLocked tolerates a truncated or corrupt line: it is skipped.
func (s *Store) readInboxLocked(scope Scope) ([]Proposal, error) {
	path, err := s.inboxPath(scope)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Proposal
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var p Proposal
		if err := json.Unmarshal([]byte(line), &p); err != nil {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func (s *Store) writeInboxLocked(scope Scope, inbox []Proposal) error {
	path, err := s.inboxPath(scope)
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, p := range inbox {
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	return atomicWrite(path, []byte(b.String()), 0o600)
}
