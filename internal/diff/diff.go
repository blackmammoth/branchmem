// Package diff opens a commit or stash diff in VS Code.
package diff

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/blackmammoth/branchmem/internal/git"
	"github.com/blackmammoth/branchmem/internal/store"
)

// MaxTabs: with more files than this, open one patch instead of a tab per file.
const MaxTabs = 10

// Editor is VS Code or one of its forks.
type Editor struct {
	Path    string
	Name    string
	ExtDirs []string // extension dirs, relative to home
}

// FindEditor looks for code, cursor etc. on PATH. Inside Cursor's terminal
// it tries cursor first.
func FindEditor() *Editor {
	cands := []Editor{
		{Path: "code", Name: "VS Code", ExtDirs: []string{".vscode/extensions", ".vscode-server/extensions"}},
		{Path: "code-insiders", Name: "VS Code", ExtDirs: []string{".vscode-insiders/extensions", ".vscode-server-insiders/extensions"}},
		{Path: "cursor", Name: "Cursor", ExtDirs: []string{".cursor/extensions", ".cursor-server/extensions"}},
		{Path: "windsurf", Name: "Windsurf", ExtDirs: []string{".windsurf/extensions", ".windsurf-server/extensions"}},
		{Path: "codium", Name: "VSCodium", ExtDirs: []string{".vscode-oss/extensions", ".vscodium-server/extensions"}},
	}
	if os.Getenv("CURSOR_TRACE_ID") != "" {
		cands[0], cands[2] = cands[2], cands[0]
	}
	for _, c := range cands {
		if p, err := exec.LookPath(c.Path); err == nil {
			c.Path = p
			return &c
		}
	}
	return nil
}

type Target struct {
	Full, Short string
	Base        string // first parent, or the empty tree for a root commit
}

// Resolve looks up a short hash. ok is false if the commit is gone.
func Resolve(hash string) (Target, bool) {
	full, err := git.Run("rev-parse", "-q", "--verify", hash+"^{commit}")
	if err != nil || full == "" {
		return Target{}, false
	}
	short, _ := git.Run("rev-parse", "--short", full)
	base, err := git.Run("rev-parse", "-q", "--verify", full+"^1")
	if err != nil || base == "" {
		base = emptyTree()
	}
	return Target{Full: full, Short: short, Base: base}, true
}

func emptyTree() string {
	if algo, _ := git.Run("rev-parse", "--show-object-format"); algo == "sha256" {
		return "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
	}
	return "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
}

type change struct{ status, before, after string }

func changes(t Target) ([]change, error) {
	out, err := git.ExecRaw(git.Opts{}, "diff", "--name-status", "-z", "-M", "--no-ext-diff", t.Base, t.Full)
	if err != nil {
		return nil, err
	}
	f := strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
	var cs []change
	for i := 0; i < len(f); {
		st := f[i]
		if st == "" {
			i++
			continue
		}
		switch st[0] {
		case 'R', 'C':
			if i+2 >= len(f) {
				return cs, nil
			}
			cs = append(cs, change{st[:1], f[i+1], f[i+2]})
			i += 3
		default:
			if i+1 >= len(f) {
				return cs, nil
			}
			cs = append(cs, change{st[:1], f[i+1], f[i+1]})
			i += 2
		}
	}
	return cs, nil
}

