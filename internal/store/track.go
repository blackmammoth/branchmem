package store

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/blackmammoth/branchmem/internal/git"
)

// Tracking keeps a copy of the notes dir on the "branchmem" branch. The
// commits are made with plumbing and a separate index file, so the user's
// checkout and index are never touched. What's on the branch:
//
//	README.md   list of the branches that have notes (index.go)
//	notes/      same files as .git/branchmem/notes
//	.gitignore  see branchIgnore
//
// The first layout had the notes at the top level. branchNotes still reads
// that, and the next commit moves them into notes/.

const (
	notesRef    = "refs/heads/" + NotesBranch
	notesFolder = "notes"
	indexFile   = "README.md"
	ignoreFile  = ".gitignore"
)

// If someone checks the notes branch out, the untracked and ignored files
// from their code branch are still on disk but that branch's .gitignore is
// gone. Without this they all show up as new files, and one "discard all"
// deletes them. Learned that the hard way.
const branchIgnore = `# Only branchmem notes belong on this branch. Everything else is ignored, so
# files left over from a code branch don't show up as changes here.
/*
!/.gitignore
!/README.md
!/notes/
`

// Don't move the notes branch while it's checked out somewhere, git would
// show that checkout as modified. Notes still get written to disk and are
// committed later.
func notesBranchCheckedOut() bool { return NotesBranchCheckout() != "" }

// NotesBranchCheckout is the worktree that has the notes branch checked
// out, or "".
func NotesBranchCheckout() string {
	out, err := git.Run("for-each-ref", "--format=%(worktreepath)", notesRef)
	if err != nil {
		return ""
	}
	return filepath.FromSlash(strings.TrimSpace(out))
}

func (r *Repo) Tracked() bool { return git.Bool("branchmem.track", false) }

func (r *Repo) SetTracked(on bool) error {
	_, err := git.Run("config", "--local", "--type=bool", "branchmem.track", fmt.Sprint(on))
	return err
}

func (r *Repo) plumbing(env ...string) git.Opts {
	e := append([]string{"GIT_INDEX_FILE=" + filepath.Join(r.Base, "index")}, env...)
	return git.Opts{Env: append(e, identityEnv()...)}
}

// commit-tree fails without user.name and user.email, so make one up if needed
func identityEnv() []string {
	if _, err := git.Run("var", "GIT_COMMITTER_IDENT"); err == nil {
		return nil
	}
	return []string{
		"GIT_AUTHOR_NAME=branchmem", "GIT_AUTHOR_EMAIL=branchmem@localhost",
		"GIT_COMMITTER_NAME=branchmem", "GIT_COMMITTER_EMAIL=branchmem@localhost",
	}
}

// Commit snapshots the notes dir onto the notes branch. Does nothing when tracking is off.
func (r *Repo) Commit(msg string) error {
	if !r.Tracked() {
		return nil
	}
	return r.withLock(func() error { return r.commit(msg) })
}

func (r *Repo) commit(msg string, extraParents ...string) error {
	if notesBranchCheckedOut() {
		return nil
	}
	if err := os.MkdirAll(r.NotesDir, 0o755); err != nil {
		return err
	}
	o := r.plumbing()
	notesTree, err := r.stageNotes()
	if err != nil {
		return err
	}
	parent, _ := git.Run("rev-parse", "-q", "--verify", notesRef+"^{commit}")
	hasNotes := r.notesFilesExist()
	if parent == "" && len(extraParents) == 0 && !hasNotes {
		return nil // nothing to track yet
	}
	tree, err := r.branchTree(notesTree, hasNotes)
	if err != nil {
		return err
	}
	if parent != "" && len(extraParents) == 0 {
		if pt, _ := git.Run("rev-parse", parent+"^{tree}"); pt == tree {
			return nil // nothing changed
		}
	}
	args := []string{"commit-tree", tree, "-m", msg}
	for _, p := range append([]string{parent}, extraParents...) {
		if p != "" {
			args = append(args, "-p", p)
		}
	}
	c, err := git.Exec(o, args...)
	if err != nil {
		return err
	}
	upd := []string{"update-ref", "-m", "branchmem: " + msg, notesRef, c}
	if parent != "" {
		upd = append(upd, parent)
	}
	_, err = git.Run(upd...)
	return err
}

// branchTree wraps the notes tree with the README and .gitignore.
func (r *Repo) branchTree(notesTree string, hasNotes bool) (string, error) {
	blob, err := git.Exec(git.Opts{Stdin: r.branchIndex()}, "hash-object", "-w", "--stdin")
	if err != nil {
		return "", err
	}
	ignore, err := git.Exec(git.Opts{Stdin: branchIgnore}, "hash-object", "-w", "--stdin")
	if err != nil {
		return "", err
	}
	entries := "100644 blob " + blob + "\t" + indexFile + "\n" + "100644 blob " + ignore + "\t" + ignoreFile + "\n"
	if hasNotes {
		entries += "040000 tree " + notesTree + "\t" + notesFolder + "\n"
	}
	return git.Exec(git.Opts{Stdin: entries}, "mktree")
}

