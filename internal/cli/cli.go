// Package cli has the bm commands.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/blackmammoth/branchmem/internal/clip"
	"github.com/blackmammoth/branchmem/internal/editor"
	"github.com/blackmammoth/branchmem/internal/git"
	"github.com/blackmammoth/branchmem/internal/hooks"
	"github.com/blackmammoth/branchmem/internal/notes"
	"github.com/blackmammoth/branchmem/internal/skill"
	"github.com/blackmammoth/branchmem/internal/store"
	"github.com/blackmammoth/branchmem/internal/tui"
)

// Version is set with -ldflags at build time, see the Makefile.
var Version = "dev"

const usage = `bm - a memory for every git branch

  bm note "text"                 add a note (no text opens your editor)
  bm todo "text"                 add a todo
  bm attach <file> ["caption"]   attach an image or file (--clipboard: a screenshot)
  bm view [branch]               browse notes (--todos only todos, --full prints all)
  bm search "words" [--all]      find notes in every branch (--all: every repo)
  bm pr [--update]               this branch's decision log for its pull request
  bm context [branch]            this branch's memory as plain text, for AI agents

  bm config date on|off          include dates in new entries (default: on)
  bm track | untrack             share notes through a "branchmem" git branch
  bm skill add | remove          teach AI coding agents to read and add notes
  bm uninstall [--delete-notes]  remove bm's git hooks from this repo

Commits and stashes are added automatically.
`

// userError is printed as it is. Other errors get tidied up a little first.
type userError struct{ msg string }

func (e userError) Error() string { return e.msg }

func fail(format string, a ...any) error { return userError{fmt.Sprintf(format, a...)} }

// Execute returns the exit code.
func Execute() int {
	root := newRoot(os.Stdout)
	if err := root.Execute(); err != nil {
		msg := err.Error()
		var ue userError
		if !errors.As(err, &ue) {
			msg = strings.TrimSuffix(msg, ".")
			if len(msg) > 0 {
				msg = strings.ToUpper(msg[:1]) + msg[1:] + "."
			}
		}
		fmt.Fprintln(os.Stderr, "✗ "+msg)
		return 1
	}
	return 0
}

func newRoot(out io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:           "bm",
		Short:         "a memory for every git branch",
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fail("Unknown command %q. Run bm to see all commands.", args[0])
			}
			fmt.Fprint(out, usage)
			return nil
		},
	}
	root.SetOut(out)
	root.SetHelpFunc(func(*cobra.Command, []string) { fmt.Fprint(out, usage) })
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return fail("%s. Run bm to see all commands.", strings.TrimSuffix(err.Error(), "."))
	})
	root.CompletionOptions.HiddenDefaultCmd = true
	root.AddCommand(
		noteCmd(out), todoCmd(out), attachCmd(out), viewCmd(out), searchCmd(out), prCmd(out), contextCmd(out), mcpCmd(),
		configCmd(out), trackCmd(out), untrackCmd(out), skillCmd(out), uninstallCmd(out), hookCmd(),
	)
	return root
}

type session struct {
	repo    *store.Repo
	notices []string
}

// open is what most commands start with. It also installs the hooks the
// first time and merges in notes that arrived with a fetch.
func open() (*session, error) {
	r, err := store.Open()
	if err != nil {
		return nil, fail("%s", store.ErrNotRepo.Error())
	}
	s := &session{repo: r}
	r.Register()
	res, err := hooks.Ensure(r)
	if err == nil {
		if res.Installed {
			s.notices = append(s.notices, "Commits and stashes in this repo will now be added automatically.")
		}
		if len(res.Manual) > 0 {
			s.notices = append(s.notices, manualHooks(res))
		}
	}
	if cur, err := r.Current(); err == nil {
		r.FollowRename(cur)
		if r.Start(cur) {
			r.Commit("start notes on " + cur)
		}
	}
	if r.Tracked() {
		r.Sync()
	} else if len(r.RemoteNotes()) > 0 && !r.Marker("hint-track") {
		r.SetMarker("hint-track")
		s.notices = append(s.notices, "This repo has shared notes. Run bm track to use them.")
	}
	return s, nil
}

func manualHooks(res hooks.Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "This repo's hooks live in %s, which bm doesn't edit.\n", res.ManualDir)
	b.WriteString("  To log commits and stashes, add this line to each of these hooks:\n")
	for _, n := range res.Manual {
		fmt.Fprintf(&b, "    %-22s branchmem hook %s \"$@\"\n", n+":", n)
	}
	return strings.TrimRight(b.String(), "\n")
}

func (s *session) done(out io.Writer, line string) {
	fmt.Fprintln(out, "✓ "+line)
	for _, n := range s.notices {
		fmt.Fprintln(out, "  "+n)
	}
}

