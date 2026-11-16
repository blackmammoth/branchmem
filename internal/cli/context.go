package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/blackmammoth/branchmem/internal/notes"
	"github.com/blackmammoth/branchmem/internal/store"
)

// ContextLimit is how many entries "bm context" prints without --all.
const ContextLimit = 60

func contextCmd(out io.Writer) *cobra.Command {
	var all bool
	c := &cobra.Command{
		Use:  "context [branch]",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := open()
			if err != nil {
				return err
			}
			b := ""
			if len(args) == 1 {
				b = strings.TrimPrefix(args[0], "refs/heads/")
			} else if b, err = s.branch(); err != nil {
				return err
			}
			limit := ContextLimit
			if all {
				limit = 0
			}
			fmt.Fprint(out, memoryText(s.repo, b, limit))
			return nil
		},
	}
	c.Flags().BoolVarP(&all, "all", "a", false, "include every entry, not just the latest")
	return c
}

// memoryText is what agents get to read. Open todos first, then the
// history from oldest to newest.
func memoryText(r *store.Repo, branch string, limit int) string {
	d, ok := r.ReadShared(branch)
	var es []*notes.Entry
	if ok {
		es = d.Entries()
	}
	var b strings.Builder
	if len(es) == 0 {
		fmt.Fprintf(&b, "Branch %s has no memory yet: nothing has been noted, committed or stashed on it.\n", branch)
		return b.String()
	}
	fmt.Fprintf(&b, "Memory of git branch %s: what was tried, decided and abandoned.\n", branch)
	var todos []string
	for _, e := range es {
		if e.Kind == notes.Todo && !e.Done {
			todos = append(todos, oneLine(e.Text))
		}
	}
	if len(todos) > 0 {
		b.WriteString("\nOpen todos:\n")
		for _, t := range todos {
			b.WriteString("- " + t + "\n")
		}
	}
	shown := es
	if limit > 0 && len(es) > limit {
		shown = es[len(es)-limit:]
		fmt.Fprintf(&b, "\nHistory, oldest first (latest %d of %d entries; bm context --all shows every one):\n", limit, len(es))
	} else {
		b.WriteString("\nHistory, oldest first:\n")
	}
	for _, e := range shown {
		b.WriteString("- " + contextLine(e) + "\n")
	}
	return b.String()
}

func contextLine(e *notes.Entry) string {
	var p strings.Builder
	if e.HasTime() {
		p.WriteString(e.Time.Format("Jan 2, 3:04 pm") + ": ")
	}
	if e.AI {
		p.WriteString("(agent) ")
	}
	text := strings.ReplaceAll(e.Text, "\n", "\n  ")
	switch e.Kind {
	case notes.Commit:
		p.WriteString("commit " + e.Hash + " \"" + text + "\"")
	case notes.Stash:
		p.WriteString("stashed " + e.Hash + ": " + text)
	case notes.Todo:
		if e.Done {
			p.WriteString("todo (done): " + text)
		} else {
			p.WriteString("todo: " + text)
		}
	case notes.Image:
		p.WriteString("screenshot: " + text)
	case notes.File:
		p.WriteString("attached file: " + text)
	default:
		p.WriteString(text)
	}
	return p.String()
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
