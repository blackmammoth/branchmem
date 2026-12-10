// Package e2e builds bm and runs it against real git repos.
package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

var bin string // the built binary

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "bm-e2e-bin")
	if err != nil {
		panic(err)
	}
	name := "branchmem"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin = filepath.Join(dir, name)
	out, err := exec.Command("go", "build", "-o", bin, "../cmd/branchmem").CombinedOutput()
	if err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type env struct {
	t    *testing.T
	home string
	dir  string // current repo
	vars []string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	// git makes its object files read-only and windows won't delete those,
	// so chmod everything before the temp dir goes away
	t.Cleanup(func() {
		filepath.WalkDir(home, func(p string, _ os.DirEntry, err error) error {
			if err == nil {
				os.Chmod(p, 0o777)
			}
			return nil
		})
	})
	gc := filepath.Join(home, ".gitconfig")
	os.WriteFile(gc, []byte("[user]\n\tname = Test\n\temail = test@example.com\n[init]\n\tdefaultBranch = main\n[commit]\n\tgpgsign = false\n[core]\n\tautocrlf = false\n"), 0o644)
	e := &env{t: t, home: home}
	e.vars = []string{
		"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"APPDATA=" + filepath.Join(home, "AppData"), "GIT_CONFIG_GLOBAL=" + gc, "GIT_CONFIG_NOSYSTEM=1",
		"PATH=" + filepath.Dir(bin) + string(os.PathListSeparator) + os.Getenv("PATH"),
		"LLM=", "GIT_EDITOR=true", "EDITOR=true", "TERM=dumb", "NO_COLOR=1",
	}
	return e
}

func (e *env) cmd(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.Dir = e.dir
	c.Env = append(os.Environ(), e.vars...)
	return c
}

