package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/blackmammoth/branchmem/internal/notes"
)

var (
	// Stick to the terminal's 16 colors, like git. They work on light and dark
	// themes and we don't have to ask the terminal what its background is.
	cAccent = lipgloss.Color("5")
	cHash   = lipgloss.Color("3")
	cGreen  = lipgloss.Color("2")
	cRed    = lipgloss.Color("1")

	sPlain  = lipgloss.NewStyle()
	sBold   = lipgloss.NewStyle().Bold(true)
	sDim    = lipgloss.NewStyle().Faint(true)
	sAccent = lipgloss.NewStyle().Foreground(cAccent)
	sHash   = lipgloss.NewStyle().Foreground(cHash).Underline(true)
	sLink   = lipgloss.NewStyle().Underline(true)
	sDone   = lipgloss.NewStyle().Faint(true).Strikethrough(true)
	sGreen  = lipgloss.NewStyle().Foreground(cGreen)
	sRed    = lipgloss.NewStyle().Foreground(cRed)
	sHead   = lipgloss.NewStyle().Bold(true).Foreground(cAccent)
)

// seg is a piece of text in one style. click marks the part that opens something.
type seg struct {
	s     string
	st    lipgloss.Style
	click bool
}

// vline is one line on screen.
type vline struct {
	text   string
	entry  int // index into shown, -1 for headings and blank lines
	clickA int // clickable columns, [clickA, clickB)
	clickB int
}

func width(s string) int { return ansi.StringWidth(s) }

// layout word-wraps segs to w columns. w <= 0 means no wrapping.
func layout(segs []seg, w int) [][]seg {
	type tok struct {
		seg
		br bool
	}
	var toks []tok
	for _, s := range segs {
		parts := strings.Split(s.s, "\n")
		for pi, p := range parts {
			if pi > 0 {
				toks = append(toks, tok{br: true})
			}
			// words keep their trailing spaces
			for p != "" {
				i := strings.IndexByte(p, ' ')
				if i < 0 {
					toks = append(toks, tok{seg: seg{p, s.st, s.click}})
					break
				}
				j := i
				for j < len(p) && p[j] == ' ' {
					j++
				}
				toks = append(toks, tok{seg: seg{p[:j], s.st, s.click}})
				p = p[j:]
			}
		}
	}
	lines := [][]seg{{}}
	lw := 0
	push := func(s seg) {
		last := &lines[len(lines)-1]
		if n := len(*last); n > 0 && (*last)[n-1].click == s.click && sameStyle((*last)[n-1].st, s.st) {
			(*last)[n-1].s += s.s
		} else {
			*last = append(*last, s)
		}
		lw += width(s.s)
	}
	newline := func() {
		l := lines[len(lines)-1]
		if n := len(l); n > 0 {
			l[n-1].s = strings.TrimRight(l[n-1].s, " ")
		}
		lines = append(lines, []seg{})
		lw = 0
	}
	for _, t := range toks {
		if t.br {
			newline()
			continue
		}
		word := strings.TrimRight(t.s, " ")
		ww := width(word)
		if w > 0 && lw > 0 && lw+ww > w {
			newline()
		}
		if w > 0 && ww > w {
			// word is longer than the line, break it
			rest := t.s
			for rest != "" {
				room := w - lw
				if room <= 0 {
					newline()
					room = w
				}
				part := ansi.Truncate(rest, room, "")
				if part == "" {
					part = string([]rune(rest)[:1])
				}
				push(seg{part, t.st, t.click})
				rest = rest[len(part):]
				if rest != "" {
					newline()
				}
			}
			continue
		}
		if lw == 0 && len(lines) > 1 {
			t.s = strings.TrimLeft(t.s, " ")
		}
		push(t.seg)
	}
	l := lines[len(lines)-1]
	if n := len(l); n > 0 {
		l[n-1].s = strings.TrimRight(l[n-1].s, " ")
	}
	return lines
}

func sameStyle(a, b lipgloss.Style) bool {
	return a.GetForeground() == b.GetForeground() && a.GetUnderline() == b.GetUnderline() &&
		a.GetBold() == b.GetBold() && a.GetStrikethrough() == b.GetStrikethrough() && a.GetFaint() == b.GetFaint()
}

