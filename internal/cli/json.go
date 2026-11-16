package cli

import (
	"encoding/json"
	"io"
	"path/filepath"
	"time"

	"github.com/blackmammoth/branchmem/internal/notes"
	"github.com/blackmammoth/branchmem/internal/store"
)

// Output of "bm view --json". The vscode extension reads this, so don't rename fields.

type jsonEntry struct {
	Kind string     `json:"kind"` // note, todo, commit, stash, image, file
	Text string     `json:"text"`
	Time *time.Time `json:"time,omitempty"`
	AI   bool       `json:"ai,omitempty"`
	Done bool       `json:"done,omitempty"` // todos
	Hash string     `json:"hash,omitempty"` // commits and stashes
	Path string     `json:"path,omitempty"` // attachments, absolute path
	Line int        `json:"line"`           // 0-based line in the notes file
}

type jsonBranch struct {
	Name      string     `json:"name"`
	File      string     `json:"file"`
	Current   bool       `json:"current,omitempty"`
	Deleted   bool       `json:"deleted,omitempty"`
	Entries   int        `json:"entries"`
	OpenTodos int        `json:"openTodos"`
	Updated   *time.Time `json:"updated,omitempty"`
}

var kindNames = map[notes.Kind]string{
	notes.Note: "note", notes.Todo: "todo", notes.Commit: "commit",
	notes.Stash: "stash", notes.Image: "image", notes.File: "file",
}

func writeJSON(out io.Writer, v any) error {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func branchJSON(out io.Writer, r *store.Repo, branch string, d *notes.Doc) error {
	file := r.File(branch)
	es := []jsonEntry{}
	for _, e := range d.Entries() {
		j := jsonEntry{Kind: kindNames[e.Kind], Text: e.Text, AI: e.AI, Done: e.Done, Hash: e.Hash, Line: e.Line}
		if e.HasTime() {
			t := e.Time
			j.Time = &t
		}
		if e.Kind == notes.Image || e.Kind == notes.File {
			j.Path = filepath.Join(filepath.Dir(file), filepath.FromSlash(e.FilePath()))
		}
		es = append(es, j)
	}
	return writeJSON(out, map[string]any{"branch": branch, "file": file, "entries": es})
}

func branchesJSON(out io.Writer, r *store.Repo, items []store.BranchInfo) error {
	bs := []jsonBranch{}
	for _, it := range items {
		j := jsonBranch{Name: it.Name, File: r.File(it.Name), Current: it.Current, Deleted: it.Deleted, Entries: it.Entries, OpenTodos: it.OpenTodos}
		if !it.Updated.IsZero() {
			t := it.Updated
			j.Updated = &t
		}
		bs = append(bs, j)
	}
	return writeJSON(out, map[string]any{"repo": r.CommonDir, "branches": bs})
}
