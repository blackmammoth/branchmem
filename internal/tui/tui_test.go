package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/blackmammoth/branchmem/internal/notes"
	"github.com/blackmammoth/branchmem/internal/store"
)

func plain(lines [][]seg) []string {
	var out []string
	for _, l := range lines {
		var b strings.Builder
		for _, s := range l {
			b.WriteString(s.s)
		}
		out = append(out, b.String())
	}
	return out
}

func TestLayoutWraps(t *testing.T) {
	got := plain(layout([]seg{{s: "commit ", st: sDim}, {s: "abc1234", st: sHash, click: true}, {s: "  the quick brown fox jumps over the lazy dog", st: sPlain}}, 20))
	for _, l := range got {
		if width(l) > 20 {
			t.Errorf("line too wide: %q", l)
		}
	}
	if got[0] != "commit abc1234  the" {
		t.Errorf("first line = %q", got[0])
	}
	if strings.Join(got, " ") != "commit abc1234  the quick brown fox jumps over the lazy dog" {
		t.Errorf("text lost: %q", got)
	}
	long := plain(layout([]seg{{s: strings.Repeat("x", 45), st: sPlain}}, 20))
	if len(long) != 3 || long[2] != strings.Repeat("x", 5) {
		t.Errorf("hard wrap: %q", long)
	}
	multi := plain(layout([]seg{{s: "one\ntwo", st: sPlain}}, 0))
	if len(multi) != 2 {
		t.Errorf("newline: %q", multi)
	}
}

func TestRenderLogClickRange(t *testing.T) {
	now := time.Now()
	es := []*notes.Entry{
		{Kind: notes.Commit, Hash: "abc1234", Text: "subject", Time: now},
		{Kind: notes.Note, Text: "older", Time: now.AddDate(0, 0, -3)},
	}
	lines := renderLog(es, renderOpts{width: 60, cursor: 0, gutter: true, showTime: true}, now)
	var texts []string
	for _, l := range lines {
		texts = append(texts, ansi.Strip(l.text))
	}
	all := strings.Join(texts, "\n")
	if !strings.Contains(all, "Today") || !strings.Contains(all, es[1].Time.Format("January 2, 2006")) {
		t.Fatalf("missing day headings:\n%s", all)
	}
	for _, l := range lines {
		if l.entry == 0 {
			s := ansi.Strip(l.text)
			if got := s[strings.Index(s, "abc1234"):][:7]; got != "abc1234" || l.clickA != width(s[:strings.Index(s, "abc1234")]) || l.clickB != l.clickA+7 {
				t.Fatalf("click range %d-%d wrong for %q", l.clickA, l.clickB, s)
			}
			if !strings.HasPrefix(s, " ▸ ") || width(s) > 60 {
				t.Fatalf("selected row should start with the marker and fit the width: %q (%d)", s, width(s))
			}
		}
	}
}

func TestFuzzy(t *testing.T) {
	if _, _, ok := fuzzy("frc", "feature/redis-consumer"); !ok {
		t.Error("subsequence should match")
	}
	if _, _, ok := fuzzy("zzz", "main"); ok {
		t.Error("non-match matched")
	}
	_, pos, _ := fuzzy("red", "feature/redis-consumer")
	if !pos[8] || !pos[9] || !pos[10] || len(pos) != 3 {
		t.Errorf("should highlight the contiguous \"red\" in redis, got %v", pos)
	}
	w, _, _ := fuzzy("con", "feature/redis-consumer")
	m, _, _ := fuzzy("con", "fix/icon")
	if w <= m {
		t.Errorf("a match at the start of a word should rank first: %d vs %d", w, m)
	}
	a, _, _ := fuzzy("tim", "fix/timeout")
	b, _, _ := fuzzy("tim", "feature/the-item")
	if a <= b {
		t.Errorf("consecutive match should score higher: %d vs %d", a, b)
	}
}