// entrySegs is everything after the time column.
func entrySegs(e *notes.Entry) []seg {
	var s []seg
	ai := func() {
		if e.AI {
			s = append(s, seg{notes.AIMark + " ", sPlain, false})
		}
	}
	switch e.Kind {
	case notes.Commit:
		s = append(s, seg{"commit ", sDim, false}, seg{e.Hash, sHash, true})
		if e.Text != "" {
			s = append(s, seg{"  " + e.Text, sPlain, false})
		}
	case notes.Stash:
		s = append(s, seg{"stash  ", sDim, false}, seg{e.Hash, sHash, true})
		if e.Text != "" {
			s = append(s, seg{"  " + e.Text, sPlain, false})
		}
	case notes.Image, notes.File:
		label := "image  "
		if e.Kind == notes.File {
			label = "file   "
		}
		s = append(s, seg{label, sDim, false})
		ai()
		s = append(s, seg{e.Text, sLink, true})
	case notes.Todo:
		if e.Done {
			s = append(s, seg{"☑ ", sDim, false})
			ai()
			s = append(s, seg{e.Text, sDone, false})
		} else {
			s = append(s, seg{"☐ ", sAccent, false})
			ai()
			s = append(s, seg{e.Text, sPlain, false})
		}
	default:
		ai()
		s = append(s, seg{e.Text, sPlain, false})
	}
	return s
}

const timeCol = 8 // "10:02 am"

type renderOpts struct {
	width    int  // <= 0 turns wrapping off
	cursor   int  // selected entry, -1 for none
	gutter   bool // leave room for the ▸
	showTime bool
}

// renderLog adds the day headings. The entries are already in display order.
func renderLog(shown []*notes.Entry, o renderOpts, now time.Time) []vline {
	var out []vline
	lastDay := ""
	for i, e := range shown {
		if e.HasTime() {
			day := dayLabel(e.Time, now)
			if day != lastDay {
				if len(out) > 0 {
					out = append(out, vline{entry: -1})
				}
				pad := " "
				if o.gutter {
					pad = "  "
				}
				out = append(out, vline{text: pad + sHead.Render(day), entry: -1})
				lastDay = day
			}
		}
		out = append(out, renderEntry(e, i, o)...)
	}
	return out
}

func renderEntry(e *notes.Entry, idx int, o renderOpts) []vline {
	sel := idx == o.cursor
	prefix := " "
	if o.gutter {
		prefix = "   "
		if sel {
			prefix = " " + "▸" + " "
		}
	}
	if o.showTime {
		t := ""
		if e.HasTime() {
			t = e.Time.Format("3:04 pm")
		}
		prefix += fmt.Sprintf("%*s  ", timeCol, t)
	}
	indent := width(prefix)
	avail := 0
	if o.width > 0 {
		avail = o.width - indent - 1
		if avail < 10 {
			avail = 10
		}
	}
	lines := layout(entrySegs(e), avail)
	var out []vline
	for li, l := range lines {
		lead := strings.Repeat(" ", indent)
		if li == 0 {
			lead = prefix
		}
		var b strings.Builder
		st := func(x lipgloss.Style) lipgloss.Style {
			if sel {
				return x.Bold(true)
			}
			return x
		}
		if sel && o.gutter && li == 0 {
			b.WriteString(st(sAccent.Bold(true)).Render(lead))
		} else {
			b.WriteString(st(sDim).Render(lead))
		}
		x := indent
		ca, cb := -1, -1
		for _, s := range l {
			b.WriteString(st(s.st).Render(s.s))
			w := width(s.s)
			if s.click && li == 0 && ca < 0 {
				ca, cb = x, x+w
			}
			x += w
		}
		out = append(out, vline{text: b.String(), entry: idx, clickA: ca, clickB: cb})
	}
	return out
}

func dayLabel(t, now time.Time) string {
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return "Today"
	}
	yd := now.AddDate(0, 0, -1)
	if y, m, d := yd.Date(); y1 == y && m1 == m && d1 == d {
		return "Yesterday"
	}
	return t.Format("January 2, 2006")
}

func ago(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	plural := func(n int, unit string) string {
		if n == 1 {
			return fmt.Sprintf("1 %s ago", unit)
		}
		return fmt.Sprintf("%d %ss ago", n, unit)
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return plural(int(d.Hours()), "hour")
	case d < 48*time.Hour:
		return "yesterday"
	case d < 14*24*time.Hour:
		return plural(int(d.Hours()/24), "day")
	case d < 60*24*time.Hour:
		return plural(int(d.Hours()/24/7), "week")
	case d < 365*24*time.Hour:
		return plural(int(d.Hours()/24/30), "month")
	}
	return plural(int(d.Hours()/24/365), "year")
}

func countWord(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// summary is "12 entries · 2 open todos".
func summary(entries []*notes.Entry) string {
	open := 0
	for _, e := range entries {
		if e.Kind == notes.Todo && !e.Done {
			open++
		}
	}
	s := countWord(len(entries), "entry")
	s = strings.Replace(s, "entrys", "entries", 1)
	if open > 0 {
		s += " · " + countWord(open, "open todo")
	}
	return s
}

func anyTime(es []*notes.Entry) bool {
	for _, e := range es {
		if e.HasTime() {
			return true
		}
	}
	return false
}
