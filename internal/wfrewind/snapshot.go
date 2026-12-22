package wfrewind

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	ignore "github.com/sabhiram/go-gitignore"
)

// treeBuilder writes blobs and trees into a shadow repository.
type treeBuilder struct {
	repo    *git.Repository
	root    string
	skip    []string
	ignore  *Matcher
	bytes   int64
	maxByte int64
}

// Matcher matches repository-relative paths against .gitignore.
type Matcher struct{ m *ignore.GitIgnore }

// MatchesPath reports whether the path is ignored.
func (m *Matcher) MatchesPath(p string) bool { return m != nil && m.m != nil && m.m.MatchesPath(p) }

// loadIgnore reads <root>/.gitignore when present.
func loadIgnore(root string) *Matcher {
	b, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		return &Matcher{}
	}
	return &Matcher{m: ignore.CompileIgnoreLines(strings.Split(string(b), "\n")...)}
}

// buildTree snapshots root and returns the root tree hash.
func (b *treeBuilder) buildTree() (plumbing.Hash, error) {
	return b.buildDir(b.root, "")
}

func (b *treeBuilder) buildDir(dir, rel string) (plumbing.Hash, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	// Git orders a tree by name with directories treated as "name/", so a
	// directory "foo" sorts after "foo.txt" and before "foo2".
	sort.Slice(entries, func(i, j int) bool {
		return treeSortKey(entries[i]) < treeSortKey(entries[j])
	})
	var out []object.TreeEntry
	for _, e := range entries {
		name := e.Name()
		childRel := name
		if rel != "" {
			childRel = rel + "/" + name
		}
		if b.skipPath(childRel, name, e.IsDir()) {
			continue
		}
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			continue // symlinks are never snapshotted or followed
		}
		if e.IsDir() {
			h, err := b.buildDir(path, childRel)
			if err != nil {
				return plumbing.ZeroHash, err
			}
			out = append(out, object.TreeEntry{Name: name, Mode: filemode.Dir, Hash: h})
			continue
		}
		if b.ignore != nil && b.ignore.MatchesPath(childRel) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		b.bytes += int64(len(data))
		if b.maxByte > 0 && b.bytes > b.maxByte {
			return plumbing.ZeroHash, errTooLarge(b.bytes, b.maxByte)
		}
		h, err := b.writeBlob(data)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		out = append(out, object.TreeEntry{Name: name, Mode: filemode.Regular, Hash: h})
	}
	return b.writeTree(out)
}

// treeSortKey is the git tree ordering key: directories compare as "name/".
func treeSortKey(e os.DirEntry) string {
	if e.IsDir() {
		return e.Name() + "/"
	}
	return e.Name()
}

func (b *treeBuilder) skipPath(rel, name string, isDir bool) bool {
	if name == ".git" {
		return true
	}
	for _, s := range b.skip {
		if isDir && rel == s {
			return true
		}
	}
	return false
}

func (b *treeBuilder) writeBlob(data []byte) (plumbing.Hash, error) {
	obj := b.repo.Storer.NewEncodedObject()
	obj.SetType(plumbing.BlobObject)
	w, err := obj.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if _, err := w.Write(data); err != nil {
		w.Close()
		return plumbing.ZeroHash, err
	}
	if err := w.Close(); err != nil {
		return plumbing.ZeroHash, err
	}
	return b.repo.Storer.SetEncodedObject(obj)
}

func (b *treeBuilder) writeTree(entries []object.TreeEntry) (plumbing.Hash, error) {
	tree := &object.Tree{Entries: entries}
	obj := b.repo.Storer.NewEncodedObject()
	if err := tree.Encode(obj); err != nil {
		return plumbing.ZeroHash, err
	}
	return b.repo.Storer.SetEncodedObject(obj)
}

// commitTree stores a commit for a tree and returns its hash.
func commitTree(repo *git.Repository, tree plumbing.Hash, msg string) (plumbing.Hash, error) {
	sig := object.Signature{Name: "wonderful", Email: "wf@localhost", When: time.Now().UTC()}
	c := &object.Commit{Author: sig, Committer: sig, Message: msg, TreeHash: tree}
	obj := repo.Storer.NewEncodedObject()
	if err := c.Encode(obj); err != nil {
		return plumbing.ZeroHash, err
	}
	return repo.Storer.SetEncodedObject(obj)
}

// checkoutTree writes the tree into root and deletes files that are not part of
// it, keeping the skip list untouched.
func checkoutTree(repo *git.Repository, treeHash plumbing.Hash, root string, skip []string) error {
	tree, err := object.GetTree(repo.Storer, treeHash)
	if err != nil {
		return err
	}
	want := map[string]bool{}
	if err := writeTree(repo, tree, root, "", want); err != nil {
		return err
	}
	return removeExtras(root, "", want, skip)
}

func writeTree(repo *git.Repository, tree *object.Tree, root, rel string, want map[string]bool) error {
	for _, e := range tree.Entries {
		childRel := e.Name
		if rel != "" {
			childRel = rel + "/" + e.Name
		}
		path := filepath.Join(root, filepath.FromSlash(childRel))
		if e.Mode == filemode.Dir {
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
			sub, err := object.GetTree(repo.Storer, e.Hash)
			if err != nil {
				return err
			}
			if err := writeTree(repo, sub, root, childRel, want); err != nil {
				return err
			}
			continue
		}
		blob, err := object.GetBlob(repo.Storer, e.Hash)
		if err != nil {
			return err
		}
		r, err := blob.Reader()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
		want[childRel] = true
	}
	return nil
}

func removeExtras(root, rel string, want map[string]bool, skip []string) error {
	dir := root
	if rel != "" {
		dir = filepath.Join(root, filepath.FromSlash(rel))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		name := e.Name()
		childRel := name
		if rel != "" {
			childRel = rel + "/" + name
		}
		if name == ".git" || contains(skip, childRel) {
			continue
		}
		path := filepath.Join(dir, name)
		if e.IsDir() {
			if err := removeExtras(root, childRel, want, skip); err != nil {
				return err
			}
			if empty, _ := isEmptyDir(path); empty && !want[childRel] {
				_ = os.Remove(path)
			}
			continue
		}
		if !want[childRel] {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

func isEmptyDir(path string) (bool, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return false, err
	}
	return len(entries) == 0, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