func (s *session) printNotices(out io.Writer) {
	for _, n := range s.notices {
		fmt.Fprintln(out, n)
	}
}

func (s *session) branch() (string, error) {
	b, err := s.repo.Current()
	if err != nil {
		return "", fail("%s", err.Error())
	}
	return b, nil
}

func (s *session) add(e *notes.Entry) (string, error) { return s.addAs(e, false) }

// addAs lets the mcp server force the AI mark. Everything else goes by LLM=1.
func (s *session) addAs(e *notes.Entry, ai bool) (string, error) {
	b, err := s.branch()
	if err != nil {
		return "", err
	}
	e.AI = ai || store.FromAI()
	if err := s.repo.Append(b, e); err != nil {
		return "", err
	}
	if err := s.repo.Commit(kindWord(e.Kind) + " on " + b); err != nil {
		s.notices = append(s.notices, "Saved, but couldn't commit it to the branchmem branch: "+git.Short(err))
	} else if wt := store.NotesBranchCheckout(); wt != "" && s.repo.Tracked() {
		s.notices = append(s.notices, "Saved. The branchmem branch is checked out in "+wt+", so it gets committed there once you switch that back.")
	}
	return b, nil
}

func kindWord(k notes.Kind) string {
	switch k {
	case notes.Todo:
		return "todo"
	case notes.Image, notes.File:
		return "attachment"
	}
	return "note"
}

func noteCmd(out io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:                   `note "text"`,
		Short:                 "add a note",
		DisableFlagsInUseLine: true,
		DisableFlagParsing:    true,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := open()
			if err != nil {
				return err
			}
			text := strings.TrimSpace(strings.Join(args, " "))
			if text == "" {
				if _, err := s.branch(); err != nil {
					return err
				}
				if text, err = fromEditor(s.repo); err != nil {
					return err
				}
				if text == "" {
					fmt.Fprintln(out, "Nothing added (the note was empty).")
					return nil
				}
			}
			b, err := s.add(store.NewEntry(notes.Note, text))
			if err != nil {
				return err
			}
			s.done(out, "Note added to "+b)
			return nil
		},
	}
}

const editorHint = "\n# Write your note above. Lines starting with # are ignored.\n"

// fromEditor works like git commit without -m.
func fromEditor(r *store.Repo) (string, error) {
	if err := os.MkdirAll(r.Base, 0o755); err != nil {
		return "", err
	}
	file := filepath.Join(r.Base, "NOTE_EDITMSG")
	if err := os.WriteFile(file, []byte(editorHint), 0o644); err != nil {
		return "", err
	}
	defer os.Remove(file)
	cmd := editor.Command(file)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fail("Couldn't run your editor: %v", err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	var keep []string
	for _, l := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(l, "#") {
			keep = append(keep, strings.TrimRight(l, " \t"))
		}
	}
	return strings.TrimSpace(strings.Join(keep, "\n")), nil
}

func todoCmd(out io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:                `todo "text"`,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			text := strings.TrimSpace(strings.Join(args, " "))
			if text == "" {
				return fail(`Write the todo in quotes: bm todo "check migration rollback"`)
			}
			s, err := open()
			if err != nil {
				return err
			}
			b, err := s.add(store.NewEntry(notes.Todo, text))
			if err != nil {
				return err
			}
			s.done(out, "Todo added to "+b)
			return nil
		},
	}
}

var imageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
	".svg": true, ".bmp": true, ".avif": true, ".ico": true, ".tif": true, ".tiff": true,
}

func attachCmd(out io.Writer) *cobra.Command {
	var fromClipboard bool
	c := &cobra.Command{
		Use:  `attach <file> ["caption"]`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var src, caption string
			if fromClipboard {
				caption = strings.TrimSpace(strings.Join(args, " "))
			} else {
				if len(args) == 0 {
					return fail("Name the file to attach: bm attach screenshot.png (or bm attach --clipboard)")
				}
				src = args[0]
				caption = strings.TrimSpace(strings.Join(args[1:], " "))
				fi, err := os.Stat(src)
				if err != nil {
					return fail("File not found: %s", src)
				}
				if fi.IsDir() {
					return fail("%s is a folder. Attach a file instead.", src)
				}
			}
			s, err := open()
			if err != nil {
				return err
			}
			b, err := s.branch()
			if err != nil {
				return err
			}
			base := "screenshot.png"
			if !fromClipboard {
				base = filepath.Base(src)
			}
			dir := s.repo.AssetsDir(b)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			dst := uniquePath(filepath.Join(dir, assetName(base, time.Now())))
			if fromClipboard {
				if err := clip.SaveImage(dst); err != nil {
					return fail("%s", err.Error())
				}
			} else if err := copyFile(src, dst); err != nil {
				return err
			}
			kind := notes.File
			if imageExts[strings.ToLower(filepath.Ext(base))] {
				kind = notes.Image
			}
			if caption == "" {
				caption = base
				if fromClipboard {
					caption = "screenshot"
				}
			}
			e := store.NewEntry(kind, caption)
			e.Target = s.repo.AssetLink(b, filepath.Base(dst))
			if _, err := s.add(e); err != nil {
				os.Remove(dst)
				return err
			}
			if fromClipboard {
				s.done(out, "Attached the clipboard image to "+b)
			} else {
				s.done(out, "Attached "+base+" to "+b)
			}
			return nil
		},
	}
	c.Flags().BoolVarP(&fromClipboard, "clipboard", "c", false, "attach the image on the clipboard")
	return c
}

