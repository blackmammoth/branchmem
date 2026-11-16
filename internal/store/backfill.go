package store

import (
	"strconv"
	"strings"
	"time"

	"github.com/blackmammoth/branchmem/internal/git"
	"github.com/blackmammoth/branchmem/internal/notes"
)

// MaxBackfill is how many existing commits get imported at most.
const MaxBackfill = 50

// DefaultBranch is a guess. origin's HEAD if there is one, otherwise the
// first of main, master, trunk, develop that exists.
func DefaultBranch() string {
	if ref, err := git.Run("symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil && ref != "" {
		return strings.TrimPrefix(ref, "refs/remotes/")
	}
	for _, b := range []string{"main", "master", "trunk", "develop"} {
		if _, err := git.Run("rev-parse", "-q", "--verify", "refs/heads/"+b); err == nil {
			return b
		}
	}
	return ""
}

// existingCommits lists what's on the branch but not on the default branch,
// oldest first. The default branch itself gets nothing, importing the whole
// project history into its notes would just be noise.
func existingCommits(branch string) []*notes.Entry {
	def := DefaultBranch()
	if def == "" || def == branch || strings.HasSuffix(def, "/"+branch) {
		return nil
	}
	tip := "refs/heads/" + branch
	if _, err := git.Run("rev-parse", "-q", "--verify", tip); err != nil {
		return nil
	}
	out, err := git.Run("log", "--first-parent", "--no-merges", "-n", strconv.Itoa(MaxBackfill),
		"--format=%H%x00%h%x00%ct%x00%s", tip, "^"+def, "--")
	if err != nil {
		return nil
	}
	lines := git.Lines(out)
	var es []*notes.Entry
	dates := DatesOn()
	for i := len(lines) - 1; i >= 0; i-- {
		f := strings.SplitN(lines[i], "\x00", 4)
		if len(f) != 4 {
			continue
		}
		e := &notes.Entry{Kind: notes.Commit, Hash: f[1], Text: f[3]}
		if dates {
			if sec, err := strconv.ParseInt(f[2], 10, 64); err == nil {
				e.Time = time.Unix(sec, 0).Truncate(time.Minute)
			}
		}
		e.Target = f[0] // full hash for Keep, never written to the file
		es = append(es, e)
	}
	return es
}

// Start seeds a new branch's notes with the commits it already has, so the
// first "bm view" isn't empty. Returns true if it wrote anything.
func (r *Repo) Start(branch string) bool {
	if r.Exists(branch) {
		return false
	}
	es := existingCommits(branch)
	if len(es) == 0 {
		return false
	}
	err := r.withLock(func() error {
		if r.Exists(branch) {
			return nil
		}
		var b strings.Builder
		b.WriteString(notes.Header(branch) + "\n\n")
		for _, e := range es {
			for _, l := range notes.Format(e) {
				b.WriteString(l + "\n")
			}
		}
		return writeAtomic(r.File(branch), []byte(b.String()))
	})
	if err != nil || !r.Exists(branch) {
		return false
	}
	for _, e := range es {
		r.Keep(e.Target)
	}
	return true
}
