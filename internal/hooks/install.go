// Package hooks installs the git hooks and handles what they report.
package hooks

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/blackmammoth/branchmem/internal/git"
	"github.com/blackmammoth/branchmem/internal/store"
)

var Names = []string{"post-commit", "post-merge", "post-rewrite", "reference-transaction", "pre-push"}

const (
	begin = "# >>> branchmem >>>"
	end   = "# <<< branchmem <<<"
)

type Result struct {
	Installed bool     // we just installed them
	Manual    []string // hooks we couldn't edit, the user has to add the line
	ManualDir string
}

// Ensure installs the hooks if they aren't there yet. Runs on every command so it has to be cheap.
func Ensure(r *store.Repo) (Result, error) {
	dir, err := hooksDir()
	if err != nil {
		return Result{}, err
	}
	if installed(dir) {
		return Result{}, nil
	}
	return Install(r, dir)
}

func hooksDir() (string, error) {
	p, err := git.Run("rev-parse", "--git-path", "hooks")
	if err != nil {
		return "", err
	}
	a, err := filepath.Abs(filepath.FromSlash(p))
	if err != nil {
		return "", err
	}
	return a, nil
}

func installed(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "post-commit"))
	return err == nil && bytes.Contains(data, []byte(begin))
}

// Install adds our block to each hook, or updates it.
func Install(r *store.Repo, dir string) (Result, error) {
	res := Result{Installed: true}
	// The hooks dir is inside the working tree (husky, lefthook...). Those
	// files are committed, so leave them alone and tell the user what to add.
	if inWorkTree(dir, r) {
		if !r.Marker("hooks-manual") {
			res.Manual, res.ManualDir = Names, dir
			r.SetMarker("hooks-manual")
		}
		res.Installed = false
		return res, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, err
	}
	bin := binaryPath()
	for _, name := range Names {
		path := filepath.Join(dir, name)
		old, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, err
		}
		updated, ok := withBlock(string(old), block(name, bin))
		if !ok {
			res.Manual = append(res.Manual, name)
			res.ManualDir = dir
			continue
		}
		if err := os.WriteFile(path, []byte(updated), 0o755); err != nil {
			return res, err
		}
		os.Chmod(path, 0o755)
	}
	// the keep reflog must never expire
	git.Run("config", "--local", "gc."+store.KeepRef+".reflogExpire", "never")
	git.Run("config", "--local", "gc."+store.KeepRef+".reflogExpireUnreachable", "never")
	return res, nil
}

// Uninstall takes our block out of every hook, and deletes hooks that had
// nothing else in them. Also removes the repo config we added.
func Uninstall() error {
	dir, err := hooksDir()
	if err != nil {
		return err
	}
	for _, name := range Names {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Contains(data, []byte(begin)) {
			continue
		}
		s := removeBlock(string(data))
		if strings.TrimSpace(s) == "#!/bin/sh" {
			os.Remove(path)
		} else {
			os.WriteFile(path, []byte(s), 0o755)
		}
	}
	git.Run("config", "--local", "--unset-all", "gc."+store.KeepRef+".reflogExpire")
	git.Run("config", "--local", "--unset-all", "gc."+store.KeepRef+".reflogExpireUnreachable")
	git.Run("config", "--local", "--remove-section", "gc."+store.KeepRef)
	git.Run("config", "--local", "--remove-section", "branchmem")
	return nil
}

