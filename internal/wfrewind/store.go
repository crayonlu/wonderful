package wfrewind

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
)

// PluginID is the built-in rewind plugin id.
const PluginID wfcore.PluginID = "rewind.shadowgit"

// Scope selects what a restore touches.
type Scope string

const (
	ScopeConversation Scope = "conversation"
	ScopeFiles        Scope = "files"
	ScopeBoth         Scope = "both"
)

// Checkpoint is one snapshot recorded for a user turn.
type Checkpoint struct {
	Session     string    `json:"session,omitempty"`
	UserEntryID uint64    `json:"user_entry_id"`
	Commit      string    `json:"commit"`
	Tree        string    `json:"tree"`
	TS          time.Time `json:"ts"`
}

// RestoreRequest is one rewind.
type RestoreRequest struct {
	To    uint64
	Scope Scope
	Force bool
}

// Store owns one shadow repository for one working directory.
type Store struct {
	cfg     Config
	workdir string
	dir     string
	repo    *git.Repository

	mu          sync.Mutex
	checkpoints []Checkpoint
	revert      string

	sess *wfdurable.Session
	conv wfdurable.ConversationID
}

// Open prepares the shadow repository. It never writes the user's .git.
func Open(cfg Config, workdir string) (*Store, error) {
	cfg = cfg.withDefaults()
	abs, err := filepath.Abs(workdir)
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	sum := sha256.Sum256([]byte(abs))
	dir := filepath.Join(cfg.ShadowDir, hex.EncodeToString(sum[:]))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	repo, err := git.PlainOpen(dir)
	if err == git.ErrRepositoryNotExists {
		repo, err = git.PlainInit(dir, true)
	}
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF7202, Op: "shadow_open",
			Msg: "shadow repository is unusable: " + err.Error(), Hint: "remove " + dir}
	}
	// A shadow repository without an object store cannot restore anything, so
	// fail closed instead of pretending the checkpoint exists.
	if info, err := os.Stat(filepath.Join(dir, "objects")); err != nil || !info.IsDir() {
		return nil, &wfcore.WFError{Code: wfcore.WF7202, Op: "shadow_corrupt",
			Msg: "shadow repository has no object store", Hint: "remove " + dir}
	}
	s := &Store{cfg: cfg, workdir: abs, dir: dir, repo: repo}
	if err := s.loadCheckpoints(); err != nil {
		return nil, err
	}
	return s, nil
}

// Close releases the store (go-git keeps no open handles, so this is a no-op
// kept for symmetry with other plugins).
func (s *Store) Close() {}

// Dir returns the shadow directory (tests assert it is outside the workdir).
func (s *Store) Dir() string { return s.dir }

// CanUndo reports whether a restore can still be undone.
func (s *Store) CanUndo() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revert != ""
}

// Workdir returns the canonical working directory.
func (s *Store) Workdir() string { return s.workdir }

// AttachSession enables conversation rewind and side-effect scanning.
func (s *Store) AttachSession(sess *wfdurable.Session, conv wfdurable.ConversationID) {
	s.sess, s.conv = sess, conv
}

// Checkpoint snapshots the worktree and records it for one user turn.
func (s *Store) Checkpoint(ctx context.Context, userEntryID uint64) (Checkpoint, error) {
	_ = ctx
	s.mu.Lock()
	defer s.mu.Unlock()
	tree, err := s.snapshot()
	if err != nil {
		return Checkpoint{}, err
	}
	commit, err := commitTree(s.repo, tree, fmt.Sprintf("checkpoint %d", userEntryID))
	if err != nil {
		return Checkpoint{}, &wfcore.WFError{Code: wfcore.WF7202, Op: "shadow_commit", Msg: err.Error()}
	}
	ref := plumbing.NewHashReference(plumbing.ReferenceName(s.refName(userEntryID)), commit)
	if err := s.repo.Storer.SetReference(ref); err != nil {
		return Checkpoint{}, &wfcore.WFError{Code: wfcore.WF7202, Op: "shadow_ref", Msg: err.Error()}
	}
	cp := Checkpoint{Session: s.session(), UserEntryID: userEntryID,
		Commit: commit.String(), Tree: tree.String(), TS: time.Now().UTC()}
	replaced := false
	for i, old := range s.checkpoints {
		if old.UserEntryID == userEntryID && s.sameSession(old) {
			s.checkpoints[i], replaced = cp, true
		}
	}
	if !replaced {
		s.checkpoints = append(s.checkpoints, cp)
	}
	if err := s.saveCheckpoints(); err != nil {
		return Checkpoint{}, err
	}
	return cp, nil
}

