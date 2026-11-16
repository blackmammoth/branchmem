// Package store handles where the notes live on disk and writing them.
package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/blackmammoth/branchmem/internal/git"
	"github.com/blackmammoth/branchmem/internal/notes"
)

// NotesBranch holds the notes when tracking is on.
const NotesBranch = "branchmem"

// KeepRef's reflog stops git gc from pruning commits the notes point to.
const KeepRef = "refs/branchmem/keep"

var (
	ErrNotRepo       = errors.New("Not inside a git repository.")
	ErrDetached      = errors.New("You're not on a branch. Switch to one first: git switch <branch>")
	ErrOnNotesBranch = errors.New("You're on the branchmem notes branch. Switch back to your code first: git switch -")
)

type Repo struct {
	GitDir    string // this worktree's git dir
	CommonDir string // shared between worktrees, notes go here
	Base      string // CommonDir/branchmem
	NotesDir  string // Base/notes
}

// Open finds the repo for the current directory.
func Open() (*Repo, error) {
	out, err := git.Run("rev-parse", "--git-dir", "--git-common-dir")
	if err != nil {
		return nil, ErrNotRepo
	}
	l := git.Lines(out)
	if len(l) < 2 {
		return nil, ErrNotRepo
	}
	gd, cd := abs(l[0]), abs(l[1])
	base := filepath.Join(cd, "branchmem")
	return &Repo{GitDir: gd, CommonDir: cd, Base: base, NotesDir: filepath.Join(base, "notes")}, nil
}

