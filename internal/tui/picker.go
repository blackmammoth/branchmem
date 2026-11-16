package tui

import (
	"sort"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/blackmammoth/branchmem/internal/store"
)

type openMsg struct{ branch string }

// pickerModel is the branch list. Typing filters right away, like fzf.
type pickerModel struct {
	repo    *store.Repo
	name    string // repo name
	items   []store.BranchInfo
	query   string
	matches []match
	cursor  int
	offset  int
	w, h    int
}

type match struct {
	i   int
	pos map[int]bool
	sc  int
}

func newPicker(r *store.Repo, name string, items []store.BranchInfo, w, h int) *pickerModel {
	p := &pickerModel{repo: r, name: name, items: items, w: w, h: h}
	p.filter()
	return p
}

func (p *pickerModel) filter() {
	p.matches = p.matches[:0]
	for i, it := range p.items {
		if sc, pos, ok := fuzzy(p.query, it.Name); ok {
			p.matches = append(p.matches, match{i, pos, sc})
		}
	}
	if p.query != "" {
		sort.SliceStable(p.matches, func(a, b int) bool { return p.matches[a].sc > p.matches[b].sc })
	}
	p.cursor, p.offset = 0, 0
}

// fuzzy is a case-insensitive subsequence match with a score.
func fuzzy(q, s string) (int, map[int]bool, bool) {
	pos := map[int]bool{}
	if q == "" {
		return 0, pos, true
	}
	qr := []rune(strings.ToLower(q))
	sr := []rune(s)
	lower := make([]rune, len(sr))
	for i, r := range sr {
		lower[i] = unicode.ToLower(r)
	}
	// A plain substring beats scattered letters, and one at the start of a
	// word beats one in the middle.
	at, atWord := -1, false
	for i := 0; i+len(qr) <= len(lower); i++ {
		if string(lower[i:i+len(qr)]) != string(qr) {
			continue
		}
		word := i == 0 || strings.ContainsRune("/-_. ", lower[i-1])
		if at < 0 || (word && !atWord) {
			at, atWord = i, word
		}
		if word {
			break
		}
	}
	if at >= 0 {
		for k := range qr {
			pos[at+k] = true
		}
		score := 1000 + 10*len(qr)
		if atWord {
			score += 500
		}
		return score*100 - len(sr), pos, true
	}
	score, qi, prev := 0, 0, -2
	for i, r := range sr {
		if qi < len(qr) && unicode.ToLower(r) == qr[qi] {
			pos[i] = true
			score += 1
			if prev == i-1 {
				score += 5
			}
			if i == 0 || strings.ContainsRune("/-_. ", sr[i-1]) {
				score += 3
			}
			prev = i
			qi++
		}
	}
	if qi < len(qr) {
		return 0, nil, false
	}
	return score*100 - len(sr), pos, true
}

func (p *pickerModel) bodyHeight() int {
	h := p.h - 6 // title, blank, input, blank, blank, footer
	if h < 1 {
		h = 1
	}
	return h
}

func (p *pickerModel) clamp() {
	if p.cursor >= len(p.matches) {
		p.cursor = len(p.matches) - 1
	}
	if p.cursor < 0 {
		p.cursor = 0
	}
	bh := p.bodyHeight()
	if p.cursor < p.offset {
		p.offset = p.cursor
	}
	if p.cursor >= p.offset+bh {
		p.offset = p.cursor - bh + 1
	}
}

func (p *pickerModel) chosen() tea.Cmd {
	if len(p.matches) == 0 {
		return nil
	}
	b := p.items[p.matches[p.cursor].i].Name
	return func() tea.Msg { return openMsg{b} }
}

