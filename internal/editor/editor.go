// Package editor runs the user's git editor.
package editor

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/blackmammoth/branchmem/internal/git"
)

// Command opens file in whatever git would use (core.editor, GIT_EDITOR,
// VISUAL, EDITOR).
func Command(file string) *exec.Cmd {
	ed, err := git.Run("var", "GIT_EDITOR")
	if err != nil || strings.TrimSpace(ed) == "" {
		ed = "vi"
	}
	if sh := shell(); sh != "" {
		// git runs the editor through sh so that "code --wait" and friends work
		return exec.Command(sh, "-c", ed+` "$@"`, ed, file)
	}
	args := splitWords(ed)
	return exec.Command(args[0], append(args[1:], file)...)
}

// on windows, use the sh that ships with git
func shell() string {
	if runtime.GOOS != "windows" {
		return "/bin/sh"
	}
	if p, err := exec.LookPath("sh"); err == nil {
		return p
	}
	execPath, err := git.Run("--exec-path")
	if err != nil {
		return ""
	}
	// <git>/mingw64/libexec/git-core -> <git>/usr/bin/sh.exe or <git>/bin/sh.exe
	root := filepath.Clean(filepath.Join(filepath.FromSlash(execPath), "..", "..", ".."))
	for _, c := range []string{filepath.Join(root, "usr", "bin", "sh.exe"), filepath.Join(root, "bin", "sh.exe")} {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// splitWords is for when there's no sh at all. Handles quotes, nothing fancy.
func splitWords(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	has := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, has = r, true
		case r == ' ' || r == '\t':
			if cur.Len() > 0 || has {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 || has {
		out = append(out, cur.String())
	}
	if len(out) == 0 {
		return []string{"notepad"}
	}
	return out
}