// branchNotes returns path -> blob for the notes in a commit, and the tree
// they're in. Works for both layouts.
func branchNotes(commit string) (files map[string]string, tree string) {
	all := treeFiles(commit)
	if commit == "" {
		return all, ""
	}
	nested := true
	for p := range all {
		if p != indexFile && p != ignoreFile && !strings.HasPrefix(p, notesFolder+"/") {
			nested = false // old layout
			break
		}
	}
	if !nested {
		return all, treeOf(commit)
	}
	files = map[string]string{}
	for p, h := range all {
		if rel, ok := strings.CutPrefix(p, notesFolder+"/"); ok {
			files[rel] = h
		}
	}
	tree, _ = git.Run("rev-parse", commit+":"+notesFolder)
	return files, tree
}

// RemoteNotes lists refs like refs/remotes/origin/branchmem.
func (r *Repo) RemoteNotes() []string {
	out, _ := git.Run("for-each-ref", "--format=%(refname)", "refs/remotes/")
	var refs []string
	for _, l := range git.Lines(out) {
		if strings.HasSuffix(l, "/"+NotesBranch) {
			refs = append(refs, l)
		}
	}
	return refs
}

// Sync merges notes that came in with a fetch into the local ones.
func (r *Repo) Sync() error {
	if !r.Tracked() {
		return nil
	}
	for _, remote := range r.RemoteNotes() {
		if err := r.mergeRemote(remote); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repo) mergeRemote(remote string) error {
	if notesBranchCheckedOut() {
		return nil
	}
	theirs, err := git.Run("rev-parse", "-q", "--verify", remote+"^{commit}")
	if err != nil || theirs == "" {
		return nil
	}
	// Usually there's nothing new. Check that before taking the lock, this
	// runs for every bm command, and the vscode sidebar runs bm a lot.
	if ours, _ := git.Run("rev-parse", "-q", "--verify", notesRef+"^{commit}"); ours == theirs || (ours != "" && isAncestor(theirs, ours)) {
		return nil
	}
	return r.withLock(func() error {
		// commit local edits first
		if err := r.commit("notes"); err != nil {
			return err
		}
		ours, _ := git.Run("rev-parse", "-q", "--verify", notesRef+"^{commit}")
		if ours == theirs {
			return nil
		}
		if ours != "" {
			if _, err := git.Run("merge-base", "--is-ancestor", theirs, ours); err == nil {
				return nil // already have everything
			}
		}
		base := ""
		if ours != "" {
			base, _ = git.Run("merge-base", ours, theirs)
		}
		oursFiles, _ := branchNotes(ours)
		theirFiles, theirTree := branchNotes(theirs)
		baseFiles, _ := branchNotes(base)
		for p, th := range theirFiles {
			oh, inOurs := oursFiles[p]
			switch {
			case !inOurs:
				if bh, inBase := baseFiles[p]; inBase && bh == th {
					continue // we deleted it
				}
				if err := r.writeBlob(p, th); err != nil {
					return err
				}
			case oh == th:
			case baseFiles[p] == oh:
				if err := r.writeBlob(p, th); err != nil { // only they changed it
					return err
				}
			case baseFiles[p] == th:
				// only we changed it
			case strings.HasSuffix(p, ".md"):
				merged, err := r.unionMerge(baseFiles[p], oh, th)
				if err != nil {
					return err
				}
				if err := writeAtomic(filepath.Join(r.NotesDir, filepath.FromSlash(p)), merged); err != nil {
					return err
				}
			default:
				// both sides changed the same attachment. Shouldn't happen since the names have timestamps, keep ours.
			}
		}
		if ours == "" || isAncestor(ours, theirs) {
			// fast-forward, so their deletions apply too
			for p := range oursFiles {
				if _, ok := theirFiles[p]; !ok {
					os.Remove(filepath.Join(r.NotesDir, filepath.FromSlash(p)))
				}
			}
			if r.treeOfWorkdir() == theirTree {
				_, err := git.Run("update-ref", "-m", "branchmem: fast-forward", notesRef, theirs)
				r.refreshIndex()
				return err
			}
		}
		return r.commit("merge notes from "+strings.TrimPrefix(remote, "refs/remotes/"), theirs)
	})
}

func isAncestor(a, b string) bool {
	_, err := git.Run("merge-base", "--is-ancestor", a, b)
	return err == nil
}

func treeOf(c string) string {
	t, _ := git.Run("rev-parse", c+"^{tree}")
	return t
}

func (r *Repo) treeOfWorkdir() string {
	t, _ := r.stageNotes()
	return t
}

// stageNotes loads the notes dir into bm's own index file and returns the
// tree. That index is only a cache. If a git process got killed while
// writing it, its index.lock stays behind and every later git command on it
// fails, so clear that out, and if git still complains, throw the index
// away and build it again. Callers hold the bm lock, so no other bm process
// is using it.
func (r *Repo) stageNotes() (string, error) {
	index := filepath.Join(r.Base, "index")
	clearStaleLock(index + ".lock")
	tree, err := r.addNotes()
	if err != nil && strings.Contains(err.Error(), "index.lock") {
		clearStaleLock(index + ".lock")
		os.Remove(index)
		tree, err = r.addNotes()
	}
	return tree, err
}

func (r *Repo) addNotes() (string, error) {
	o := r.plumbing()
	if _, err := git.Exec(o, "--git-dir="+r.CommonDir, "--work-tree="+r.NotesDir, "add", "--all", "--force", "."); err != nil {
		return "", err
	}
	return git.Exec(o, "--git-dir="+r.CommonDir, "write-tree")
}

// clearStaleLock removes a leftover index.lock. A git started by a bm
// process that was killed a moment ago can still be finishing, so a fresh
// lock gets a couple of seconds to go away by itself.
func clearStaleLock(lock string) {
	for i := 0; i < 100; i++ {
		fi, err := os.Stat(lock)
		if err != nil {
			return
		}
		if time.Since(fi.ModTime()) > 2*time.Second {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	os.Remove(lock)
}

func (r *Repo) refreshIndex() {
	r.stageNotes()
}

// treeFiles is path -> blob hash for everything in a commit.
func treeFiles(commit string) map[string]string {
	m := map[string]string{}
	if commit == "" {
		return m
	}
	out, err := git.ExecRaw(git.Opts{}, "ls-tree", "-r", "-z", commit)
	if err != nil {
		return m
	}
	for _, rec := range bytes.Split(out, []byte{0}) {
		// "<mode> <type> <hash>\t<path>"
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			continue
		}
		f := strings.Fields(string(rec[:tab]))
		if len(f) == 3 && f[1] == "blob" {
			m[string(rec[tab+1:])] = f[2]
		}
	}
	return m
}

func (r *Repo) writeBlob(p, hash string) error {
	data, err := git.ExecRaw(git.Opts{}, "cat-file", "blob", hash)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(r.NotesDir, filepath.FromSlash(p)), data)
}

// unionMerge keeps the lines from both sides. That's fine for notes since
// entries only ever get appended.
func (r *Repo) unionMerge(base, ours, theirs string) ([]byte, error) {
	dir, err := os.MkdirTemp(r.Base, "merge-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	files := []string{}
	for i, h := range []string{ours, base, theirs} {
		var data []byte
		if h != "" {
			if data, err = git.ExecRaw(git.Opts{}, "cat-file", "blob", h); err != nil {
				return nil, err
			}
		}
		f := filepath.Join(dir, fmt.Sprint(i))
		if err := os.WriteFile(f, data, 0o644); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	out, err := git.ExecRaw(git.Opts{}, "merge-file", "-p", "--union", files[0], files[1], files[2])
	var ge *git.Error
	if err != nil && !(errors.As(err, &ge) && ge.Code > 0) {
		return nil, err
	}
	return out, nil
}

func (r *Repo) HasNotesBranch() bool {
	_, err := git.Run("rev-parse", "-q", "--verify", notesRef)
	return err == nil
}

// PushNotes runs from the pre-push hook. If the remote has moved on it
// fetches, merges and tries once more.
func (r *Repo) PushNotes(remote string) error {
	if !r.Tracked() || !r.HasNotesBranch() {
		return nil
	}
	// pick up hand edits made since the last bm command
	if err := r.Commit("update notes"); err != nil {
		return err
	}
	o := git.Opts{Env: []string{"BRANCHMEM_PUSHING=1"}}
	// This runs before git pushes the user's own branch. On an empty remote
	// the notes branch would arrive first, and GitHub makes the first branch
	// it gets the default one. So wait, the notes go out with the next push.
	if _, err := git.Run("rev-parse", "-q", "--verify", "refs/remotes/"+remote+"/"+NotesBranch); err != nil {
		if heads, err := git.Exec(o, "ls-remote", "--heads", remote); err == nil && strings.TrimSpace(heads) == "" {
			return nil
		}
	}
	push := func() error {
		_, err := git.Exec(o, "push", "--no-verify", "--quiet", remote, notesRef+":"+notesRef)
		return err
	}
	if push() == nil {
		return nil
	}
	if _, err := git.Exec(o, "fetch", "--quiet", remote, notesRef); err != nil {
		return err
	}
	if err := r.Sync(); err != nil {
		return err
	}
	// pushed to a plain url, so there's no remote-tracking ref to merge
	if len(r.RemoteNotes()) == 0 {
		if err := r.mergeRemote("FETCH_HEAD"); err != nil {
			return err
		}
	}
	return push()
}

func (r *Repo) notesFilesExist() bool {
	found := false
	filepath.WalkDir(r.NotesDir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// Track turns tracking on and merges in whatever the remote already has.
func (r *Repo) Track() error {
	if err := r.SetTracked(true); err != nil {
		return err
	}
	if err := r.Sync(); err != nil {
		return err
	}
	return r.Commit("track notes")
}
