package hooks

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/blackmammoth/branchmem/internal/git"
	"github.com/blackmammoth/branchmem/internal/notes"
	"github.com/blackmammoth/branchmem/internal/store"
)

// Handle runs one hook. A hook must never break someone's commit, so
// errors only go to .git/branchmem/hook-errors.log.
func Handle(name string, args []string, stdin io.Reader) {
	r, err := store.Open()
	if err != nil {
		return
	}
	defer func() {
		if p := recover(); p != nil {
			logErr(r, name, fmt.Errorf("panic: %v", p))
		}
	}()
	var herr error
	switch name {
	case "post-commit":
		herr = postCommit(r)
	case "post-merge":
		herr = postMerge(r)
	case "post-rewrite":
		herr = postRewrite(r, first(args), stdin)
	case "reference-transaction":
		if first(args) == "committed" {
			herr = refTransaction(r, stdin)
		}
	case "pre-push":
		herr = r.PushNotes(first(args))
	}
	if herr != nil {
		logErr(r, name, herr)
	}
}

func first(a []string) string {
	if len(a) > 0 {
		return a[0]
	}
	return ""
}

func logErr(r *store.Repo, hook string, err error) {
	os.MkdirAll(r.Base, 0o755)
	f, ferr := os.OpenFile(filepath.Join(r.Base, "hook-errors.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if ferr != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s: %v\n", time.Now().Format(time.RFC3339), hook, err)
}

// attachedBranch is "" on a detached HEAD. That covers commits made during
// a rebase, post-rewrite deals with those.
func attachedBranch() string {
	b, err := git.Run("symbolic-ref", "-q", "HEAD")
	if err != nil || !strings.HasPrefix(b, "refs/heads/") {
		return ""
	}
	b = strings.TrimPrefix(b, "refs/heads/")
	if b == store.NotesBranch {
		return ""
	}
	return b
}

type commitInfo struct{ full, short, subject string }

func commitsInfo(revs ...string) (map[string]commitInfo, error) {
	args := append([]string{"log", "--no-walk=unsorted", "--format=%H%x00%h%x00%s"}, revs...)
	out, err := git.Run(args...)
	if err != nil {
		return nil, err
	}
	m := map[string]commitInfo{}
	for _, l := range git.Lines(out) {
		f := strings.SplitN(l, "\x00", 3)
		if len(f) == 3 {
			m[f[0]] = commitInfo{f[0], f[1], f[2]}
		}
	}
	return m, nil
}

func headInfo() (commitInfo, error) {
	out, err := git.Run("log", "-1", "--format=%H%x00%h%x00%s", "HEAD")
	if err != nil {
		return commitInfo{}, err
	}
	f := strings.SplitN(out, "\x00", 3)
	if len(f) != 3 {
		return commitInfo{}, fmt.Errorf("unexpected log output %q", out)
	}
	return commitInfo{f[0], f[1], f[2]}, nil
}

func logCommit(r *store.Repo, branch string, c commitInfo) error {
	r.FollowRename(branch)
	r.Start(branch)
	d, err := r.Read(branch)
	if err != nil {
		return err
	}
	for _, e := range d.Entries() {
		if e.Kind == notes.Commit && strings.HasPrefix(c.full, e.Hash) {
			return nil // already logged
		}
	}
	e := store.NewEntry(notes.Commit, c.subject)
	e.Hash = c.short
	if err := r.Append(branch, e); err != nil {
		return err
	}
	r.Keep(c.full)
	return r.Commit("commit " + c.short + " on " + branch)
}

func postCommit(r *store.Repo) error {
	branch := attachedBranch()
	if branch == "" {
		return nil
	}
	c, err := headInfo()
	if err != nil {
		return err
	}
	return logCommit(r, branch, c)
}

// postMerge logs real merge commits. A fast-forward only brings in other people's commits.
func postMerge(r *store.Repo) error {
	branch := attachedBranch()
	if branch == "" {
		return nil
	}
	parents, err := git.Run("rev-list", "--parents", "-n", "1", "HEAD")
	if err != nil || len(strings.Fields(parents)) < 3 {
		return err
	}
	if msg, _ := git.Run("reflog", "-1", "--format=%gs", "HEAD"); strings.Contains(msg, "Fast-forward") {
		return nil
	}
	c, err := headInfo()
	if err != nil {
		return err
	}
	return logCommit(r, branch, c)
}

// postRewrite fixes the hashes in the notes after an amend or rebase.
func postRewrite(r *store.Repo, kind string, stdin io.Reader) error {
	if kind == "amend" && r.RebasingBranch() != "" {
		return nil // a squash inside a rebase fires this too, the final "rebase" event has it all
	}
	branch := attachedBranch()
	if branch == "" {
		branch = r.RebasingBranch()
	}
	if branch == "" {
		return nil
	}
	mapping := map[string]string{} // old -> new
	var news []string
	sc := bufio.NewScanner(stdin)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 {
			mapping[f[0]] = f[1]
			news = append(news, f[1])
		}
	}
	if len(mapping) == 0 || !r.Exists(branch) {
		return nil
	}
	info, err := commitsInfo(news...)
	if err != nil {
		return err
	}
	changed := false
	err = r.Update(branch, func(d *notes.Doc) bool {
		targets := map[string]bool{}
		for _, e := range d.Entries() {
			if e.Kind != notes.Commit {
				continue
			}
			for old, nw := range mapping {
				if strings.HasPrefix(old, e.Hash) {
					if ci, ok := info[nw]; ok {
						e.Hash, e.Text = ci.short, ci.subject
						e.Changed()
						targets[ci.full] = true
						changed = true
					}
					break
				}
			}
		}
		// after a squash or an amend two entries can point at the same commit,
		// keep the first
		seen := map[string]bool{}
		for _, e := range d.Entries() {
			if e.Kind != notes.Commit {
				continue
			}
			for full := range targets {
				if strings.HasPrefix(full, e.Hash) {
					if seen[full] {
						d.Remove(e)
						changed = true
					}
					seen[full] = true
				}
			}
		}
		return changed
	})
	if err != nil || !changed {
		return err
	}
	for _, nw := range news {
		r.Keep(nw)
	}
	return r.Commit("rewrite commits on " + branch)
}