func (p *pickerModel) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.w, p.h = msg.Width, msg.Height
	case tea.MouseMsg:
		switch {
		case msg.Button == tea.MouseButtonWheelUp:
			p.cursor--
		case msg.Button == tea.MouseButtonWheelDown:
			p.cursor++
		case msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress:
			i := msg.Y - 4 + p.offset
			if msg.Y >= 4 && msg.Y < 4+p.bodyHeight() && i >= 0 && i < len(p.matches) {
				p.cursor = i
				p.clamp()
				return p.chosen()
			}
		}
	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC:
			return tea.Quit
		case tea.KeyEsc:
			if p.query == "" {
				return tea.Quit
			}
			p.query = ""
			p.filter()
		case tea.KeyEnter:
			return p.chosen()
		case tea.KeyUp, tea.KeyCtrlP:
			p.cursor--
		case tea.KeyDown, tea.KeyCtrlN:
			p.cursor++
		case tea.KeyPgUp:
			p.cursor -= p.bodyHeight()
		case tea.KeyPgDown:
			p.cursor += p.bodyHeight()
		case tea.KeyBackspace:
			if r := []rune(p.query); len(r) > 0 {
				p.query = string(r[:len(r)-1])
				p.filter()
			}
		case tea.KeySpace:
			p.query += " "
			p.filter()
		case tea.KeyRunes:
			p.query += string(msg.Runes)
			p.filter()
		}
	}
	p.clamp()
	return nil
}

func (p *pickerModel) view() string {
	var b strings.Builder
	b.WriteString(" " + sBold.Render("branchmem") + sDim.Render(" · "+p.name) + "\n\n")
	if p.query == "" {
		b.WriteString(" " + sAccent.Render("›") + " " + sAccent.Render("▌") + sDim.Render("type to filter branches") + "\n\n")
	} else {
		b.WriteString(" " + sAccent.Render("›") + " " + p.query + sAccent.Render("▌") + "\n\n")
	}

	nameW := 0
	for _, m := range p.matches {
		if w := width(p.items[m.i].Name); w > nameW {
			nameW = w
		}
	}
	if max := p.w/2 - 4; nameW > max && max > 10 {
		nameW = max
	}
	now := time.Now()
	bh := p.bodyHeight()
	n := 0
	if len(p.matches) == 0 {
		b.WriteString("   " + sDim.Render(`No branches match "`+p.query+`".`) + "\n")
		n++
	}
	for i := p.offset; i < len(p.matches) && n < bh; i++ {
		b.WriteString(p.row(p.matches[i], i == p.cursor, nameW, now) + "\n")
		n++
	}
	for ; n < bh; n++ {
		b.WriteString("\n")
	}
	b.WriteString("\n ")
	esc := "quit"
	if p.query != "" {
		esc = "clear"
	}
	b.WriteString(keyHelp("↑↓", "move", "enter", "open", "esc", esc))
	return b.String()
}

func (p *pickerModel) row(m match, sel bool, nameW int, now time.Time) string {
	it := p.items[m.i]
	bg := func(s string, style lipgloss.Style) string {
		if sel {
			return style.Bold(true).Render(s)
		}
		return style.Render(s)
	}
	var b strings.Builder
	if sel {
		b.WriteString(bg(" ▸ ", sAccent.Bold(true)))
	} else {
		b.WriteString("   ")
	}
	name := it.Name
	truncated := false
	if width(name) > nameW {
		name = ansi.Truncate(name, nameW-1, "")
		truncated = true
	}
	for i, r := range []rune(name) {
		style := sPlain
		if sel {
			style = sBold
		}
		if m.pos[i] {
			style = sAccent.Bold(true)
		}
		b.WriteString(bg(string(r), style))
	}
	if truncated {
		b.WriteString(bg("…", sDim))
	}
	x := 3 + width(name)
	if truncated {
		x++
	}
	pad := nameW - (x - 3) + 3
	b.WriteString(bg(strings.Repeat(" ", pad), sPlain))
	x += pad
	tag := "       "
	tagStyle := sPlain
	switch {
	case it.Current:
		tag, tagStyle = "current", sGreen
	case it.Deleted:
		tag, tagStyle = "deleted", sRed
	}
	b.WriteString(bg(tag, tagStyle) + bg("   ", sPlain))
	x += width(tag) + 3
	var stats []string
	if it.Entries == 0 {
		stats = append(stats, "no notes yet")
	} else {
		stats = append(stats, strings.Replace(countWord(it.Entries, "entry"), "entrys", "entries", 1))
	}
	if it.OpenTodos > 0 {
		stats = append(stats, countWord(it.OpenTodos, "todo"))
	}
	if it.Entries > 0 {
		stats = append(stats, ago(it.Updated, now))
	}
	s := strings.Join(stats, " · ")
	if p.w > 0 && x+width(s) > p.w-1 {
		s = ansi.Truncate(s, p.w-1-x, "…")
	}
	b.WriteString(bg(s, sDim))
	x += width(s)
	return b.String()
}