func TestPickerKeys(t *testing.T) {
	items := []store.BranchInfo{{Name: "main", Current: true, Entries: 2}, {Name: "fix/timeout", Entries: 1}, {Name: "feature/redis", Entries: 5}}
	p := newPicker(nil, "repo", items, 80, 20)
	p.update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("tim")})
	if len(p.matches) != 1 || p.items[p.matches[0].i].Name != "fix/timeout" {
		t.Fatalf("filter: %+v", p.matches)
	}
	cmd := p.update(tea.KeyMsg{Type: tea.KeyEnter})
	if msg, ok := cmd().(openMsg); !ok || msg.branch != "fix/timeout" {
		t.Fatalf("enter opened %v", cmd())
	}
	p.update(tea.KeyMsg{Type: tea.KeyEsc})
	if p.query != "" || len(p.matches) != 3 {
		t.Fatal("esc should clear the filter first")
	}
	if cmd := p.update(tea.KeyMsg{Type: tea.KeyEsc}); cmd == nil {
		t.Fatal("second esc should quit")
	}
	view := ansi.Strip(p.view())
	for _, want := range []string{"type to filter branches", "current", "2 entries", "↑↓ move · enter open · esc quit"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
}

func TestFooterIsContextual(t *testing.T) {
	m := &logModel{w: 80, h: 20, fromPicker: true}
	m.all = []*notes.Entry{{Kind: notes.Todo, Text: "t"}, {Kind: notes.Commit, Hash: "abc1234"}, {Kind: notes.Image, Text: "i"}, {Kind: notes.Note, Text: "n"}}
	m.filter()
	want := []string{"space done", " diff", "enter open file", "/ search · e edit · esc back"}
	for i, w := range want {
		m.cursor = i
		if f := ansi.Strip(m.footer()); !strings.Contains(f, w) {
			t.Errorf("entry %d footer %q missing %q", i, f, w)
		}
	}
	m.cursor = 3
	if f := ansi.Strip(m.footer()); strings.Contains(f, "enter") || strings.Contains(f, "space") {
		t.Errorf("note footer offers actions it can't do: %q", f)
	}
}

func TestAgo(t *testing.T) {
	now := time.Now()
	cases := map[time.Duration]string{
		10 * time.Second: "just now", 5 * time.Minute: "5 min ago", 3 * time.Hour: "3 hours ago",
		30 * time.Hour: "yesterday", 4 * 24 * time.Hour: "4 days ago", 21 * 24 * time.Hour: "3 weeks ago",
	}
	for d, want := range cases {
		if got := ago(now.Add(-d), now); got != want {
			t.Errorf("ago(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestTodosOnlyToggle(t *testing.T) {
	m := &logModel{w: 80, h: 20, fromPicker: true}
	m.all = []*notes.Entry{
		{Kind: notes.Note, Text: "a note"},
		{Kind: notes.Todo, Text: "open todo"},
		{Kind: notes.Commit, Hash: "abc1234", Text: "a commit"},
		{Kind: notes.Todo, Text: "done todo", Done: true},
	}
	m.filter()
	m.relayout()
	if len(m.shown) != 4 || !strings.Contains(ansi.Strip(m.footer()), "t todos") {
		t.Fatalf("all entries first: %d %q", len(m.shown), ansi.Strip(m.footer()))
	}
	m.update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if len(m.shown) != 2 || m.shown[0].Text != "open todo" || m.shown[1].Text != "done todo" {
		t.Fatalf("todos only: %+v", m.shown)
	}
	v := ansi.Strip(m.view())
	if !strings.Contains(v, "todos only") || !strings.Contains(ansi.Strip(m.footer()), "t show all") {
		t.Fatalf("todos-only mode isn't shown:\n%s", v)
	}
	// search within the todos
	m.query = "done"
	m.filter()
	if len(m.shown) != 1 || m.shown[0].Text != "done todo" {
		t.Fatalf("search within todos: %+v", m.shown)
	}
	m.query = ""
	m.update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if len(m.shown) != 4 {
		t.Fatalf("t again should show everything: %d", len(m.shown))
	}
	// no todos at all
	m.all = m.all[:1]
	m.todos = true
	m.filter()
	m.relayout()
	if v := ansi.Strip(m.view()); !strings.Contains(v, "No todos on this branch.") {
		t.Fatalf("empty state:\n%s", v)
	}
}