// Open shows the diff in the current editor window. If the extension is
// installed it shows everything in one multi-file diff, otherwise it's one
// tab per file.
func Open(r *store.Repo, ed *Editor, t Target) (string, error) {
	cleanCache(r)
	cs, err := changes(t)
	if err != nil {
		return "", err
	}
	if len(cs) == 0 {
		return t.Short + " has no file changes.", nil
	}
	if ed.HasExtension() && askExtension(r, t) {
		files := "file"
		if len(cs) > 1 {
			files = "files"
		}
		return fmt.Sprintf("Opened %s (%d %s) in %s", t.Short, len(cs), files, ed.Name), nil
	}
	dir := filepath.Join(r.Base, "cache", t.Short)
	if len(cs) > MaxTabs {
		patch := filepath.Join(dir, t.Short+".diff")
		if _, err := os.Stat(patch); err != nil {
			data, err := git.ExecRaw(git.Opts{}, "diff", "--no-color", "--no-ext-diff", "-M", t.Base, t.Full)
			if err != nil {
				return "", err
			}
			if err := writeReadOnly(patch, data); err != nil {
				return "", err
			}
		}
		if err := run(ed.Path, "-r", patch); err != nil {
			return "", err
		}
		return fmt.Sprintf("Opened %s (%d files) in %s", t.Short, len(cs), ed.Name), nil
	}
	type pair struct{ a, b string }
	var pairs []pair
	for _, c := range cs {
		a := filepath.Join(dir, "before", filepath.FromSlash(c.before))
		b := filepath.Join(dir, "after", filepath.FromSlash(c.after))
		if err := materialize(a, t.Base, c.before, c.status == "A"); err != nil {
			continue // a submodule, probably
		}
		if err := materialize(b, t.Full, c.after, c.status == "D"); err != nil {
			continue
		}
		pairs = append(pairs, pair{a, b})
	}
	if len(pairs) == 0 {
		return t.Short + " only changes submodules.", nil
	}
	// -r reuses the current window
	for _, p := range pairs {
		if err := run(ed.Path, "-r", "--diff", p.a, p.b); err != nil {
			return "", err
		}
	}
	files := "file"
	if len(pairs) > 1 {
		files = "files"
	}
	return fmt.Sprintf("Opened %s (%d %s) in %s", t.Short, len(pairs), files, ed.Name), nil
}

func materialize(dst, rev, path string, empty bool) error {
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	var data []byte
	if !empty {
		var err error
		data, err = git.ExecRaw(git.Opts{}, "cat-file", "blob", rev+":"+path)
		if err != nil {
			return err
		}
	}
	return writeReadOnly(dst, data)
}

func writeReadOnly(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	return os.Chmod(path, 0o444)
}

func run(bin string, args ...string) error {
	cmd := exec.Command(bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s: %s", filepath.Base(bin), msg)
	}
	return nil
}

// cleanCache removes cached diffs older than a week.
func cleanCache(r *store.Repo) {
	root := filepath.Join(r.Base, "cache")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		// Not the requests folder. The extension watches it, and a watcher
		// on a deleted folder never fires again, even if it's recreated.
		if e.Name() == "requests" {
			continue
		}
		fi, err := e.Info()
		if err != nil || time.Since(fi.ModTime()) < 7*24*time.Hour {
			continue
		}
		p := filepath.Join(root, e.Name())
		filepath.WalkDir(p, func(f string, d fs.DirEntry, err error) error {
			if err == nil {
				os.Chmod(f, 0o755) // windows can't delete read-only files
			}
			return nil
		})
		os.RemoveAll(p)
	}
}

// PagerCmd is the fallback when there's no editor, the diff goes to less.
// LESS=R because git's default (FRX) quits right away when the diff fits on
// one screen, and from inside the viewer that just looks like a flicker.
func PagerCmd(t Target) *exec.Cmd {
	cmd := exec.Command("git", "-p", "diff", "--stat", "--patch", "-M", t.Base, t.Full)
	cmd.Env = append(os.Environ(), "LESS=R")
	return cmd
}

// OpenFile opens an attachment. In the editor if we're in its terminal,
// otherwise with whatever the OS uses for that file type.
func OpenFile(path string, ed *Editor) (string, error) {
	inEditor := os.Getenv("TERM_PROGRAM") == "vscode"
	if ed != nil && inEditor {
		if err := run(ed.Path, "-r", path); err == nil {
			return "Opened " + filepath.Base(path) + " in " + ed.Name, nil
		}
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", path)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err == nil {
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err == nil {
				return "Opened " + filepath.Base(path), nil
			}
		case <-time.After(1500 * time.Millisecond):
			return "Opened " + filepath.Base(path), nil
		}
	}
	if ed != nil {
		if err := run(ed.Path, "-r", path); err == nil {
			return "Opened " + filepath.Base(path) + " in " + ed.Name, nil
		}
	}
	return "", fmt.Errorf("no app could open %s (%s)", filepath.Base(path), path)
}
