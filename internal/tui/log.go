package tui

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/blackmammoth/branchmem/internal/diff"
	"github.com/blackmammoth/branchmem/internal/editor"
	"github.com/blackmammoth/branchmem/internal/notes"
	"github.com/blackmammoth/branchmem/internal/store"
)

type statusMsg string
type reloadMsg struct{ status string }
type backMsg struct{}

// logModel is the screen for one branch.
type logModel struct {
	repo       *store.Repo
	branch     string
	reverse    bool
	todos      bool
	fromPicker bool
	ed         *diff.Editor

	all       []*notes.Entry // display order
	shown     []*notes.Entry // after search and the todos filter
	cursor    int
	offset    int
	query     string
	searching bool
	status    string
	busy      bool

	w, h  int
	lines []vline
}

func newLog(r *store.Repo, branch string, opts Options, fromPicker bool, w, h int) *logModel {
	m := &logModel{repo: r, branch: branch, reverse: opts.Reverse, todos: opts.Todos, fromPicker: fromPicker, ed: diff.FindEditor(), w: w, h: h}
	m.load(-1)
	return m
}

// load rereads the file. keepLine puts the cursor back on the same entry.
func (m *logModel) load(keepLine int) {
	d, err := m.repo.Read(m.branch)
	if err != nil {
		m.status = "✗ " + err.Error()
		return
	}
	es := d.Entries()
	if !m.reverse {
		for i, j := 0, len(es)-1; i < j; i, j = i+1, j-1 {
			es[i], es[j] = es[j], es[i]
		}
	}
	m.all = es
	m.filter()
	if keepLine >= 0 {
		for i, e := range m.shown {
			if e.Line == keepLine {
				m.cursor = i
			}
		}
	}
	m.relayout()
}