// Checkpoints returns this session's checkpoints, oldest first.
func (s *Store) Checkpoints() []Checkpoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Checkpoint, 0, len(s.checkpoints))
	for _, cp := range s.checkpoints {
		if s.sameSession(cp) {
			out = append(out, cp)
		}
	}
	return out
}

// session is the scope name; legacy checkpoints written before scoping count as
// the root session.
func (s *Store) session() string {
	if s.cfg.Session == "" {
		return "root"
	}
	return s.cfg.Session
}

func (s *Store) sameSession(cp Checkpoint) bool {
	name := cp.Session
	if name == "" {
		name = "root"
	}
	return name == s.session()
}

func (s *Store) refName(entry uint64) string {
	return fmt.Sprintf("refs/checkpoints/%s/%d", s.session(), entry)
}

// Restore rewinds files and/or the conversation, returning the side effects it
// could not revert.
func (s *Store) Restore(ctx context.Context, req RestoreRequest) ([]Disclosure, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp, ok := s.find(req.To)
	if !ok {
		return nil, &wfcore.WFError{Code: wfcore.WF7201, Op: "checkpoint_missing",
			Msg: fmt.Sprintf("no checkpoint for user entry %d", req.To)}
	}
	disclosures, err := s.disclosuresFor(req.To)
	if err != nil {
		return nil, err
	}
	if req.Scope == ScopeFiles || req.Scope == ScopeBoth {
		if err := s.restoreFiles(cp, req.Force); err != nil {
			return nil, err
		}
	}
	if req.Scope == ScopeConversation || req.Scope == ScopeBoth {
		if s.sess == nil {
			return nil, &wfcore.WFError{Code: wfcore.WF7203, Op: "no_session",
				Msg: "conversation rewind needs a session"}
		}
		if _, err := s.sess.Rewind(ctx, s.conv, wfdurable.EntryID(cp.UserEntryID)); err != nil {
			return nil, err
		}
	}
	return disclosures, nil
}

// restoreFiles snapshots the current tree for undo, then checks out the target.
func (s *Store) restoreFiles(cp Checkpoint, force bool) error {
	current, err := s.snapshot()
	if err != nil {
		return err
	}
	if !force {
		if latest, ok := s.latest(); ok && current.String() != latest.Tree {
			return &wfcore.WFError{Code: wfcore.WF7203, Op: "worktree_changed",
				Msg: "the worktree changed since the last checkpoint", Hint: "re-run with force to overwrite"}
		}
	}
	revert, err := commitTree(s.repo, current, "restore-revert")
	if err != nil {
		return &wfcore.WFError{Code: wfcore.WF7202, Op: "shadow_commit", Msg: err.Error()}
	}
	target := plumbing.NewHash(cp.Tree)
	if err := checkoutTree(s.repo, target, s.workdir, s.skipPaths()); err != nil {
		return &wfcore.WFError{Code: wfcore.WF7203, Op: "checkout", Msg: err.Error()}
	}
	s.revert = revert.String()
	return nil
}