func inWorkTree(dir string, r *store.Repo) bool {
	top, err := git.Run("rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return false
	}
	top, _ = filepath.Abs(filepath.FromSlash(top))
	rel, err := filepath.Rel(top, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	// under the top level but not under .git
	relGit, err := filepath.Rel(r.CommonDir, dir)
	return err != nil || relGit == ".." || strings.HasPrefix(relGit, ".."+string(filepath.Separator))
}

// binaryPath is what the hooks call. It has to be absolute because GUI git
// clients run hooks with their own PATH. Use the running binary and not
// whatever "branchmem" resolves to, that can be the npm shim and then every
// commit waits for node to start.
func binaryPath() string {
	if p, err := os.Executable(); err == nil {
		// Keep the path as invoked (homebrew's symlink survives upgrades). Only
		// resolve it to spot "go run" builds, those live in a go-build temp dir
		// and are gone a second later.
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			real = p
		}
		if !strings.Contains(filepath.ToSlash(real), "/go-build") {
			return filepath.ToSlash(p)
		}
	}
	if p, err := exec.LookPath("branchmem"); err == nil {
		if a, err := filepath.Abs(p); err == nil {
			return filepath.ToSlash(a)
		}
	}
	return "branchmem"
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// block is the shell snippet for one hook. For hooks that get stdin, read
// it, pass it to branchmem, then put it back for the rest of the script.
func block(name, bin string) string {
	var b strings.Builder
	b.WriteString(begin + "\n")
	b.WriteString("__bm=" + shellQuote(bin) + "; [ -x \"$__bm\" ] || __bm=branchmem\n")
	switch name {
	case "post-commit", "post-merge":
		fmt.Fprintf(&b, "\"$__bm\" hook %s \"$@\" </dev/null >/dev/null 2>&1 || true\n", name)
	case "post-rewrite":
		b.WriteString("__bm_in=$(cat)\n")
		fmt.Fprintf(&b, "printf '%%s\\n' \"$__bm_in\" | \"$__bm\" hook %s \"$@\" >/dev/null 2>&1 || true\n", name)
		b.WriteString(restoreStdin)
	case "reference-transaction":
		b.WriteString("__bm_in=$(cat)\n")
		b.WriteString("if [ \"$1\" = committed ]; then case \"$__bm_in\" in *refs/stash*)\n")
		fmt.Fprintf(&b, "  printf '%%s\\n' \"$__bm_in\" | \"$__bm\" hook %s \"$@\" >/dev/null 2>&1 || true;;\n", name)
		b.WriteString("esac; fi\n")
		b.WriteString(restoreStdin)
	case "pre-push":
		b.WriteString("__bm_in=$(cat)\n")
		fmt.Fprintf(&b, "[ -n \"$BRANCHMEM_PUSHING\" ] || \"$__bm\" hook %s \"$@\" </dev/null >/dev/null 2>&1 || true\n", name)
		b.WriteString(restoreStdin)
	}
	b.WriteString(end + "\n")
	return b.String()
}

const restoreStdin = `if [ -n "$__bm_in" ]; then exec 0<<__BM_EOF__
$__bm_in
__BM_EOF__
else exec 0</dev/null; fi
`

// withBlock adds or replaces our block in a hook script. ok is false for
// hooks that aren't shell scripts, we don't edit those.
func withBlock(script, blk string) (string, bool) {
	script = strings.ReplaceAll(script, "\r\n", "\n")
	if strings.Contains(script, begin) {
		return removeBlockKeepPos(script, blk), true
	}
	if strings.TrimSpace(script) == "" {
		return "#!/bin/sh\n" + blk, true
	}
	first, rest, _ := strings.Cut(script, "\n")
	if !strings.HasPrefix(first, "#!") {
		return "", false
	}
	if !isShell(first) {
		return "", false
	}
	return first + "\n" + blk + rest, true
}

func isShell(shebang string) bool {
	f := strings.Fields(strings.TrimPrefix(shebang, "#!"))
	if len(f) == 0 {
		return false
	}
	prog := filepath.Base(f[0])
	if prog == "env" && len(f) > 1 {
		prog = filepath.Base(f[len(f)-1])
	}
	switch prog {
	case "sh", "bash", "dash", "zsh", "ksh", "ash":
		return true
	}
	return false
}

func removeBlockKeepPos(script, blk string) string {
	i := strings.Index(script, begin)
	j := strings.Index(script, end)
	if i < 0 || j < i {
		return script
	}
	return script[:i] + blk + strings.TrimPrefix(script[j+len(end):], "\n")
}

func removeBlock(script string) string { return removeBlockKeepPos(script, "") }