// refTransaction is how we notice "git stash": refs/stash moves to a new
// commit. git doesn't report pop or drop this way, so those aren't logged.
func refTransaction(r *store.Repo, stdin io.Reader) error {
	sc := bufio.NewScanner(stdin)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 3 || f[2] != "refs/stash" || git.IsZero(f[1]) {
			continue
		}
		if err := logStash(r, f[1]); err != nil {
			return err
		}
	}
	return nil
}

func logStash(r *store.Repo, hash string) error {
	branch, err := r.Current()
	if err != nil {
		return nil
	}
	out, err := git.Run("log", "-1", "--format=%h%x00%ct%x00%s", hash)
	if err != nil {
		return err
	}
	f := strings.SplitN(out, "\x00", 3)
	if len(f) != 3 {
		return nil
	}
	short, subject := f[0], f[2]
	var ct int64
	fmt.Sscan(f[1], &ct)
	if time.Since(time.Unix(ct, 0)) > 5*time.Minute {
		return nil // an old stash coming back up, not a new one
	}
	r.FollowRename(branch)
	r.Start(branch)
	d, err := r.Read(branch)
	if err != nil {
		return err
	}
	for _, e := range d.Entries() {
		if e.Kind == notes.Stash && strings.HasPrefix(hash, e.Hash) {
			return nil
		}
	}
	e := store.NewEntry(notes.Stash, stashMessage(hash, subject))
	e.Hash = short
	if err := r.Append(branch, e); err != nil {
		return err
	}
	r.Keep(hash)
	return r.Commit("stash " + short + " on " + branch)
}

// stashMessage uses the -m message if there was one. The default "WIP on
// branch: hash subject" says nothing, so count the files instead.
func stashMessage(hash, subject string) string {
	if strings.HasPrefix(subject, "On ") {
		if _, msg, ok := strings.Cut(subject, ": "); ok && strings.TrimSpace(msg) != "" {
			return msg
		}
	}
	out, _ := git.Run("diff", "--name-only", hash+"^1", hash)
	n := len(git.Lines(out))
	if n == 1 {
		return "stashed 1 file"
	}
	return fmt.Sprintf("stashed %d files", n)
}