func abs(p string) string {
	p = filepath.FromSlash(p)
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

// Current is the branch new entries go to. HEAD is detached during a rebase,
// so then it's the branch being rebased.
func (r *Repo) Current() (string, error) {
	if b, err := git.Run("symbolic-ref", "-q", "HEAD"); err == nil && strings.HasPrefix(b, "refs/heads/") {
		if b = strings.TrimPrefix(b, "refs/heads/"); b == NotesBranch {
			return "", ErrOnNotesBranch
		}
		return b, nil
	}
	if b := r.RebasingBranch(); b != "" {
		return b, nil
	}
	return "", ErrDetached
}

func (r *Repo) RebasingBranch() string {
	for _, d := range []string{"rebase-merge", "rebase-apply"} {
		data, err := os.ReadFile(filepath.Join(r.GitDir, d, "head-name"))
		if err == nil {
			ref := strings.TrimSpace(string(data))
			if strings.HasPrefix(ref, "refs/heads/") {
				return strings.TrimPrefix(ref, "refs/heads/")
			}
		}
	}
	return ""
}

func (r *Repo) File(branch string) string {
	return filepath.Join(r.NotesDir, EncodeBranch(branch)+".md")
}

// AssetsDir sits next to the notes file.
func (r *Repo) AssetsDir(branch string) string {
	return filepath.Join(r.NotesDir, EncodeBranch(branch)+".assets")
}

// AssetLink is what goes in the markdown link, relative to the notes file.
func (r *Repo) AssetLink(branch, name string) string {
	base := filepath.Base(EncodeBranch(branch)) + ".assets"
	return escapePath(base) + "/" + escapePath(name)
}

func escapePath(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`%()<>[]"#?\`, c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (r *Repo) Exists(branch string) bool {
	_, err := os.Stat(r.File(branch))
	return err == nil
}

// Read returns an empty doc if the branch has no notes yet.
func (r *Repo) Read(branch string) (*notes.Doc, error) {
	data, err := os.ReadFile(r.File(branch))
	if errors.Is(err, fs.ErrNotExist) {
		return notes.Parse(nil), nil
	}
	if err != nil {
		return nil, err
	}
	return notes.Parse(data), nil
}

func (r *Repo) Append(branch string, e *notes.Entry) error {
	return r.withLock(func() error {
		file := r.File(branch)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		existing, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		var buf strings.Builder
		if len(existing) == 0 {
			buf.WriteString(notes.Header(branch) + "\n\n")
		} else if existing[len(existing)-1] != '\n' {
			buf.WriteByte('\n')
		}
		for _, l := range notes.Format(e) {
			buf.WriteString(l + "\n")
		}
		f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		if _, err := f.WriteString(buf.String()); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	})
}

// Update rewrites a branch's notes. Return false from fn to leave the file alone.
func (r *Repo) Update(branch string, fn func(d *notes.Doc) bool) error {
	return r.withLock(func() error {
		d, err := r.Read(branch)
		if err != nil {
			return err
		}
		if !fn(d) {
			return nil
		}
		return writeAtomic(r.File(branch), d.Bytes())
	})
}

// temp file + rename. Windows refuses the rename while some editor has the
// file open, so retry for a second.
func writeAtomic(file string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	var err error
	for i := 0; i < 20; i++ {
		if err = os.Rename(tmp, file); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	os.Remove(tmp)
	return err
}

// withLock is a plain lock file. Hooks and the cli can write at the same time.
func (r *Repo) withLock(fn func() error) error {
	if err := os.MkdirAll(r.Base, 0o755); err != nil {
		return err
	}
	lock := filepath.Join(r.Base, "lock")
	deadline := time.Now().Add(5 * time.Second)
	for {
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			f.Close()
			break
		}
		if fi, serr := os.Stat(lock); serr == nil && time.Since(fi.ModTime()) > 10*time.Second {
			os.Remove(lock) // stale, something crashed
			continue
		}
		if time.Now().After(deadline) {
			return errors.New("notes are locked by another bm process (" + lock + ")")
		}
		time.Sleep(15 * time.Millisecond)
	}
	defer os.Remove(lock)
	return fn()
}

type BranchInfo struct {
	Name      string
	Entries   int
	OpenTodos int
	Updated   time.Time
	Current   bool
	Deleted   bool // branch is gone, notes are still here
}

// Branches lists every branch that has notes, plus the current one.
func (r *Repo) Branches() ([]BranchInfo, error) {
	cur, _ := r.Current()
	live := r.LocalBranches()
	var out []BranchInfo
	seen := map[string]bool{}
	err := filepath.WalkDir(r.NotesDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == r.NotesDir {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if strings.HasSuffix(d.Name(), ".assets") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, _ := filepath.Rel(r.NotesDir, p)
		name := DecodeBranch(strings.TrimSuffix(rel, ".md"))
		if name == NotesBranch {
			return nil
		}
		info := BranchInfo{Name: name, Current: name == cur, Deleted: !live[name]}
		if fi, err := d.Info(); err == nil {
			info.Updated = fi.ModTime()
		}
		if data, err := os.ReadFile(p); err == nil {
			for _, e := range notes.Parse(data).Entries() {
				info.Entries++
				if e.Kind == notes.Todo && !e.Done {
					info.OpenTodos++
				}
			}
		}
		seen[name] = true
		out = append(out, info)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if cur != "" && !seen[cur] {
		out = append(out, BranchInfo{Name: cur, Current: true})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Current != out[j].Current {
			return out[i].Current
		}
		if !out[i].Updated.Equal(out[j].Updated) {
			return out[i].Updated.After(out[j].Updated)
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (r *Repo) LocalBranches() map[string]bool {
	out, _ := git.Run("for-each-ref", "--format=%(refname)", "refs/heads/")
	m := map[string]bool{}
	for _, l := range git.Lines(out) {
		m[strings.TrimPrefix(l, "refs/heads/")] = true
	}
	return m
}

// Keep adds a commit to the keep reflog, see KeepRef.
func (r *Repo) Keep(hash string) {
	git.Run("update-ref", "--create-reflog", "-m", "branchmem: keep", KeepRef, hash)
}

// FollowRename moves the notes over after "git branch -m". There's no hook
// for renames, but git writes "Branch: renamed refs/heads/old to
// refs/heads/new" into the new branch's reflog, so look there.
func (r *Repo) FollowRename(branch string) {
	if r.Exists(branch) {
		return
	}
	out, err := git.Run("reflog", "show", "--format=%gs", "refs/heads/"+branch, "--")
	if err != nil {
		return
	}
	prefix, mid := "Branch: renamed refs/heads/", " to refs/heads/"+branch
	for _, l := range git.Lines(out) {
		if !strings.HasPrefix(l, prefix) || !strings.HasSuffix(l, mid) {
			continue
		}
		old := strings.TrimSuffix(strings.TrimPrefix(l, prefix), mid)
		if old == branch || !r.Exists(old) || r.LocalBranches()[old] {
			return
		}
		r.Rename(old, branch)
		return
	}
}

func (r *Repo) Rename(old, new string) error {
	return r.withLock(func() error {
		if err := os.MkdirAll(filepath.Dir(r.File(new)), 0o755); err != nil {
			return err
		}
		data, err := os.ReadFile(r.File(old))
		if err != nil {
			return err
		}
		d := notes.Parse(data)
		d.ReplaceRaw(notes.Header(old), notes.Header(new))
		oldPrefix := escapePath(path.Base(filepath.ToSlash(EncodeBranch(old)))+".assets") + "/"
		newPrefix := escapePath(path.Base(filepath.ToSlash(EncodeBranch(new)))+".assets") + "/"
		for _, e := range d.Entries() {
			if (e.Kind == notes.Image || e.Kind == notes.File) && strings.HasPrefix(e.Target, oldPrefix) {
				e.Target = newPrefix + strings.TrimPrefix(e.Target, oldPrefix)
				e.Changed()
			}
		}
		if _, err := os.Stat(r.AssetsDir(old)); err == nil {
			if err := os.Rename(r.AssetsDir(old), r.AssetsDir(new)); err != nil {
				return err
			}
		}
		if err := writeAtomic(r.File(new), d.Bytes()); err != nil {
			return err
		}
		os.Remove(r.File(old))
		removeEmptyParents(filepath.Dir(r.File(old)), r.NotesDir)
		return nil
	})
}

func removeEmptyParents(dir, stop string) {
	for dir != stop && strings.HasPrefix(dir, stop) {
		if os.Remove(dir) != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// Marker files remember things we only do once per repo.
func (r *Repo) Marker(name string) bool {
	_, err := os.Stat(filepath.Join(r.Base, name))
	return err == nil
}

func (r *Repo) SetMarker(name string) {
	os.MkdirAll(r.Base, 0o755)
	os.WriteFile(filepath.Join(r.Base, name), []byte(time.Now().Format(time.RFC3339)+"\n"), 0o644)
}

// ReadShared reads a branch's notes from disk, or from the notes branch if
// there's no local file (CI checkouts, mostly).
func (r *Repo) ReadShared(branch string) (*notes.Doc, bool) {
	if r.Exists(branch) {
		d, err := r.Read(branch)
		return d, err == nil
	}
	file := filepath.ToSlash(EncodeBranch(branch)) + ".md"
	paths := []string{notesFolder + "/" + file}
	if file != indexFile {
		paths = append(paths, file) // old layout
	}
	refs := append([]string{"refs/heads/" + NotesBranch}, r.RemoteNotes()...)
	for _, ref := range refs {
		for _, p := range paths {
			if data, err := git.ExecRaw(git.Opts{}, "show", ref+":"+p); err == nil {
				return notes.Parse(data), true
			}
		}
	}
	return nil, false
}