// assetName puts a timestamp in front and swaps out characters that cause
// trouble in links or on Windows.
func assetName(base string, now time.Time) string {
	var b strings.Builder
	for _, r := range base {
		switch {
		case r < 0x20 || strings.ContainsRune(` <>:"/\|?*%#()[]`+"`", r):
			b.WriteRune('-')
		default:
			b.WriteRune(r)
		}
	}
	name := strings.Trim(b.String(), "-. ")
	if name == "" {
		name = "file"
	}
	return now.Format("2006-01-02-1504") + "-" + name
}

func uniquePath(p string) string {
	if _, err := os.Stat(p); err != nil {
		return p
	}
	ext := filepath.Ext(p)
	stem := strings.TrimSuffix(p, ext)
	for i := 2; ; i++ {
		c := fmt.Sprintf("%s-%d%s", stem, i, ext)
		if _, err := os.Stat(c); err != nil {
			return c
		}
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	o, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(o, in); err != nil {
		o.Close()
		os.Remove(dst)
		return err
	}
	return o.Close()
}

func viewCmd(out io.Writer) *cobra.Command {
	var full, reverse, todos, asJSON bool
	c := &cobra.Command{
		Use:  "view [branch]",
		Args: cobra.MaximumNArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			r, err := store.Open()
			if err != nil || len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			items, _ := r.Branches()
			var names []string
			for _, it := range items {
				names = append(names, it.Name)
			}
			return names, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := open()
			if err != nil {
				return err
			}
			r := s.repo
			opts := tui.Options{Reverse: reverse, Todos: todos}
			interactive := tui.IsTerminal() && !full
			if len(args) == 1 {
				b := strings.TrimPrefix(args[0], "refs/heads/")
				if !r.Exists(b) && !r.LocalBranches()[b] {
					return fail(`No notes for %q. Run bm view to see all branches.`, b)
				}
				if asJSON {
					d, err := r.Read(b)
					if err != nil {
						return err
					}
					return branchJSON(out, r, b, d)
				}
				s.printNotices(os.Stderr)
				if !interactive {
					d, err := r.Read(b)
					if err != nil {
						return err
					}
					tui.PrintLog(out, b, d, opts)
					return nil
				}
				return tui.Show(r, b, opts)
			}
			items, err := r.Branches()
			if err != nil {
				return err
			}
			if asJSON {
				return branchesJSON(out, r, items)
			}
			s.printNotices(os.Stderr)
			total := 0
			for _, it := range items {
				total += it.Entries
			}
			if total == 0 {
				fmt.Fprintln(out, `No notes yet. Add one: bm note "your thought"`)
				return nil
			}
			if full {
				for i, it := range items {
					if it.Entries == 0 || (todos && !hasTodos(r, it.Name)) {
						continue
					}
					if i > 0 {
						fmt.Fprintln(out)
					}
					d, err := r.Read(it.Name)
					if err != nil {
						return err
					}
					tui.PrintLog(out, it.Name, d, opts)
				}
				return nil
			}
			if !interactive {
				tui.PrintBranches(out, items)
				return nil
			}
			return tui.Browse(r, repoName(r), items, opts)
		},
	}
	c.Flags().BoolVarP(&full, "full", "f", false, "print everything")
	c.Flags().BoolVarP(&reverse, "reverse", "r", false, "oldest first")
	c.Flags().BoolVarP(&todos, "todos", "t", false, "only todos")
	c.Flags().BoolVar(&asJSON, "json", false, "machine-readable output for editors and scripts")
	return c
}

func repoName(r *store.Repo) string {
	if top, err := git.Run("rev-parse", "--show-toplevel"); err == nil && top != "" {
		return filepath.Base(filepath.FromSlash(top))
	}
	name := filepath.Base(r.CommonDir)
	if name == ".git" {
		name = filepath.Base(filepath.Dir(r.CommonDir))
	}
	return strings.TrimSuffix(name, ".git")
}