func (e *env) git(args ...string) string {
	e.t.Helper()
	out, err := e.cmd("git", args...).CombinedOutput()
	if err != nil {
		e.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (e *env) bm(args ...string) string {
	e.t.Helper()
	out, err := e.cmd(bin, args...).CombinedOutput()
	if err != nil {
		e.t.Fatalf("bm %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (e *env) bmFail(args ...string) string {
	e.t.Helper()
	out, err := e.cmd(bin, args...).CombinedOutput()
	if err == nil {
		e.t.Fatalf("bm %v: expected failure, got\n%s", args, out)
	}
	return string(out)
}

func (e *env) repo(name string) {
	e.t.Helper()
	e.dir = filepath.Join(e.home, name)
	os.MkdirAll(e.dir, 0o755)
	e.git("init", "-q")
	e.commit("base.txt", "base", "initial commit")
}

func (e *env) commit(file, content, msg string) {
	e.t.Helper()
	os.WriteFile(filepath.Join(e.dir, file), []byte(content+"\n"), 0o644)
	e.git("add", file)
	e.git("commit", "-q", "-m", msg)
}

func (e *env) notes(branch string) string {
	e.t.Helper()
	data, err := os.ReadFile(filepath.Join(e.dir, ".git", "branchmem", "notes", filepath.FromSlash(branch)+".md"))
	if err != nil {
		e.t.Fatalf("read notes for %s: %v", branch, err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func (e *env) short(rev string) string { return e.git("rev-parse", "--short", rev) }

var dateRe = regexp.MustCompile(`\[\d{1,2}:\d{2} [ap]m, [A-Z][a-z]+ \d{1,2}, \d{4}\] `)

// body strips the dates so the tests don't depend on the clock.
func body(s string) string { return dateRe.ReplaceAllString(s, "") }

func mustContain(t *testing.T, s, sub string) {
	t.Helper()
	if !strings.Contains(s, sub) {
		t.Fatalf("expected to find %q in:\n%s", sub, s)
	}
}

func mustNotContain(t *testing.T, s, sub string) {
	t.Helper()
	if strings.Contains(s, sub) {
		t.Fatalf("did not expect %q in:\n%s", sub, s)
	}
}

func TestUsage(t *testing.T) {
	e := newEnv(t)
	e.dir = e.home
	out := e.bm()
	mustContain(t, out, `bm note "text"`)
	mustContain(t, out, "Commits and stashes are logged on their own.")
	mustContain(t, out, "More about a command: bm <command> -h")
	if e.bm("help") != out || e.bm("--help") != out {
		t.Fatal("bm help should print the same usage")
	}
	mustContain(t, e.bmFail("frobnicate"), `✗ Unknown command "frobnicate". Run bm to see all commands.`)
	mustContain(t, e.bmFail("veiw"), `✗ Unknown command "veiw". Did you mean bm view?`)
	mustContain(t, e.bm("version"), "bm version ")
}

// Every command has its own short help, and asking for it never has side
// effects. "bm note --help" used to save "--help" as a note.
func TestCommandHelp(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	for _, name := range []string{"note", "todo", "attach", "view", "search", "pr", "context", "skill", "track", "config", "uninstall"} {
		want := "bm " + name + " - "
		for _, args := range [][]string{{name, "--help"}, {name, "-h"}, {"help", name}} {
			out := e.bm(args...)
			if !strings.HasPrefix(out, want) {
				t.Fatalf("bm %s should start with %q, got:\n%s", strings.Join(args, " "), want, out)
			}
		}
	}
	mustContain(t, e.bm("untrack", "-h"), "bm untrack            stop doing that")
	mustContain(t, e.bm("view", "-h"), "-r, --reverse")
	if _, err := os.Stat(filepath.Join(e.dir, ".git", "branchmem", "notes")); err == nil {
		t.Fatal("asking for help should not write notes")
	}

	mustContain(t, e.bmFail("view", "--bogus"), "✗ Unknown flag: --bogus. See: bm view -h")
	mustContain(t, e.bmFail("view", "a", "b"), "✗ bm view takes only one branch. See: bm view -h")
	mustContain(t, e.bmFail("track", "now"), "✗ bm track takes nothing after it. See: bm track -h")
}

func TestConfigShowsTheSetting(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	mustContain(t, e.bm("config"), "date  on ")
	mustContain(t, e.bm("config"), "Turn it off: bm config date off")
	e.bm("config", "date", "off")
	mustContain(t, e.bm("config"), "date  off ")
	mustContain(t, e.bmFail("config", "x"), "bm config date on, or bm config date off")
}

func TestNotRepo(t *testing.T) {
	e := newEnv(t)
	e.dir = e.home
	mustContain(t, e.bmFail("note", "x"), "✗ Not inside a git repository.")
}

func TestNoteTodoAttach(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.git("switch", "-q", "-c", "feature/redis")

	out := e.bm("note", "Tried Redis streams, abandoned because ordering got weird")
	mustContain(t, out, "✓ Note added to feature/redis")
	mustContain(t, out, "Commits and stashes in this repo will now be added automatically.")
	// only shown the first time
	mustNotContain(t, e.bm("todo", "Check migration rollback"), "automatically")

	os.WriteFile(filepath.Join(e.dir, "shot one.png"), []byte("PNG"), 0o644)
	mustContain(t, e.bm("attach", "shot one.png", "login page broken"), "✓ Attached shot one.png to feature/redis")
	os.WriteFile(filepath.Join(e.dir, "report.pdf"), []byte("PDF"), 0o644)
	e.bm("attach", "report.pdf")

	n := e.notes("feature/redis")
	mustContain(t, n, "# feature/redis\n\n")
	if !dateRe.MatchString(n) {
		t.Fatalf("expected dates in:\n%s", n)
	}
	b := body(n)
	mustContain(t, b, "- Tried Redis streams, abandoned because ordering got weird\n")
	mustContain(t, b, "- [ ] Check migration rollback\n")
	img := regexp.MustCompile(`- !\[login page broken\]\(redis\.assets/\d{4}-\d{2}-\d{2}-\d{4}-shot-one\.png\)`)
	if !img.MatchString(b) {
		t.Fatalf("image entry missing:\n%s", b)
	}
	mustContain(t, b, "- [report.pdf](redis.assets/")
	assets, _ := os.ReadDir(filepath.Join(e.dir, ".git", "branchmem", "notes", "feature", "redis.assets"))
	if len(assets) != 2 {
		t.Fatalf("expected 2 attachments, got %d", len(assets))
	}

	mustContain(t, e.bmFail("attach", "missing.png"), "✗ File not found: missing.png")
	mustContain(t, e.bmFail("todo"), "✗ Write the todo in quotes")
}

func TestMultilineAndEditor(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.bm("note", "first line\nsecond line")
	mustContain(t, body(e.notes("main")), "- first line\n  second line\n")
	// GIT_EDITOR=true exits without writing anything
	mustContain(t, e.bm("note"), "Nothing added (the note was empty).")
	// fake editor that writes a note
	script := filepath.Join(e.home, "ed.sh")
	os.WriteFile(script, []byte("#!/bin/sh\nprintf 'from the editor\\n# a comment\\n' > \"$1\"\n"), 0o755)
	e.vars = append(e.vars, "GIT_EDITOR=sh "+filepath.ToSlash(script))
	mustContain(t, e.bm("note"), "✓ Note added to main")
	b := body(e.notes("main"))
	mustContain(t, b, "- from the editor\n")
	mustNotContain(t, b, "a comment")
}

func TestDatesOffAndAI(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	mustContain(t, e.bm("config", "date", "off"), "✓ New entries won't include dates.")
	e.bm("note", "no date here")
	e.vars = append(e.vars, "LLM=1")
	e.bm("todo", "agent follow-up")
	n := e.notes("main")
	mustContain(t, n, "- no date here\n")
	mustContain(t, n, "- [ ] ✨ agent follow-up\n")
	mustContain(t, e.bm("config", "date", "on"), "✓ New entries will include dates.")
	mustContain(t, e.bmFail("config", "date", "maybe"), "✗ Use on or off")
}

func TestCommitsAmendRebaseStashMerge(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.bm("note", "start") // installs hooks
	e.git("switch", "-q", "-c", "feature")

	e.commit("a.txt", "a", "add a")
	a := e.short("HEAD")
	e.commit("b.txt", "b", "add b")
	mustContain(t, body(e.notes("feature")), "- `<"+a+">` add a\n")

	// amend: same entry, new hash and subject, no duplicate
	os.WriteFile(filepath.Join(e.dir, "b.txt"), []byte("bb\n"), 0o644)
	e.git("commit", "-q", "-a", "--amend", "-m", "add b (amended)")
	b2 := e.short("HEAD")
	n := body(e.notes("feature"))
	mustContain(t, n, "- `<"+b2+">` add b (amended)\n")
	if strings.Count(n, "add b") != 1 {
		t.Fatalf("amend should not duplicate:\n%s", n)
	}

	// squash b into a, should leave one entry with the new hash
	e.bm("note", "between commits")
	seq := filepath.Join(e.home, "seq.sh")
	os.WriteFile(seq, []byte("#!/bin/sh\nsed -i.bak '2s/^pick/squash/' \"$1\"\n"), 0o755)
	c := e.cmd("git", "rebase", "-q", "-i", "main")
	c.Env = append(c.Env, "GIT_SEQUENCE_EDITOR=sh "+filepath.ToSlash(seq))
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("rebase: %v\n%s", err, out)
	}
	sq := e.short("HEAD")
	n = body(e.notes("feature"))
	mustContain(t, n, "- `<"+sq+">` add a\n")
	mustNotContain(t, n, a)
	mustNotContain(t, n, b2)
	mustContain(t, n, "- between commits\n")

	// stash with -m, stash without, and a pop (which isn't logged)
	os.WriteFile(filepath.Join(e.dir, "a.txt"), []byte("wip\n"), 0o644)
	e.git("stash", "push", "-m", "try advisory locks")
	s1 := e.short("stash@{0}")
	os.WriteFile(filepath.Join(e.dir, "a.txt"), []byte("wip2\n"), 0o644)
	e.git("stash")
	e.git("stash", "pop")
	e.git("checkout", "--", "a.txt")
	n = body(e.notes("feature"))
	mustContain(t, n, "- `<<"+s1+">>` try advisory locks\n")
	mustContain(t, n, ">>` stashed 1 file\n")
	if strings.Count(n, "`<<") != 2 {
		t.Fatalf("expected exactly 2 stash entries:\n%s", n)
	}

	// merge commits are logged, fast-forwards aren't
	e.git("switch", "-q", "main")
	e.git("merge", "-q", "--no-ff", "feature", "-m", "Merge feature")
	mustContain(t, body(e.notes("main")), "` Merge feature\n")
	e.git("switch", "-q", "-c", "ff")
	e.commit("c.txt", "c", "add c")
	e.git("switch", "-q", "main")
	e.git("merge", "-q", "--ff-only", "ff")
	mustNotContain(t, e.notes("main"), "add c")

	// commits on a detached HEAD don't go anywhere
	e.git("switch", "-q", "--detach")
	e.commit("d.txt", "d", "detached work")
	mustContain(t, e.bmFail("note", "x"), "✗ You're not on a branch.")
	for _, br := range []string{"main", "feature", "ff"} {
		if br == "ff" {
			continue
		}
		mustNotContain(t, e.notes(br), "detached work")
	}

	// the squashed commit has to be in the keep reflog
	reflog := e.git("reflog", "show", "--format=%H", "refs/branchmem/keep")
	if !strings.Contains(reflog, e.git("rev-parse", sq)) {
		t.Fatalf("squashed commit not kept:\n%s", reflog)
	}
}

func TestBranchRename(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.git("switch", "-q", "-c", "old-name")
	os.WriteFile(filepath.Join(e.dir, "x.png"), []byte("PNG"), 0o644)
	e.bm("note", "remember me")
	e.bm("attach", "x.png")
	e.git("branch", "-m", "old-name", "new/name")
	e.bm("note", "after rename")
	n := body(e.notes("new/name"))
	mustContain(t, n, "# new/name\n")
	mustContain(t, n, "- remember me\n")
	mustContain(t, n, "- after rename\n")
	mustContain(t, n, "](name.assets/")
	if _, err := os.Stat(filepath.Join(e.dir, ".git", "branchmem", "notes", "old-name.md")); err == nil {
		t.Fatal("old notes file should be gone")
	}
	if _, err := os.Stat(filepath.Join(e.dir, ".git", "branchmem", "notes", "new", "name.assets")); err != nil {
		t.Fatal("assets should move with the branch")
	}
}

func TestExistingHookPreserved(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	hook := filepath.Join(e.dir, ".git", "hooks", "post-rewrite")
	marker := filepath.Join(e.home, "seen.txt")
	os.WriteFile(hook, []byte("#!/bin/sh\ncat > '"+filepath.ToSlash(marker)+"'\n"), 0o755)
	e.bm("note", "install hooks")
	data, _ := os.ReadFile(hook)
	mustContain(t, string(data), "# >>> branchmem >>>")
	mustContain(t, string(data), "cat > ")
	e.commit("a.txt", "a", "add a")
	e.git("commit", "-q", "--amend", "-m", "add a!")
	seen, err := os.ReadFile(marker)
	if err != nil || len(strings.Fields(string(seen))) < 2 {
		t.Fatalf("existing hook lost its stdin: %q %v", seen, err)
	}
	// running again must not add a second block
	e.bm("note", "again")
	data, _ = os.ReadFile(hook)
	if strings.Count(string(data), "# >>> branchmem >>>") != 1 {
		t.Fatalf("block duplicated:\n%s", data)
	}
}

func TestViewPrinted(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	mustContain(t, e.bm("view"), `No notes yet. Add one: bm note "your thought"`)
	e.bm("note", "older note")
	e.bm("todo", "newer todo")
	e.git("switch", "-q", "-c", "other")
	e.bm("note", "on other")

	list := e.bm("view")
	mustContain(t, list, "other (current)\t1 entry")
	mustContain(t, list, "main\t2 entries · 1 todo")

	out := e.bm("view", "main", "--full")
	mustContain(t, out, "main  2 entries · 1 open todo")
	mustContain(t, out, "Today")
	if strings.Index(out, "newer todo") > strings.Index(out, "older note") {
		t.Fatalf("newest should come first:\n%s", out)
	}
	rev := e.bm("view", "main", "--reverse")
	if strings.Index(rev, "newer todo") < strings.Index(rev, "older note") {
		t.Fatalf("--reverse should put oldest first:\n%s", rev)
	}
	mustContain(t, e.bmFail("view", "nope"), `✗ No notes for "nope". Run bm view to see all branches.`)

	all := e.bm("view", "--full")
	mustContain(t, all, "on other")
	mustContain(t, all, "older note")
}

func TestTrackedSync(t *testing.T) {
	e := newEnv(t)
	remote := filepath.Join(e.home, "origin.git")
	e.dir = e.home
	e.git("init", "-q", "--bare", remote)

	e.repo("one")
	e.git("remote", "add", "origin", remote)
	e.bm("note", "from machine one")
	mustContain(t, e.bm("track"), `✓ Notes are now tracked in the notes/ folder of the "branchmem" branch.`)
	if st := e.git("status", "--porcelain"); st != "" {
		t.Fatalf("tracking must not touch the working tree: %q", st)
	}
	// The very first push to an empty remote only sends the code. If the
	// notes branch got there first, GitHub would make it the default branch.
	e.git("push", "-q", "-u", "origin", "main")
	if heads := e.git("ls-remote", "--heads", "origin"); strings.Contains(heads, "branchmem") || !strings.Contains(heads, "refs/heads/main") {
		t.Fatalf("first push should only send main: %q", heads)
	}
	e.git("push", "-q", "origin", "main")
	if !strings.Contains(e.git("ls-remote", "--heads", "origin"), "refs/heads/branchmem") {
		t.Fatal("notes branch was not pushed with git push")
	}
	// what's on the branch
	if top := e.git("--git-dir="+remote, "ls-tree", "--name-only", "branchmem"); top != ".gitignore\nREADME.md\nnotes" {
		t.Fatalf("branch layout: %q", top)
	}
	index := e.git("--git-dir="+remote, "show", "branchmem:README.md")
	mustContain(t, index, "# Branch notes")
	mustContain(t, index, "| [main](notes/main.md) | 1 | 0 | ")

	// second clone gets the hint, tracks, and has the notes
	e.dir = e.home
	e.git("clone", "-q", remote, "two")
	e.dir = filepath.Join(e.home, "two")
	mustContain(t, e.bm("note", "from machine two"), "This repo has shared notes. Run bm track to use them.")
	e.bm("track")
	n := body(e.notes("main"))
	mustContain(t, n, "- from machine one\n")
	mustContain(t, n, "- from machine two\n")
	e.git("push", "-q", "origin", "main")

	// back on the first one, after a fetch both sets of notes should be there
	e.dir = filepath.Join(e.home, "one")
	e.bm("note", "one again")
	e.git("fetch", "-q", "origin")
	e.bm("view", "main", "--full")
	n = body(e.notes("main"))
	for _, s := range []string{"from machine one", "from machine two", "one again"} {
		mustContain(t, n, "- "+s+"\n")
	}
	// hand edits go out with the push too
	f, _ := os.OpenFile(filepath.Join(e.dir, ".git", "branchmem", "notes", "main.md"), os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString("- edited by hand\n")
	f.Close()
	e.git("commit", "-q", "--allow-empty", "-m", "sync")
	e.git("push", "-q", "origin", "main")
	theirs := e.git("--git-dir="+remote, "show", "branchmem:notes/main.md")
	mustContain(t, theirs, "one again")
	mustContain(t, theirs, "from machine two")
	mustContain(t, theirs, "edited by hand")
	mustContain(t, e.git("--git-dir="+remote, "show", "branchmem:README.md"), "| [main](notes/main.md) | 5 | 0 | ") // 4 notes + the "sync" commit

	mustContain(t, e.bm("untrack"), "✓ Notes are no longer tracked.")
}

func TestSkill(t *testing.T) {
	e := newEnv(t)
	e.dir = e.home
	// codex is "installed" and already has instructions of its own, gemini isn't
	codex := filepath.Join(e.home, ".codex", "AGENTS.md")
	os.MkdirAll(filepath.Dir(codex), 0o755)
	os.WriteFile(codex, []byte("# My rules\n\nUse tabs.\n"), 0o644)
	claude := filepath.Join(e.home, ".claude", "CLAUDE.md")

	mustContain(t, e.bm("skill"), "AI agents aren't set up to use bm on this machine.")
	mustContain(t, e.bm("skill", "--json"), `"installed": false`)
	mustContain(t, e.bm("skill", "--json"), `"files": []`)

	out := e.bm("skill", "add")
	mustContain(t, out, "✓ Your AI coding agents will now read a branch's notes and add their own.")
	// every file it wrote, with the home folder shortened
	mustContain(t, out, "Set up in "+filepath.Join("~", ".claude", "skills", "branchmem"))
	mustContain(t, out, filepath.Join("~", ".agents", "skills", "branchmem"))
	mustContain(t, out, filepath.Join("~", ".claude", "CLAUDE.md"))
	mustContain(t, out, filepath.Join("~", ".codex", "AGENTS.md"))
	mustContain(t, out, "Undo: bm skill remove")
	mustNotContain(t, out, "GEMINI.md")
	status := e.bm("skill")
	mustContain(t, status, "✓ AI coding agents read a branch's notes and add their own.")
	mustContain(t, status, filepath.Join("~", ".codex", "AGENTS.md"))
	mustContain(t, status, "Turn it off: bm skill remove")
	mustContain(t, e.bm("skill", "--json"), `"installed": true`)
	if _, err := os.Stat(filepath.Join(e.home, ".gemini")); err == nil {
		t.Fatal("made a folder for an agent that isn't installed")
	}
	for _, f := range []string{claude, codex} {
		data, _ := os.ReadFile(f)
		mustContain(t, string(data), "<!-- branchmem:start -->")
		mustContain(t, string(data), "run `bm context`")
		mustContain(t, string(data), "LLM=1 bm note")
	}
	data, _ := os.ReadFile(codex)
	if !strings.HasPrefix(string(data), "# My rules\n\nUse tabs.\n\n<!-- branchmem:start -->") {
		t.Fatalf("existing instructions should stay in front:\n%s", data)
	}
	// adding twice doesn't add the block twice
	e.bm("skill", "add")
	data, _ = os.ReadFile(codex)
	if strings.Count(string(data), "branchmem:start") != 1 {
		t.Fatalf("block added twice:\n%s", data)
	}
	for _, dir := range []string{".claude", ".agents"} {
		data, err := os.ReadFile(filepath.Join(e.home, dir, "skills", "branchmem", "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		mustContain(t, string(data), "name: branchmem")
		mustContain(t, string(data), "LLM=1 bm note")
		mustContain(t, string(data), "$env:LLM=1; bm note")
	}
	mustContain(t, e.bm("skill", "remove"), "✓ Removed. AI agents no longer read or write notes.")
	mustContain(t, e.bm("skill", "remove"), "Nothing to remove.")
	mustContain(t, e.bmFail("skill", "nope"), "Use one of: bm skill, bm skill add, bm skill remove")
	if data, _ := os.ReadFile(codex); string(data) != "# My rules\n\nUse tabs.\n" {
		t.Fatalf("the user's own instructions should be back as they were: %q", data)
	}
	if _, err := os.Stat(claude); err == nil {
		t.Fatal("an instructions file that only had our block should be deleted")
	}
	for _, dir := range []string{".claude", ".agents"} {
		if _, err := os.Stat(filepath.Join(e.home, dir, "skills", "branchmem")); err == nil {
			t.Fatalf("skill should be removed from ~/%s", dir)
		}
	}
}

func TestWorktreesShareNotes(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.bm("note", "from main worktree")
	wt := filepath.Join(e.home, "wt")
	e.git("worktree", "add", "-q", "-b", "side", wt)
	e.dir = wt
	e.bm("note", "from side worktree")
	e.commit("s.txt", "s", "side commit")
	e.dir = filepath.Join(e.home, "app")
	mustContain(t, body(e.notes("side")), "` side commit\n")
	mustContain(t, e.bm("view"), "side\t")
}

func TestCommitsSurviveGC(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.git("switch", "-q", "-c", "doomed")
	e.bm("note", "x")
	e.commit("d.txt", "d", "doomed commit")
	full := e.git("rev-parse", "HEAD")
	e.git("switch", "-q", "main")
	e.git("branch", "-q", "-D", "doomed")
	e.git("reflog", "expire", "--expire=now", "--expire-unreachable=now", "HEAD", "refs/heads/main")
	e.git("gc", "-q", "--prune=now")
	if _, err := e.cmd("git", "cat-file", "-e", full).CombinedOutput(); err != nil {
		t.Fatal("a commit mentioned in notes was garbage-collected")
	}
	mustContain(t, e.bm("view"), "doomed (deleted)")
}

func TestWeirdBranchNames(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	names := map[string]string{"fix/a<b>|c": "fix/a%3Cb%3E%7Cc", "con": "%63on", "x.assets/y": "x.asset%73/y", "100%": "100%25"}
	if runtime.GOOS == "windows" {
		// git can't even create the other names on windows
		names = map[string]string{"x.assets/y": "x.asset%73/y", "100%": "100%25"}
	}
	for b, file := range names {
		e.git("switch", "-q", "-c", b)
		e.bm("note", "on "+b)
		mustContain(t, e.notes(file), "on "+b)
		mustContain(t, e.bm("view", b, "--full"), "on "+b)
	}
	list := e.bm("view")
	for b := range names {
		mustContain(t, list, b)
	}
}

func TestStartsWithExistingCommits(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.commit("m.txt", "m", "main work")
	e.git("switch", "-q", "-c", "feature")
	e.commit("a.txt", "a", "first feature commit")
	e.commit("b.txt", "b", "second feature commit")
	a, b := e.short("HEAD~1"), e.short("HEAD")

	// there were no hooks yet when those commits were made, the first bm command imports them
	e.bm("note", "picking this up")
	n := body(e.notes("feature"))
	want := "- `<" + a + ">` first feature commit\n- `<" + b + ">` second feature commit\n- picking this up\n"
	mustContain(t, n, want)
	mustNotContain(t, n, "main work")
	if !dateRe.MatchString(e.notes("feature")) {
		t.Fatal("existing commits should carry their commit dates")
	}

	// main doesn't import its own history
	e.git("switch", "-q", "main")
	e.bm("note", "on main")
	mustNotContain(t, e.notes("main"), "main work")

	// a commit made before the first note on a new branch must not show up twice
	e.git("switch", "-q", "-c", "other")
	e.commit("o.txt", "o", "other commit")
	if strings.Count(e.notes("other"), "other commit") != 1 {
		t.Fatalf("duplicate entry:\n%s", e.notes("other"))
	}
}

func TestUninstall(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	hook := filepath.Join(e.dir, ".git", "hooks", "post-commit")
	os.WriteFile(hook, []byte("#!/bin/sh\necho mine\n"), 0o755)
	e.bm("note", "keep me")
	out := e.bm("uninstall")
	mustContain(t, out, "✓ Removed branchmem's git hooks from this repo.")
	mustContain(t, out, "Your notes are still in")
	data, _ := os.ReadFile(hook)
	if string(data) != "#!/bin/sh\necho mine\n" {
		t.Fatalf("user's hook should be restored exactly, got:\n%s", data)
	}
	if _, err := os.Stat(filepath.Join(e.dir, ".git", "hooks", "post-merge")); err == nil {
		t.Fatal("hooks created by branchmem should be deleted")
	}
	e.commit("x.txt", "x", "not logged")
	mustNotContain(t, e.notes("main"), "not logged")

	out = e.bm("uninstall", "--delete-notes")
	mustContain(t, out, "✓ Deleted this repo's notes.")
	if _, err := os.Stat(filepath.Join(e.dir, ".git", "branchmem")); err == nil {
		t.Fatal("notes folder should be gone")
	}
	if cfg := e.cmd("git", "config", "--get-regexp", "branchmem|gc\\.refs/branchmem"); cfg != nil {
		if out, _ := cfg.CombinedOutput(); strings.TrimSpace(string(out)) != "" {
			t.Fatalf("config left behind: %s", out)
		}
	}
}

func TestPullRequestLog(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.git("switch", "-q", "-c", "feature")
	e.bm("note", "first thought")
	e.commit("a.txt", "a", "add a")
	a := e.short("HEAD")
	e.bm("todo", "follow up")

	out := e.bm("pr")
	mustContain(t, out, "<!-- branchmem:start -->")
	mustContain(t, out, "Decision log</b> · 3 entries · 1 open todo")
	mustContain(t, out, "- [ ] <sub>")
	mustContain(t, out, "</sub> "+a+" add a\n")
	if strings.Index(out, "first thought") > strings.Index(out, "follow up") {
		t.Fatalf("the PR log should read oldest first:\n%s", out)
	}
	mustContain(t, e.bmFail("pr", "nope"), `✗ No notes for "nope" yet.`)

	if runtime.GOOS == "windows" {
		return // the fake gh is a shell script
	}
	fake := filepath.Join(e.home, "fakebin")
	os.MkdirAll(fake, 0o755)
	edited := filepath.Join(e.home, "edited.md")
	payload := filepath.Join(e.home, "payload.json")
	calls := filepath.Join(e.home, "gh-calls")
	os.WriteFile(filepath.Join(fake, "gh"), []byte(`#!/bin/sh
echo "$*" >> '`+calls+`'
if [ "$2" = view ]; then
  if [ -f '`+edited+`' ]; then printf '42\n'; cat '`+edited+`'; else printf '42\nMy PR description\n'; fi
else
  cat > '`+payload+`'
fi
`), 0o755)
	e.vars = append(e.vars, "PATH="+fake+string(os.PathListSeparator)+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	// sent reads the body bm sent, and makes it the PR's body for the next "view"
	sent := func() string {
		var p struct{ Body string }
		data, _ := os.ReadFile(payload)
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatalf("payload isn't json: %v\n%s", err, data)
		}
		os.WriteFile(edited, []byte(p.Body+"\n"), 0o644)
		return p.Body
	}
	mustContain(t, e.bm("pr", "--update"), "✓ Added feature's decision log to pull request #42")
	mustContain(t, sent(), "My PR description\n\n<!-- branchmem:start -->")
	// "gh pr edit" breaks on a lot of gh versions, it has to go through the api
	log, _ := os.ReadFile(calls)
	mustContain(t, string(log), "api --method PATCH repos/{owner}/{repo}/pulls/42")
	mustNotContain(t, string(log), "pr edit")
	// a second update replaces the section
	e.bm("note", "later thought")
	e.bm("pr", "--update")
	if body := sent(); strings.Count(body, "branchmem:start") != 1 || !strings.Contains(body, "later thought") {
		t.Fatalf("section not replaced:\n%s", body)
	}
}

func TestContext(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.git("switch", "-q", "-c", "feature")
	mustContain(t, e.bm("context"), "Branch feature has no memory yet")
	e.bm("note", "Tried Redis streams, ordering broke")
	e.bm("todo", "check rollback")
	e.commit("a.txt", "a", "add a")
	out := e.bm("context")
	mustContain(t, out, "Memory of git branch feature")
	mustContain(t, out, "Open todos:\n- check rollback\n")
	mustContain(t, out, ": Tried Redis streams, ordering broke\n")
	mustContain(t, out, `: commit `+e.short("HEAD")+` "add a"`)
	if strings.Index(out, "Tried Redis") > strings.Index(out, "add a") {
		t.Fatalf("context should read oldest first:\n%s", out)
	}
}

func TestMCPServer(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.git("switch", "-q", "-c", "feature")
	e.bm("note", "human note")
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"add_note","arguments":{"text":"agent decision"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_branch_memory","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"add_note","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"nope"}`,
	}, "\n") + "\n"
	c := e.cmd(bin, "mcp")
	c.Stdin = strings.NewReader(in)
	raw, err := c.Output()
	if err != nil {
		t.Fatalf("bm mcp: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 6 { // the notification gets no reply
		t.Fatalf("expected 6 responses, got %d:\n%s", len(lines), raw)
	}
	mustContain(t, lines[0], `"protocolVersion":"2025-06-18"`)
	mustContain(t, lines[0], `"name":"branchmem"`)
	for _, tool := range []string{"get_branch_memory", "add_note", "add_todo"} {
		mustContain(t, lines[1], `"name":"`+tool+`"`)
	}
	mustContain(t, lines[2], `Note added to feature.`)
	mustContain(t, lines[3], `human note`)
	mustContain(t, lines[3], `(agent) agent decision`)
	mustContain(t, lines[4], `"isError":true`)
	mustContain(t, lines[5], `"code":-32601`)
	mustContain(t, e.notes("feature"), "✨ agent decision")
}

func TestSearch(t *testing.T) {
	e := newEnv(t)
	e.repo("api")
	e.git("switch", "-q", "-c", "fix/redis-timeout")
	e.bm("note", "Redis timeout is 30s on prod, raise it for batch jobs")
	e.git("switch", "-q", "main")
	e.bm("note", "Nothing about caches here")
	e.commit("r.txt", "r", "Tune redis pool")

	out := e.bm("search", "redis", "TIMEOUT")
	mustContain(t, out, "fix/redis-timeout\n")
	mustContain(t, out, "Redis timeout is 30s on prod")
	mustContain(t, out, "1 match in 1 branch. Open one: bm view <branch>")
	mustContain(t, e.bm("search", "redis"), "2 matches in 2 branches")

	// second repo, --all searches both
	e.repo("web")
	e.bm("note", "Redis session store for the web app")
	mustNotContain(t, e.bm("search", "redis"), "api ·")
	all := e.bm("search", "--all", "redis")
	mustContain(t, all, "api · fix/redis-timeout")
	mustContain(t, all, "web · main")
	mustContain(t, all, "3 matches in 3 branches")

	none := e.bm("search", "kubernetes")
	mustContain(t, none, `Nothing in this repo matches "kubernetes".`)
	mustContain(t, none, "bm search --all kubernetes")
	mustContain(t, e.bmFail("search"), "✗ Say what to look for")
}

func TestAttachFromClipboard(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses a fake xclip")
	}
	e := newEnv(t)
	e.repo("app")
	fake := filepath.Join(e.home, "fakebin")
	os.MkdirAll(fake, 0o755)
	state := filepath.Join(e.home, "clipboard-types")
	os.WriteFile(filepath.Join(fake, "xclip"), []byte(`#!/bin/sh
case "$*" in
  *TARGETS*) cat '`+state+`' ;;
  *) printf 'PNGDATA' ;;
esac
`), 0o755)
	e.vars = append(e.vars, "WAYLAND_DISPLAY=", "PATH="+fake+string(os.PathListSeparator)+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))

	os.WriteFile(state, []byte("TARGETS\nimage/png\n"), 0o644)
	mustContain(t, e.bm("attach", "--clipboard", "broken layout"), "✓ Attached the clipboard image to main")
	if !regexp.MustCompile(`!\[broken layout\]\(main\.assets/\d{4}-\d{2}-\d{2}-\d{4}-screenshot\.png\)`).MatchString(e.notes("main")) {
		t.Fatalf("clipboard image entry missing:\n%s", e.notes("main"))
	}

	os.WriteFile(state, []byte("TARGETS\nUTF8_STRING\n"), 0o644)
	mustContain(t, e.bmFail("attach", "-c"), "✗ There's no image on the clipboard.")
}

func TestViewJSON(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.bm("note", "a note")
	e.bm("todo", "a todo")
	e.commit("a.txt", "a", "add a")
	var one struct {
		Branch  string
		File    string
		Entries []struct {
			Kind, Text, Hash string
			Time             *string
			Line             int
		}
	}
	if err := json.Unmarshal([]byte(e.bm("view", "main", "--json")), &one); err != nil {
		t.Fatal(err)
	}
	if one.Branch != "main" || len(one.Entries) != 3 || one.Entries[0].Kind != "note" || one.Entries[1].Kind != "todo" ||
		one.Entries[2].Kind != "commit" || one.Entries[2].Hash != e.short("HEAD") || one.Entries[0].Time == nil || one.Entries[0].Line != 2 {
		t.Fatalf("unexpected JSON: %+v", one)
	}
	var all struct {
		Branches []struct {
			Name      string
			Current   bool
			Entries   int
			OpenTodos int
		}
	}
	if err := json.Unmarshal([]byte(e.bm("view", "--json")), &all); err != nil {
		t.Fatal(err)
	}
	if len(all.Branches) != 1 || !all.Branches[0].Current || all.Branches[0].Entries != 3 || all.Branches[0].OpenTodos != 1 {
		t.Fatalf("unexpected branch JSON: %+v", all)
	}
}

func TestViewTodosOnly(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.bm("note", "a plain note")
	e.bm("todo", "first todo")
	e.commit("a.txt", "a", "a commit")
	e.bm("todo", "second todo")

	out := e.bm("view", "main", "--full", "--todos")
	mustContain(t, out, "first todo")
	mustContain(t, out, "second todo")
	mustNotContain(t, out, "a plain note")
	mustNotContain(t, out, "a commit")
	if strings.Index(out, "second todo") > strings.Index(out, "first todo") {
		t.Fatalf("todos should be newest first:\n%s", out)
	}
	if e.bm("view", "main", "-t", "--full") != out {
		t.Fatal("-t should match --todos")
	}

	// without a branch, only branches that have todos get printed
	e.git("switch", "-q", "-c", "no-todos")
	e.bm("note", "nothing to do here")
	all := e.bm("view", "--full", "--todos")
	mustContain(t, all, "first todo")
	mustNotContain(t, all, "nothing to do here")
	mustNotContain(t, all, " no-todos ")

	mustContain(t, e.bm("view", "no-todos", "--full", "--todos"), `No todos on this branch. Add one: bm todo "what's left"`)
}

// A notes branch in the old layout (notes at the top level) has to keep
// working, and should move to notes/ with the next change.
func TestTrackedOlderLayout(t *testing.T) {
	e := newEnv(t)
	remote := filepath.Join(e.home, "origin.git")
	e.dir = e.home
	e.git("init", "-q", "--bare", remote)
	e.repo("one")
	e.git("remote", "add", "origin", remote)
	e.bm("note", "written before the upgrade")

	// build the old layout by hand
	idx := filepath.Join(e.home, "legacy.index")
	plumb := func(args ...string) string {
		c := e.cmd("git", append([]string{"--git-dir=.git", "--work-tree=.git/branchmem/notes"}, args...)...)
		c.Env = append(c.Env, "GIT_INDEX_FILE="+idx)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	plumb("add", "--all", "--force", ".")
	legacy := e.git("commit-tree", plumb("write-tree"), "-m", "older layout")
	e.git("update-ref", "refs/heads/branchmem", legacy)
	e.git("config", "branchmem.track", "true")
	if top := e.git("ls-tree", "--name-only", "branchmem"); top != "main.md" {
		t.Fatalf("setup: %q", top)
	}
	e.git("push", "--no-verify", "-q", "origin", "main", "branchmem")

	// a clone of the old layout still gets the notes, and its own copy moves
	// to the new layout
	e.dir = e.home
	e.git("clone", "-q", remote, "two")
	e.dir = filepath.Join(e.home, "two")
	e.bm("track")
	mustContain(t, body(e.notes("main")), "- written before the upgrade\n")
	if top := e.git("ls-tree", "--name-only", "branchmem"); top != ".gitignore\nREADME.md\nnotes" {
		t.Fatalf("clone layout: %q", top)
	}
	e.bm("note", "from machine two")
	e.git("push", "-q", "origin", "main")

	// the first repo converts with its next note
	e.dir = filepath.Join(e.home, "one")
	e.bm("note", "after the upgrade")
	if top := e.git("ls-tree", "--name-only", "branchmem"); top != ".gitignore\nREADME.md\nnotes" {
		t.Fatalf("layout after upgrade: %q", top)
	}
	// and can still merge the other one's notes, even though the merge base
	// is in the old layout
	e.git("fetch", "-q", "origin")
	e.bm("view", "main", "--full")
	n := body(e.notes("main"))
	for _, want := range []string{"written before the upgrade", "from machine two", "after the upgrade"} {
		mustContain(t, n, "- "+want+"\n")
	}
	if strings.Count(n, "written before the upgrade") != 1 {
		t.Fatalf("merge duplicated an entry:\n%s", n)
	}
	if top := e.git("ls-tree", "--name-only", "branchmem"); top != ".gitignore\nREADME.md\nnotes" {
		t.Fatalf("layout after merge: %q", top)
	}
}

// Looking at the notes branch must not create notes for the notes branch.
func TestNotesBranchHasNoMemory(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.bm("note", "real note")
	e.bm("track")
	// build output that's only ignored on the code branch
	os.MkdirAll(filepath.Join(e.dir, "build"), 0o755)
	os.WriteFile(filepath.Join(e.dir, "build", "app.bin"), []byte("x"), 0o644)
	e.git("switch", "-q", "branchmem")
	if top := e.git("ls-files"); !strings.Contains(top, "README.md") || !strings.Contains(top, "notes/main.md") {
		t.Fatalf("notes branch checkout: %q", top)
	}
	// still on disk, but not in git status
	if st := e.git("status", "--porcelain"); st != "" {
		t.Fatalf("leftover files show as changes on the notes branch: %q", st)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "build", "app.bin")); err != nil {
		t.Fatal("leftover file should be untouched")
	}
	list := e.bm("view")
	mustNotContain(t, list, "branchmem")
	mustContain(t, e.bmFail("note", "x"), "✗ You're on the branchmem notes branch. Switch back to your code first: git switch -")
	if _, err := os.Stat(filepath.Join(e.dir, ".git", "branchmem", "notes", "branchmem.md")); err == nil {
		t.Fatal("the notes branch got a memory of its own")
	}
	e.git("switch", "-q", "-")
	mustContain(t, e.bm("note", "back on main"), "✓ Note added to main")

	// with the notes branch checked out in another worktree bm must not move
	// it, and has to catch up once that's gone
	wt := filepath.Join(e.home, "notes-checkout")
	e.git("worktree", "add", "-q", wt, "branchmem")
	tip := e.git("rev-parse", "branchmem")
	// not the whole path, git spells it differently than Go on macOS
	// (/private/var) and on Windows (long names, forward slashes)
	out := e.bm("note", "while it is checked out")
	mustContain(t, out, "The branchmem branch is checked out in ")
	mustContain(t, out, "notes-checkout, so it gets committed there")
	if e.git("rev-parse", "branchmem") != tip {
		t.Fatal("bm moved the notes branch while it was checked out")
	}
	if st := e.git("-C", wt, "status", "--porcelain"); st != "" {
		t.Fatalf("the notes checkout looks changed: %q", st)
	}
	e.git("worktree", "remove", wt)
	e.bm("note", "after it was put away")
	committed := e.git("show", "branchmem:notes/main.md")
	mustContain(t, committed, "while it is checked out")
	mustContain(t, committed, "after it was put away")
}

// What crashed processes leave behind must not block anything: an index.lock
// from a killed git and a lock file from an older bm.
func TestLeftoverLocks(t *testing.T) {
	e := newEnv(t)
	e.repo("app")
	e.bm("note", "one")
	e.bm("track")
	base := filepath.Join(e.dir, ".git", "branchmem")
	indexLock := filepath.Join(base, "index.lock")
	os.WriteFile(indexLock, nil, 0o644)
	old := time.Now().Add(-time.Minute)
	os.Chtimes(indexLock, old, old)
	os.WriteFile(filepath.Join(base, "lock"), []byte("12345\n"), 0o644)

	start := time.Now()
	out := e.bm("note", "two")
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("bm note took %v", took)
	}
	mustNotContain(t, out, "couldn't commit")
	mustContain(t, e.git("show", "branchmem:notes/main.md"), "two")

	// a fresh index.lock might belong to a git that's still finishing, it
	// gets a moment and is cleared after that
	os.WriteFile(indexLock, nil, 0o644)
	mustNotContain(t, e.bm("note", "three"), "couldn't commit")
	mustContain(t, e.git("show", "branchmem:notes/main.md"), "three")
}
