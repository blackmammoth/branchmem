package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/blackmammoth/branchmem/internal/tui"
)

// The first screen only names the commands. Flags and examples are in the
// help of each command, so this one stays short enough to read in one go.
const usage = `bm - a memory for every git branch

Write
  bm note "text"        add a note (no text: opens your editor)
  bm todo "text"        add a todo
  bm attach <file>      attach an image or a file

Read
  bm view               browse the notes, branch by branch
  bm search "words"     find a note in any branch
  bm pr                 this branch's notes as a pull request description

AI agents
  bm skill add          have your coding agents read and write notes
  bm context            this branch's notes as plain text, for a prompt

Settings
  bm track              share the notes with your team through git
  bm config             dates in new entries, on or off
  bm uninstall          take bm out of this repo

Commits and stashes are logged on their own.
More about a command: bm <command> -h
`

var help = map[string]string{
	"note": `bm note - add a note to the branch you're on

  bm note "text"        add it right away
  bm note               write it in your editor

A good note says why: what you tried, what you dropped, what you decided.
  bm note "Tried SKIP LOCKED first, it starved workers under load"
`,
	"todo": `bm todo - add a todo to the branch you're on

  bm todo "text"

Tick it off later in bm view, with space.
  bm todo "check the migration rollback"
`,
	"attach": `bm attach - attach an image or a file to the branch you're on

  bm attach <file>              copy the file next to the notes and link it
  bm attach <file> "caption"    the same, with a caption
  bm attach --clipboard         the image on your clipboard, like a screenshot
  bm attach -c "caption"
`,
	"view": `bm view - read the notes

  bm view               pick a branch, then browse its notes
  bm view <branch>      go straight to one branch

  -t, --todos           only todos
  -r, --reverse         oldest first
  -f, --full            print everything instead of browsing
      --json            for scripts and editors

While browsing: enter opens a commit's diff or a file, space ticks a todo,
/ searches, t shows only todos, e edits the notes file, esc goes back.
`,
	"search": `bm search - find a note

  bm search "words"          in every branch of this repo
  bm search --all "words"    in every repo you've used bm in
`,
	"pr": `bm pr - this branch's notes, written up for its pull request

  bm pr                 print them as markdown
  bm pr --update        put them in the pull request's description (needs gh)
  bm pr <branch>        for another branch
`,
	"context": `bm context - a branch's notes as plain text, for AI agents

  bm context            the branch you're on, latest entries
  bm context <branch>   another branch
  bm context --all      every entry

Paste it into a prompt, or let agents run it themselves: bm skill add
`,
	"skill": `bm skill - let AI coding agents read and write notes

  bm skill              is it set up?
  bm skill add          set it up
  bm skill remove       undo it

Works with Claude Code, Codex, Cursor, Gemini CLI, GitHub Copilot and
OpenCode. They read a branch's notes before they start, and note what they
decide as they go. Their notes are marked ✨.
`,
	"track": `bm track - share the notes with your team

  bm track              keep the notes in a "branchmem" git branch
  bm untrack            stop doing that

Tracked notes go along with your normal git push and fetch. Without
tracking they stay in this clone, inside .git.
`,
	"config": `bm config - settings

  bm config             show them
  bm config date off    leave the date out of new entries
  bm config date on     put it back (that's the default)
`,
	"uninstall": `bm uninstall - take bm out of this repo

  bm uninstall                   remove bm's git hooks, keep the notes
  bm uninstall --delete-notes    remove the notes as well
`,
}

func init() { help["untrack"] = help["track"] }

// printHelp bolds the title and the section names when it goes to a
// terminal. The escape codes are written by hand: the styling library asks
// the terminal for its background colour first, and a help screen shouldn't
// need a round trip for that.
func printHelp(out io.Writer, text string) {
	if out != io.Writer(os.Stdout) || !tui.IsTerminal() || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		fmt.Fprint(out, text)
		return
	}
	bold := func(s string) string { return "\x1b[1m" + s + "\x1b[0m" }
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		switch {
		case i == 0:
			if name, rest, ok := strings.Cut(l, " - "); ok {
				lines[i] = bold(name) + " - " + rest
			}
		case text == usage && l != "" && !strings.HasPrefix(l, " ") && !strings.ContainsAny(l, ".:"):
			lines[i] = bold(l) // Write, Read, ...
		}
	}
	fmt.Fprint(out, strings.Join(lines, "\n"))
}

func helpFunc(out io.Writer) func(*cobra.Command, []string) {
	return func(cmd *cobra.Command, _ []string) {
		if text, ok := help[cmd.Name()]; ok {
			printHelp(out, text)
			return
		}
		printHelp(out, usage)
	}
}

// wantsHelp is for the commands that take their text as it comes and don't
// parse flags. Nobody means to save "--help" as a note.
func wantsHelp(args []string) bool {
	return len(args) == 1 && (args[0] == "--help" || args[0] == "-h")
}

// atMost replaces cobra's "accepts at most 1 arg(s), received 2".
func atMost(n int, what string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) <= n {
			return nil
		}
		if n == 0 {
			return fail("bm %s takes nothing after it. See: bm %s -h", cmd.Name(), cmd.Name())
		}
		return fail("bm %s takes only one %s. See: bm %s -h", cmd.Name(), what, cmd.Name())
	}
}

func unknownCommand(root *cobra.Command, name string) error {
	if s := root.SuggestionsFor(name); len(s) > 0 {
		return fail("Unknown command %q. Did you mean bm %s?", name, s[0])
	}
	return fail("Unknown command %q. Run bm to see all commands.", name)
}

func flagError(cmd *cobra.Command, err error) error {
	msg := strings.TrimSuffix(err.Error(), ".")
	if len(msg) > 0 {
		msg = strings.ToUpper(msg[:1]) + msg[1:]
	}
	if cmd.HasParent() {
		return fail("%s. See: bm %s -h", msg, cmd.Name())
	}
	return fail("%s. Run bm to see all commands.", msg)
}
