package diff

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/blackmammoth/branchmem/internal/git"
	"github.com/blackmammoth/branchmem/internal/store"
)

// VS Code has no command line flag for its multi-file diff view, only
// extensions can open it. So bm writes a request file into
// .git/branchmem/cache/requests. The Branch Memory extension watches that
// folder in every window that has the repo open, and claims a request by
// renaming it. It also sets BRANCHMEM_WINDOW in its terminals, so a request
// can say which window bm was run from.

const ExtensionID = "blackmammoth.branchmem"

// ClaimTimeout is how long to wait for the extension before giving up and
// opening tabs ourselves.
var ClaimTimeout = 1500 * time.Millisecond

// HasExtension looks in the editor's extension dirs, including the server
// ones used over ssh.
func (e *Editor) HasExtension() bool {
	var dirs []string
	if v := os.Getenv("VSCODE_EXTENSIONS"); v != "" && filepath.Base(e.Path) == "code" {
		dirs = append(dirs, v)
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, d := range e.ExtDirs {
			dirs = append(dirs, filepath.Join(home, filepath.FromSlash(d)))
		}
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		obsolete := map[string]bool{} // uninstalled but not cleaned up yet
		if data, err := os.ReadFile(filepath.Join(dir, ".obsolete")); err == nil {
			json.Unmarshal(data, &obsolete)
		}
		for _, en := range entries {
			if en.IsDir() && strings.HasPrefix(strings.ToLower(en.Name()), ExtensionID+"-") && !obsolete[en.Name()] {
				return true
			}
		}
	}
	return false
}

// askExtension writes a request and waits for a window to claim it.
func askExtension(r *store.Repo, t Target) bool {
	top, err := git.Run("rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return false
	}
	dir := filepath.Join(r.Base, "cache", "requests")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return false
	}
	req := filepath.Join(dir, hex.EncodeToString(id[:])+".json")
	body, _ := json.Marshal(map[string]any{
		"repo":   filepath.FromSlash(top),
		"hash":   t.Full,
		"window": os.Getenv("BRANCHMEM_WINDOW"),
		"time":   time.Now().UnixMilli(),
	})
	if err := os.WriteFile(req+".tmp", body, 0o644); err != nil {
		return false
	}
	if err := os.Rename(req+".tmp", req); err != nil {
		os.Remove(req + ".tmp")
		return false
	}
	deadline := time.Now().Add(ClaimTimeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(req); errors.Is(err, fs.ErrNotExist) {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	// Nobody took it. If the file is already gone, it was claimed just now.
	return errors.Is(os.Remove(req), fs.ErrNotExist)
}