func configCmd(out io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:  "config date on|off",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 2 || args[0] != "date" {
				return fail("Usage: bm config date on|off")
			}
			var on bool
			switch strings.ToLower(args[1]) {
			case "on", "true", "yes":
				on = true
			case "off", "false", "no":
			default:
				return fail("Use on or off: bm config date off")
			}
			if _, err := git.Run("config", "--global", "--type=bool", "branchmem.date", fmt.Sprint(on)); err != nil {
				return err
			}
			if on {
				fmt.Fprintln(out, "✓ New entries will include dates.")
			} else {
				fmt.Fprintln(out, "✓ New entries won't include dates.")
			}
			return nil
		},
	}
}

func trackCmd(out io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:  "track",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := open()
			if err != nil {
				return err
			}
			if err := s.repo.Track(); err != nil {
				return err
			}
			s.notices = dropNotice(s.notices, "This repo has shared notes")
			s.done(out, `Notes are now tracked in the notes/ folder of the "branchmem" branch.`+
				"\n  They're pushed whenever you git push, and the branch's README lists every branch's notes.")
			return nil
		},
	}
}

func dropNotice(ns []string, prefix string) []string {
	var keep []string
	for _, n := range ns {
		if !strings.HasPrefix(n, prefix) {
			keep = append(keep, n)
		}
	}
	return keep
}

func untrackCmd(out io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:  "untrack",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := store.Open()
			if err != nil {
				return fail("%s", store.ErrNotRepo.Error())
			}
			if !r.Tracked() {
				fmt.Fprintln(out, "Notes aren't tracked in this repo. Nothing to do.")
				return nil
			}
			if err := r.Commit("untrack notes"); err != nil {
				return err
			}
			if err := r.SetTracked(false); err != nil {
				return err
			}
			fmt.Fprintln(out, "✓ Notes are no longer tracked. Your notes stay in this repo.")
			if r.HasNotesBranch() {
				fmt.Fprintln(out, `  The "branchmem" branch was kept. To delete it: git branch -D branchmem && git push origin --delete branchmem`)
			}
			return nil
		},
	}
}

func skillCmd(out io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:  "skill add|remove",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return fail("Usage: bm skill add | bm skill remove")
			}
			switch args[0] {
			case "add":
				locs, rules, err := skill.Add()
				if err != nil {
					return err
				}
				fmt.Fprintln(out, "✓ AI coding agents will now read this branch's memory and note their decisions with bm.")
				for _, l := range locs {
					fmt.Fprintf(out, "  %s: %s\n", l.Agents, l.Dir)
				}
				fmt.Fprintln(out, "  Instructions that load in every session were added to:")
				for _, l := range rules {
					fmt.Fprintf(out, "    %s: %s\n", l.Agents, l.Dir)
				}
				fmt.Fprintln(out, "  Start a new agent session to pick it up.")
			case "remove":
				if !skill.Installed() {
					fmt.Fprintln(out, "The skill isn't installed. Nothing to remove.")
					return nil
				}
				if err := skill.Remove(); err != nil {
					return err
				}
				fmt.Fprintln(out, "✓ Skill and instructions removed.")
			default:
				return fail("Usage: bm skill add | bm skill remove")
			}
			return nil
		},
	}
}

func uninstallCmd(out io.Writer) *cobra.Command {
	var deleteNotes bool
	c := &cobra.Command{
		Use:  "uninstall [--delete-notes]",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := store.Open()
			if err != nil {
				return fail("%s", store.ErrNotRepo.Error())
			}
			if err := hooks.Uninstall(); err != nil {
				return err
			}
			fmt.Fprintln(out, "✓ Removed branchmem's git hooks from this repo.")
			if !deleteNotes {
				fmt.Fprintf(out, "  Your notes are still in %s. To delete them too: bm uninstall --delete-notes\n", r.Base)
				fmt.Fprintln(out, "  Running bm in this repo again reinstalls the hooks.")
				return nil
			}
			git.Run("update-ref", "-d", store.KeepRef)
			if err := os.RemoveAll(r.Base); err != nil {
				return err
			}
			fmt.Fprintln(out, "✓ Deleted this repo's notes.")
			if r.HasNotesBranch() {
				fmt.Fprintln(out, `  The "branchmem" branch was kept. To delete it: git branch -D branchmem && git push origin --delete branchmem`)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&deleteNotes, "delete-notes", false, "also delete this repo's notes")
	return c
}

// hookCmd is what the git hooks call. Always exits 0.
func hookCmd() *cobra.Command {
	return &cobra.Command{
		Use:                "hook <name>",
		Hidden:             true,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return nil
			}
			hooks.Handle(args[0], args[1:], os.Stdin)
			return nil
		},
	}
}

func hasTodos(r *store.Repo, branch string) bool {
	d, err := r.Read(branch)
	if err != nil {
		return false
	}
	for _, e := range d.Entries() {
		if e.Kind == notes.Todo {
			return true
		}
	}
	return false
}
