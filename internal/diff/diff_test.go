package diff

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/blackmammoth/branchmem/internal/store"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestOpenInEditor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake editor")
	}
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644)
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-qm", "root")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new\n"), 0o644)
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-qm", "change")
	for i := 0; i < MaxTabs+1; i++ {
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d.txt", i)), []byte("x\n"), 0o644)
	}
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-qm", "big")

	wd, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(wd)
	r, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	fake := filepath.Join(t.TempDir(), "code")
	os.WriteFile(fake, []byte("#!/bin/sh\necho \"$*\" >> '"+log+"'\n"), 0o755)
	ed := &Editor{Path: fake, Name: "VS Code"}

	// two files, one tab each
	tg, ok := Resolve("HEAD~1")
	if !ok {
		t.Fatal("resolve")
	}
	msg, err := Open(r, ed, tg)
	if err != nil || msg != "Opened "+tg.Short+" (2 files) in VS Code" {
		t.Fatalf("Open: %q %v", msg, err)
	}
	calls, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "-r --diff ") || !strings.HasPrefix(lines[1], "-r --diff ") {
		t.Fatalf("calls: %q", lines)
	}
	f := strings.Fields(lines[0])
	before, _ := os.ReadFile(f[2])
	after, _ := os.ReadFile(f[3])
	if string(before) != "one\n" || string(after) != "two\n" {
		t.Fatalf("before %q after %q", before, after)
	}
	if fi, _ := os.Stat(f[3]); fi.Mode().Perm()&0o200 != 0 {
		t.Fatal("cached file should be read-only")
	}

	// too many files, so one patch
	os.Remove(log)
	tg, _ = Resolve("HEAD")
	msg, err = Open(r, ed, tg)
	if err != nil || !strings.Contains(msg, fmt.Sprintf("(%d files)", MaxTabs+1)) {
		t.Fatalf("big Open: %q %v", msg, err)
	}
	calls, _ = os.ReadFile(log)
	if !strings.HasPrefix(string(calls), "-r ") || !strings.Contains(string(calls), ".diff") {
		t.Fatalf("big calls: %q", calls)
	}

	// with the extension installed, something claims the request and bm
	// opens nothing itself
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("VSCODE_EXTENSIONS", "")
	t.Setenv("BRANCHMEM_WINDOW", "window-1")
	extDir := filepath.Join(home, ".vscode", "extensions")
	os.MkdirAll(filepath.Join(extDir, "blackmammoth.branchmem-0.4.0"), 0o755)
	ed = &Editor{Path: fake, Name: "VS Code", ExtDirs: []string{".vscode/extensions"}}
	if !ed.HasExtension() {
		t.Fatal("extension not detected")
	}
	reqDir := filepath.Join(r.Base, "cache", "requests")
	claimed := make(chan map[string]any, 1)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { // plays the extension
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			entries, _ := os.ReadDir(reqDir)
			for _, en := range entries {
				p := filepath.Join(reqDir, en.Name())
				if !strings.HasSuffix(p, ".json") || os.Rename(p, p+".taken") != nil {
					continue
				}
				data, _ := os.ReadFile(p + ".taken")
				os.Remove(p + ".taken")
				var req map[string]any
				json.Unmarshal(data, &req)
				claimed <- req
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	os.Remove(log)
	tg, _ = Resolve("HEAD~1")
	if msg, err := Open(r, ed, tg); err != nil || msg != "Opened "+tg.Short+" (2 files) in VS Code" {
		t.Fatalf("Open with extension: %q %v", msg, err)
	}
	select {
	case req := <-claimed:
		if req["hash"] != tg.Full || req["repo"] == "" || req["window"] != "window-1" {
			t.Fatalf("request: %v", req)
		}
	case <-time.After(time.Second):
		t.Fatal("the extension never got the request")
	}
	if calls, _ := os.ReadFile(log); len(calls) != 0 {
		t.Fatalf("bm opened tabs although the extension took the request: %q", calls)
	}
	close(stop)
	<-done

	// nobody claims it, so bm falls back to tabs and removes the request
	ClaimTimeout = 150 * time.Millisecond
	if msg, err := Open(r, ed, tg); err != nil || msg != "Opened "+tg.Short+" (2 files) in VS Code" {
		t.Fatalf("fallback Open: %q %v", msg, err)
	}
	calls, _ = os.ReadFile(log)
	if strings.Count(string(calls), "-r --diff ") != 2 {
		t.Fatalf("fallback calls: %q", calls)
	}
	if left, _ := os.ReadDir(reqDir); len(left) != 0 {
		t.Fatalf("request left behind: %v", left)
	}
	// uninstalled copies listed in .obsolete don't count
	os.WriteFile(filepath.Join(extDir, ".obsolete"), []byte(`{"blackmammoth.branchmem-0.4.0":true}`), 0o644)
	if ed.HasExtension() {
		t.Fatal("obsolete extension detected as installed")
	}

	// a root commit diffs against the empty tree
	tg, _ = Resolve("HEAD~2")
	if tg.Base != emptyTree() {
		t.Fatalf("root base = %s", tg.Base)
	}
	if _, ok := Resolve("deadbeef"); ok {
		t.Fatal("missing commit resolved")
	}
}

func TestCleanCacheKeepsRequests(t *testing.T) {
	base := t.TempDir()
	r := &store.Repo{Base: base}
	old := time.Now().Add(-30 * 24 * time.Hour)
	for _, d := range []string{"requests", "abc1234"} {
		p := filepath.Join(base, "cache", d)
		os.MkdirAll(p, 0o755)
		os.Chtimes(p, old, old)
	}
	cleanCache(r)
	if _, err := os.Stat(filepath.Join(base, "cache", "abc1234")); err == nil {
		t.Fatal("old diff cache should be removed")
	}
	// the extension watches this folder, deleting it breaks its watcher
	if _, err := os.Stat(filepath.Join(base, "cache", "requests")); err != nil {
		t.Fatal("the requests folder must survive")
	}
}
