package notes

import (
	"strings"
	"testing"
	"time"
)

const sample = `# feature/redis

Some hand-written intro line.

- [9:43 am, July 4, 2026] Tried Redis streams, abandoned because ordering got weird
- [ ] [9:44 am, July 4, 2026] Check migration rollback
- [x] [9:44 am, July 4, 2026] 🤖 Done thing
- [9:50 am, July 4, 2026] ` + "`<a1b2c3d>`" + ` Fix ordering in consumer
- [9:52 am, July 4, 2026] ` + "`<<e4f5a6b>>`" + ` try advisory locks
- [9:55 am, July 4, 2026] ![login page broken](redis.assets/2026-07-04-0955-shot.png)
- [9:56 am, July 4, 2026] [report.pdf](redis.assets/2026-07-04-0956-report.pdf)
- [10:02 am, July 4, 2026] A note that spans
  several lines.

  Even with a blank line.
- no date at all
- [ ] undated todo
`

func TestRoundTrip(t *testing.T) {
	for _, in := range []string{sample, strings.ReplaceAll(sample, "\n", "\r\n")} {
		d := Parse([]byte(in))
		if got := string(d.Bytes()); got != in {
			t.Fatalf("round trip changed the file:\n%q\nwant\n%q", got, in)
		}
	}
}

func TestParseKinds(t *testing.T) {
	es := Parse([]byte(sample)).Entries()
	want := []struct {
		kind Kind
		text string
		hash string
		done bool
		ai   bool
	}{
		{Note, "Tried Redis streams, abandoned because ordering got weird", "", false, false},
		{Todo, "Check migration rollback", "", false, false},
		{Todo, "Done thing", "", true, true},
		{Commit, "Fix ordering in consumer", "a1b2c3d", false, false},
		{Stash, "try advisory locks", "e4f5a6b", false, false},
		{Image, "login page broken", "", false, false},
		{File, "report.pdf", "", false, false},
		{Note, "A note that spans\nseveral lines.\n\nEven with a blank line.", "", false, false},
		{Note, "no date at all", "", false, false},
		{Todo, "undated todo", "", false, false},
	}
	if len(es) != len(want) {
		t.Fatalf("got %d entries, want %d", len(es), len(want))
	}
	for i, w := range want {
		e := es[i]
		if e.Kind != w.kind || e.Text != w.text || e.Hash != w.hash || e.Done != w.done || e.AI != w.ai {
			t.Errorf("entry %d = %+v, want %+v", i, *e, w)
		}
	}
	if es[0].Time.Format(DateLayout) != "9:43 am, July 4, 2026" {
		t.Errorf("date = %v", es[0].Time)
	}
	if es[5].FilePath() != "redis.assets/2026-07-04-0955-shot.png" {
		t.Errorf("path = %q", es[5].FilePath())
	}
	if es[8].HasTime() {
		t.Errorf("undated note has a time")
	}
}

func TestFormatParse(t *testing.T) {
	tm := time.Date(2026, 7, 4, 21, 5, 0, 0, time.Local)
	cases := []*Entry{
		{Kind: Note, Time: tm, Text: "plain"},
		{Kind: Note, Text: "[x] looks like a todo"},
		{Kind: Note, Text: "`<abc1234>` looks like a commit"},
		{Kind: Note, Text: "![looks](like.assets/an.png)"},
		{Kind: Note, Time: tm, AI: true, Text: "line one\nline two"},
		{Kind: Todo, Time: tm, Text: "todo"},
		{Kind: Todo, Done: true, Text: "done"},
		{Kind: Commit, Time: tm, Hash: "abc1234", Text: "subject with `code`"},
		{Kind: Stash, Hash: "def5678", Text: "stashed 2 files"},
		{Kind: Image, Time: tm, Text: "a [bracketed] caption", Target: "x.assets/a%20b.png"},
		{Kind: File, Text: "notes.txt", Target: "x.assets/notes.txt"},
	}
	for _, c := range cases {
		lines := Format(c)
		got := Parse([]byte(strings.Join(lines, "\n") + "\n")).Entries()
		if len(got) != 1 {
			t.Fatalf("%v: parsed %d entries from %q", c.Text, len(got), lines)
		}
		g := got[0]
		if g.Kind != c.Kind || g.Text != c.Text || g.Hash != c.Hash || g.Done != c.Done || g.AI != c.AI || g.Target != c.Target || !g.Time.Equal(c.Time) {
			t.Errorf("round trip of %+v gave %+v (lines %q)", *c, *g, lines)
		}
	}
	if got := Format(&Entry{Kind: Note, Time: tm, Text: "x"})[0]; got != "- [9:05 pm, July 4, 2026] x" {
		t.Errorf("date format: %q", got)
	}
}

func TestChangedEntryRewritten(t *testing.T) {
	d := Parse([]byte(sample))
	e := d.Entries()[1]
	e.Done = true
	e.Changed()
	out := string(d.Bytes())
	if !strings.Contains(out, "- [x] [9:44 am, July 4, 2026] Check migration rollback\n") {
		t.Fatalf("todo not ticked:\n%s", out)
	}
	if strings.Count(out, "\n") != strings.Count(sample, "\n") {
		t.Fatalf("line count changed")
	}
}

func TestAIMarker(t *testing.T) {
	tm := time.Date(2026, 7, 4, 9, 43, 0, 0, time.Local)
	ai := Format(&Entry{Kind: Note, Time: tm, AI: true, Text: "agent reasoning"})[0]
	if ai != "- [9:43 am, July 4, 2026] ✨ agent reasoning" {
		t.Fatalf("AI entry written as %q", ai)
	}
	// 🤖 was the old marker, both count
	for _, line := range []string{ai, "- [9:43 am, July 4, 2026] 🤖 agent reasoning", "- [ ] ✨ agent todo"} {
		es := Parse([]byte(line + "\n")).Entries()
		if len(es) != 1 || !es[0].AI || strings.HasPrefix(es[0].Text, "✨") || strings.HasPrefix(es[0].Text, "🤖") {
			t.Errorf("%q parsed as %+v", line, es)
		}
	}
	// a note from a person that starts with the marker gets escaped
	for _, text := range []string{"✨ finally works", "🤖 robots"} {
		line := Format(&Entry{Kind: Note, Time: tm, Text: text})[0]
		es := Parse([]byte(line + "\n")).Entries()
		if len(es) != 1 || es[0].AI || es[0].Text != text {
			t.Errorf("human note %q -> %q -> %+v", text, line, es)
		}
	}
}