func (m *logModel) filter() {
	q := strings.ToLower(strings.TrimSpace(m.query))
	m.shown = m.shown[:0]
	for _, e := range m.all {
		if m.todos && e.Kind != notes.Todo {
			continue
		}
		if q == "" || strings.Contains(strings.ToLower(searchText(e)), q) {
			m.shown = append(m.shown, e)
		}
	}
	if m.cursor >= len(m.shown) {
		m.cursor = len(m.shown) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

func searchText(e *notes.Entry) string {
	kind := map[notes.Kind]string{notes.Commit: "commit", notes.Stash: "stash", notes.Image: "image", notes.File: "file", notes.Todo: "todo"}[e.Kind]
	return kind + " " + e.Hash + " " + e.Text
}

func (m *logModel) bodyHeight() int {
	h := m.h - 4 // title, blank, status line, footer
	if h < 1 {
		h = 1
	}
	return h
}

// relayout re-renders and scrolls so the cursor stays on screen.
func (m *logModel) relayout() {
	m.lines = renderLog(m.shown, renderOpts{width: m.w, cursor: m.cursor, gutter: true, showTime: anyTime(m.all)}, time.Now())
	first, last := -1, -1
	for i, l := range m.lines {
		if l.entry == m.cursor {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	bh := m.bodyHeight()
	if first >= 0 {
		// keep the day heading visible too if there's room
		top := first
		if top > 0 && m.lines[top-1].entry == -1 && m.lines[top-1].text != "" {
			top--
		}
		if top < m.offset {
			m.offset = top
		}
		if last >= m.offset+bh {
			m.offset = last - bh + 1
		}
	}
	if max := len(m.lines) - bh; m.offset > max {
		m.offset = max
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

func (m *logModel) selected() *notes.Entry {
	if m.cursor >= 0 && m.cursor < len(m.shown) {
		return m.shown[m.cursor]
	}
	return nil
}

func (m *logModel) move(d int) {
	m.cursor += d
	if m.cursor >= len(m.shown) {
		m.cursor = len(m.shown) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

func (m *logModel) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case statusMsg:
		m.status, m.busy = string(msg), false
	case reloadMsg:
		keep := -1
		if e := m.selected(); e != nil {
			keep = e.Line
		}
		m.load(keep)
		m.status = msg.status
	case tea.MouseMsg:
		return m.mouse(msg)
	case tea.KeyMsg:
		if m.searching {
			return m.searchKey(msg)
		}
		m.status = ""
		switch msg.String() {
		case "ctrl+c", "q":
			return tea.Quit
		case "up", "k":
			m.move(-1)
		case "down", "j":
			m.move(1)
		case "pgup", "ctrl+u":
			m.move(-m.bodyHeight() / 2)
		case "pgdown", "ctrl+d":
			m.move(m.bodyHeight() / 2)
		case "home", "g":
			m.cursor = 0
		case "end", "G":
			m.cursor = len(m.shown) - 1
			m.move(0)
		case "enter":
			return m.open()
		case " ":
			return m.toggle()
		case "/":
			m.searching = true
		case "t":
			m.todos = !m.todos
			m.cursor = 0
			m.filter()
		case "e":
			return m.edit()
		case "esc":
			if m.query != "" {
				m.query = ""
				m.filter()
			} else if m.fromPicker {
				return func() tea.Msg { return backMsg{} }
			} else {
				return tea.Quit
			}
		}
	}
	m.relayout()
	return nil
}

func (m *logModel) searchKey(k tea.KeyMsg) tea.Cmd {
	switch k.Type {
	case tea.KeyCtrlC:
		return tea.Quit
	case tea.KeyEsc:
		m.searching, m.query = false, ""
	case tea.KeyEnter:
		m.searching = false
	case tea.KeyBackspace:
		if r := []rune(m.query); len(r) > 0 {
			m.query = string(r[:len(r)-1])
		}
	case tea.KeyUp:
		m.move(-1)
	case tea.KeyDown:
		m.move(1)
	case tea.KeySpace:
		m.query += " "
	case tea.KeyRunes:
		m.query += string(k.Runes)
	}
	m.filter()
	m.relayout()
	return nil
}

func (m *logModel) mouse(msg tea.MouseMsg) tea.Cmd {
	switch {
	case msg.Button == tea.MouseButtonWheelUp:
		m.move(-1)
	case msg.Button == tea.MouseButtonWheelDown:
		m.move(1)
	case msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress:
		i := msg.Y - 2 + m.offset
		if msg.Y < 2 || msg.Y >= 2+m.bodyHeight() || i < 0 || i >= len(m.lines) {
			return nil
		}
		l := m.lines[i]
		if l.entry < 0 {
			return nil
		}
		m.cursor = l.entry
		m.status = ""
		m.relayout()
		if l.clickA >= 0 && msg.X >= l.clickA && msg.X < l.clickB {
			return m.open()
		}
		return nil
	}
	m.relayout()
	return nil
}

func (m *logModel) open() tea.Cmd {
	e := m.selected()
	if e == nil || m.busy {
		return nil
	}
	switch e.Kind {
	case notes.Commit, notes.Stash:
		t, ok := diff.Resolve(e.Hash)
		if !ok {
			m.status = e.Hash + " no longer exists in this repo."
			return nil
		}
		if m.ed == nil {
			return tea.ExecProcess(diff.PagerCmd(t), func(error) tea.Msg { return statusMsg("") })
		}
		m.status, m.busy = "Opening "+t.Short+" in "+m.ed.Name+"…", true
		r, ed := m.repo, m.ed
		return func() tea.Msg {
			msg, err := diff.Open(r, ed, t)
			if err != nil {
				return statusMsg("✗ " + err.Error())
			}
			return statusMsg(msg)
		}
	case notes.Image, notes.File:
		path := filepath.Join(filepath.Dir(m.repo.File(m.branch)), filepath.FromSlash(e.FilePath()))
		if _, err := os.Stat(path); err != nil {
			m.status = "✗ File not found: " + path
			return nil
		}
		ed := m.ed
		return func() tea.Msg {
			msg, err := diff.OpenFile(path, ed)
			if err != nil {
				return statusMsg("✗ " + err.Error())
			}
			return statusMsg(msg)
		}
	}
	return nil
}

func (m *logModel) toggle() tea.Cmd {
	e := m.selected()
	if e == nil || e.Kind != notes.Todo {
		return nil
	}
	line, done := e.Line, !e.Done
	r, branch := m.repo, m.branch
	return func() tea.Msg {
		err := r.Update(branch, func(d *notes.Doc) bool {
			for _, x := range d.Entries() {
				if x.Line == line && x.Kind == notes.Todo {
					x.Done = done
					x.Changed()
					return true
				}
			}
			return false
		})
		if err != nil {
			return statusMsg("✗ " + err.Error())
		}
		r.Commit("update todo on " + branch)
		return reloadMsg{}
	}
}

func (m *logModel) edit() tea.Cmd {
	file := m.repo.File(m.branch)
	if _, err := os.Stat(file); err != nil {
		os.MkdirAll(filepath.Dir(file), 0o755)
		os.WriteFile(file, []byte(notes.Header(m.branch)+"\n\n"), 0o644)
	}
	r, branch := m.repo, m.branch
	return tea.ExecProcess(editor.Command(file), func(err error) tea.Msg {
		if err != nil {
			return reloadMsg{status: "✗ Couldn't start your editor: " + err.Error()}
		}
		r.Commit("edit notes on " + branch)
		return reloadMsg{}
	})
}

func (m *logModel) view() string {
	var b strings.Builder
	title := " " + sBold.Render(m.branch)
	if m.todos {
		title += sAccent.Render("  todos only")
	}
	right := sDim.Render(summary(m.all))
	gap := m.w - width(title) - width(right) - 1
	if gap < 2 {
		gap = 2
	}
	b.WriteString(title + strings.Repeat(" ", gap) + right + "\n\n")

	bh := m.bodyHeight()
	n := 0
	if len(m.all) == 0 {
		b.WriteString("   " + sDim.Render(`No notes yet. Add one: bm note "your thought"`) + "\n")
		n++
	} else if len(m.shown) == 0 && m.query != "" {
		b.WriteString("   " + sDim.Render(`No entries match "`+m.query+`".`) + "\n")
		n++
	} else if len(m.shown) == 0 {
		b.WriteString("   " + sDim.Render(`No todos on this branch. Add one: bm todo "what's left"`) + "\n")
		n++
	}
	for i := m.offset; i < len(m.lines) && n < bh; i++ {
		b.WriteString(m.lines[i].text + "\n")
		n++
	}
	for ; n < bh; n++ {
		b.WriteString("\n")
	}

	switch {
	case m.searching:
		b.WriteString(" " + sAccent.Render("/") + " " + m.query + sAccent.Render("▌") + "\n")
	case m.status != "":
		b.WriteString(" " + statusStyle(m.status).Render(m.status) + "\n")
	default:
		b.WriteString("\n")
	}
	b.WriteString(" " + m.footer())
	return b.String()
}

func statusStyle(s string) lipgloss.Style {
	if strings.HasPrefix(s, "✗") {
		return sRed
	}
	return sGreen
}

func keyHelp(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, sBold.Render(pairs[i])+" "+sDim.Render(pairs[i+1]))
	}
	return strings.Join(parts, sDim.Render(" · "))
}

func (m *logModel) footer() string {
	if m.searching {
		return keyHelp("enter", "keep search", "esc", "clear search")
	}
	var k []string
	if e := m.selected(); e != nil {
		switch e.Kind {
		case notes.Commit, notes.Stash:
			if m.ed != nil {
				k = append(k, "enter", "open diff")
			} else {
				k = append(k, "enter", "show diff")
			}
		case notes.Image, notes.File:
			k = append(k, "enter", "open file")
		case notes.Todo:
			if e.Done {
				k = append(k, "space", "undo")
			} else {
				k = append(k, "space", "done")
			}
		}
	}
	if m.todos {
		k = append(k, "t", "show all")
	} else {
		k = append(k, "t", "todos")
	}
	k = append(k, "/", "search", "e", "edit")
	switch {
	case m.query != "":
		k = append(k, "esc", "clear search")
	case m.fromPicker:
		k = append(k, "esc", "back")
	default:
		k = append(k, "esc", "quit")
	}
	return keyHelp(k...)
}