// DiffFiles lists the worktree paths that restoring to target would change,
// computed as the diff between the current worktree snapshot and the target
// checkpoint tree. It never mutates the worktree.
func (s *Store) DiffFiles(ctx context.Context, target uint64) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cp, ok := s.find(target)
	if !ok {
		return nil, &wfcore.WFError{Code: wfcore.WF7201, Op: "checkpoint_missing",
			Msg: fmt.Sprintf("no checkpoint for user entry %d", target)}
	}
	cur, err := s.snapshot()
	if err != nil {
		return nil, err
	}
	curTree, err := s.repo.TreeObject(cur)
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF7202, Op: "shadow_tree", Msg: err.Error()}
	}
	targetTree, err := s.repo.TreeObject(plumbing.NewHash(cp.Tree))
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF7202, Op: "shadow_tree", Msg: err.Error()}
	}
	changes, err := curTree.Diff(targetTree)
	if err != nil {
		return nil, &wfcore.WFError{Code: wfcore.WF7202, Op: "shadow_diff", Msg: err.Error()}
	}
	set := map[string]bool{}
	for _, ch := range changes {
		name := ch.To.Name
		if name == "" {
			name = ch.From.Name
		}
		if name != "" {
			set[name] = true
		}
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

// UndoRestore returns the worktree to the state before the last restore.
func (s *Store) UndoRestore(ctx context.Context) error {
	_ = ctx
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revert == "" {
		return &wfcore.WFError{Code: wfcore.WF7203, Op: "no_revert", Msg: "nothing to undo"}
	}
	h := plumbing.NewHash(s.revert)
	commit, err := s.repo.CommitObject(h)
	if err != nil {
		return &wfcore.WFError{Code: wfcore.WF7202, Op: "revert_commit", Msg: err.Error()}
	}
	if err := checkoutTree(s.repo, commit.TreeHash, s.workdir, s.skipPaths()); err != nil {
		return &wfcore.WFError{Code: wfcore.WF7203, Op: "checkout", Msg: err.Error()}
	}
	s.revert = ""
	return nil
}

func (s *Store) find(id uint64) (Checkpoint, bool) {
	for _, cp := range s.checkpoints {
		if cp.UserEntryID == id && s.sameSession(cp) {
			return cp, true
		}
	}
	return Checkpoint{}, false
}

func (s *Store) latest() (Checkpoint, bool) {
	var latest Checkpoint
	found := false
	for _, cp := range s.checkpoints {
		if !s.sameSession(cp) {
			continue
		}
		if !found || cp.TS.After(latest.TS) {
			latest, found = cp, true
		}
	}
	return latest, found
}

func (s *Store) snapshot() (plumbing.Hash, error) {
	b := &treeBuilder{
		repo: s.repo, root: s.workdir, skip: s.skipPaths(),
		ignore: loadIgnore(s.workdir), maxByte: s.cfg.MaxSnapshotBytes,
	}
	h, err := b.buildTree()
	if err != nil {
		var we *wfcore.WFError
		if asWFError(err, &we) {
			return plumbing.ZeroHash, we
		}
		return plumbing.ZeroHash, &wfcore.WFError{Code: wfcore.WF7202, Op: "snapshot", Msg: err.Error()}
	}
	return h, nil
}

// skipPaths keeps the shadow dir out of the snapshot when it lives inside the
// worktree.
func (s *Store) skipPaths() []string {
	rel, err := filepath.Rel(s.workdir, s.cfg.ShadowDir)
	if err != nil || rel == "." || filepath.IsAbs(rel) || len(rel) >= 2 && rel[:2] == ".." {
		return nil
	}
	return []string{filepath.ToSlash(rel)}
}

func (s *Store) loadCheckpoints() error {
	b, err := os.ReadFile(filepath.Join(s.dir, "checkpoints.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := json.Unmarshal(b, &s.checkpoints); err != nil {
		return &wfcore.WFError{Code: wfcore.WF7202, Op: "checkpoints_corrupt", Msg: err.Error()}
	}
	return nil
}

func (s *Store) saveCheckpoints() error {
	b, err := json.MarshalIndent(s.checkpoints, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, "checkpoints.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, "checkpoints.json"))
}

func errTooLarge(got, max int64) error {
	return &wfcore.WFError{Code: wfcore.WF7202, Op: "snapshot_too_large",
		Msg: fmt.Sprintf("worktree snapshot is %d bytes, limit is %d", got, max)}
}

func asWFError(err error, target **wfcore.WFError) bool {
	if e, ok := err.(*wfcore.WFError); ok {
		*target = e
		return true
	}
	return false
}
