package store

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/blackmammoth/branchmem/internal/notes"
)

// NotesBranchPath is where a branch's notes are on the notes branch, escaped
// for a link. "feature/login" gives "notes/feature/login.md".
func NotesBranchPath(branch string) string {
	parts := strings.Split(filepath.ToSlash(EncodeBranch(branch)), "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return notesFolder + "/" + strings.Join(parts, "/") + ".md"
}

// branchIndex is the README.md on the notes branch. It's built from the
// notes and nothing else (no clock, nothing about the machine), so two
// clones with the same notes write the same file.
func (r *Repo) branchIndex() string {
	type row struct {
		name           string
		entries, todos int
		last           time.Time
	}
	names, files := NoteFiles(r.CommonDir)
	var rows []row
	for _, name := range names {
		data, err := os.ReadFile(files[name])
		if err != nil {
			continue
		}
		rw := row{name: name}
		for _, e := range notes.Parse(data).Entries() {
			rw.entries++
			if e.Kind == notes.Todo && !e.Done {
				rw.todos++
			}
			if e.Time.After(rw.last) {
				rw.last = e.Time
			}
		}
		rows = append(rows, rw)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].last.Equal(rows[j].last) {
			return rows[i].last.After(rows[j].last)
		}
		return rows[i].name < rows[j].name
	})

	var b strings.Builder
	b.WriteString("# Branch notes\n\n")
	b.WriteString("Notes for the branches of this repo, kept with [branchmem](https://github.com/blackmammoth/branchmem). " +
		"Each file has the notes, todos, commits and stashes of one branch, in the order they happened.\n\n")
	b.WriteString("| Branch | Entries | Open todos | Last entry |\n|---|---:|---:|---|\n")
	for _, rw := range rows {
		last := "-"
		if !rw.last.IsZero() {
			last = rw.last.Format("January 2, 2006")
		}
		fmt.Fprintf(&b, "| [%s](%s) | %d | %d | %s |\n", markdownText(rw.name), NotesBranchPath(rw.name), rw.entries, rw.todos, last)
	}
	b.WriteString("\nbranchmem updates this branch by itself, and it gets pushed along with `git push`. " +
		"You don't need to check it out or merge it anywhere. Read it here, or run `bm view`.\n\n")
	b.WriteString("If you want to add notes too, [install branchmem](https://github.com/blackmammoth/branchmem#install) " +
		"and run `bm track` in your clone.\n")
	return b.String()
}

// branch names can contain | and _ which would break the table
func markdownText(s string) string {
	var b strings.Builder
	for _, c := range s {
		if strings.ContainsRune("\\`*_{}[]<>()#+!|~", c) {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}
