// Package tui is the "bm view" viewer.
package tui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"

	"github.com/blackmammoth/branchmem/internal/notes"
	"github.com/blackmammoth/branchmem/internal/store"
)

type Options struct {
	Reverse bool // oldest first
	Todos   bool // only todos
}

type app struct {
	repo   *store.Repo
	name   string
	opts   Options
	picker *pickerModel
	log    *logModel
	w, h   int
}

func (a *app) Init() tea.Cmd { return nil }

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if ws, ok := msg.(tea.WindowSizeMsg); ok {
		a.w, a.h = ws.Width, ws.Height
		if a.picker != nil {
			a.picker.update(ws)
		}
		if a.log != nil {
			a.log.update(ws)
		}
		return a, nil
	}
	switch msg := msg.(type) {
	case openMsg:
		a.log = newLog(a.repo, msg.branch, a.opts, true, a.w, a.h)
		return a, nil
	case backMsg:
		a.opts.Todos = a.log.todos // remember the todos filter for the next branch
		a.log = nil
		if items, err := a.repo.Branches(); err == nil {
			cur := ""
			if a.picker != nil && len(a.picker.matches) > 0 {
				cur = a.picker.items[a.picker.matches[a.picker.cursor].i].Name
			}
			a.picker.items = items
			a.picker.filter()
			for i, m := range a.picker.matches {
				if items[m.i].Name == cur {
					a.picker.cursor = i
				}
			}
			a.picker.clamp()
		}
		return a, nil
	}
	if a.log != nil {
		return a, a.log.update(msg)
	}
	return a, a.picker.update(msg)
}

func (a *app) View() string {
	if a.log != nil {
		return a.log.view()
	}
	return a.picker.view()
}

func run(a *app) error {
	_, err := tea.NewProgram(a, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}

func size() (int, int) {
	w, h, err := term.GetSize(os.Stdout.Fd())
	if err != nil || w <= 0 {
		return 80, 24
	}
	return w, h
}

func IsTerminal() bool { return term.IsTerminal(os.Stdout.Fd()) }

func Browse(r *store.Repo, repoName string, items []store.BranchInfo, opts Options) error {
	w, h := size()
	return run(&app{repo: r, name: repoName, opts: opts, picker: newPicker(r, repoName, items, w, h), w: w, h: h})
}

// Show skips the branch list and opens one branch.
func Show(r *store.Repo, branch string, opts Options) error {
	w, h := size()
	return run(&app{repo: r, opts: opts, log: newLog(r, branch, opts, false, w, h), w: w, h: h})
}

// PrintLog is the non-interactive output, for --full and pipes.
func PrintLog(out io.Writer, branch string, d *notes.Doc, opts Options) {
	es := d.Entries()
	if opts.Todos {
		es = onlyTodos(es)
	}
	if !opts.Reverse {
		for i, j := 0, len(es)-1; i < j; i, j = i+1, j-1 {
			es[i], es[j] = es[j], es[i]
		}
	}
	w := 0
	if IsTerminal() {
		w, _ = size()
	}
	fmt.Fprintln(out, " "+sBold.Render(branch)+"  "+sDim.Render(summary(es)))
	fmt.Fprintln(out)
	if len(es) == 0 {
		msg := `No notes yet. Add one: bm note "your thought"`
		if opts.Todos {
			msg = `No todos on this branch. Add one: bm todo "what's left"`
		}
		fmt.Fprintln(out, " "+sDim.Render(msg))
		return
	}
	for _, l := range renderLog(es, renderOpts{width: w, cursor: -1, showTime: anyTime(es)}, time.Now()) {
		fmt.Fprintln(out, strings.TrimRight(l.text, " "))
	}
}

func PrintBranches(out io.Writer, items []store.BranchInfo) {
	now := time.Now()
	for _, it := range items {
		var stats []string
		stats = append(stats, strings.Replace(countWord(it.Entries, "entry"), "entrys", "entries", 1))
		if it.OpenTodos > 0 {
			stats = append(stats, countWord(it.OpenTodos, "todo"))
		}
		if it.Entries > 0 {
			stats = append(stats, ago(it.Updated, now))
		}
		tag := ""
		if it.Current {
			tag = " (current)"
		} else if it.Deleted {
			tag = " (deleted)"
		}
		fmt.Fprintf(out, "%s%s\t%s\n", it.Name, tag, strings.Join(stats, " · "))
	}
}

func onlyTodos(es []*notes.Entry) []*notes.Entry {
	var out []*notes.Entry
	for _, e := range es {
		if e.Kind == notes.Todo {
			out = append(out, e)
		}
	}
	return out
}
