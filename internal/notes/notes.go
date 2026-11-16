// Package notes parses and writes the per-branch markdown file.
//
// Each entry is a list item:
//
//   - [9:43 am, July 4, 2026] a note
//   - [ ] [9:44 am, July 4, 2026] a todo
//   - [9:50 am, July 4, 2026] `<a1b2c3d>` commit subject
//   - [9:52 am, July 4, 2026] `<<e4f5a6b>>` stash message
//   - [9:55 am, July 4, 2026] ![caption](branch.assets/file.png)
//   - [9:56 am, July 4, 2026] [report.pdf](branch.assets/report.pdf)
//
// The date is optional. A ✨ after it means an agent wrote the entry. Lines
// indented by two spaces continue the previous entry. Anything else in the
// file is left alone.
package notes

import (
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Kind int

const (
	Note Kind = iota
	Todo
	Commit
	Stash
	Image
	File
)

// DateLayout looks like "9:43 am, July 4, 2026".
const DateLayout = "3:04 pm, January 2, 2006"

// AIMark goes in front of entries written by an agent.
const AIMark = "✨"

// used to be a robot, still parsed
const legacyAIMark = "🤖"

func startsWithMark(s string) bool {
	return strings.HasPrefix(s, AIMark) || strings.HasPrefix(s, legacyAIMark)
}

// Entry is one item in a notes file.
type Entry struct {
	Kind    Kind
	Done    bool      // todos only
	Time    time.Time // zero if there's no date
	AI      bool
	Text    string // note text, commit subject, caption...
	Hash    string // commits and stashes
	Target  string // attachment link, as written in the file
	Line    int    // first line of the entry in the file, 0-based
	raw     []string
	changed bool
}

func (e *Entry) HasTime() bool { return !e.Time.IsZero() }

// FilePath is the attachment's path relative to the notes file.
func (e *Entry) FilePath() string {
	p, err := url.PathUnescape(e.Target)
	if err != nil {
		return e.Target
	}
	return p
}

// Changed has to be called after editing an entry, otherwise Bytes writes the old line.
func (e *Entry) Changed() { e.changed = true }

// Doc is a parsed notes file.
type Doc struct {
	items []item
}

type item struct {
	raw   string // anything that isn't an entry
	entry *Entry
}

func (d *Doc) Entries() []*Entry {
	var out []*Entry
	for _, it := range d.items {
		if it.entry != nil {
			out = append(out, it.entry)
		}
	}
	return out
}

func (d *Doc) Remove(e *Entry) {
	for i, it := range d.items {
		if it.entry == e {
			d.items = append(d.items[:i], d.items[i+1:]...)
			return
		}
	}
}

// ReplaceRaw swaps a non-entry line. Used for the "# branch" heading on rename.
func (d *Doc) ReplaceRaw(old, new string) {
	for i, it := range d.items {
		if it.entry == nil && strings.TrimRight(it.raw, "\r") == old {
			d.items[i].raw = new
		}
	}
}

// Bytes renders the file. Entries nobody touched come out exactly as they were read.
func (d *Doc) Bytes() []byte {
	var b strings.Builder
	for _, it := range d.items {
		if it.entry == nil {
			b.WriteString(it.raw)
			b.WriteByte('\n')
			continue
		}
		lines := it.entry.raw
		if it.entry.changed || lines == nil {
			lines = Format(it.entry)
		}
		for _, l := range lines {
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	return []byte(b.String())
}

var (
	reCheckbox = regexp.MustCompile(`^\[( |x|X)\] `)
	reDate     = regexp.MustCompile(`^\[(\d{1,2}:\d{2} [AaPp][Mm], [A-Za-z]+ \d{1,2}, \d{4})\]( |$)`)
	reStash    = regexp.MustCompile("^`<<([0-9a-fA-F]{4,64})>>`(?: (.*))?$")
	reCommit   = regexp.MustCompile("^`<([0-9a-fA-F]{4,64})>`(?: (.*))?$")
	reImage    = regexp.MustCompile(`^!\[((?:[^\]\\]|\\.)*)\]\(([^)\s]+)\)$`)
	reFile     = regexp.MustCompile(`^\[((?:[^\]\\]|\\.)*)\]\(([^)\s]+\.assets/[^)\s]+)\)$`)
)

// Parse can't fail. Lines it doesn't understand are kept as they are.
func Parse(data []byte) *Doc {
	text := string(data)
	text = strings.TrimSuffix(text, "\n")
	d := &Doc{}
	if text == "" && len(data) == 0 {
		return d
	}
	lines := strings.Split(text, "\n")
	var cur *Entry
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		clean := strings.TrimRight(line, "\r")
		if cur != nil {
			if isContinuation(clean) {
				cur.raw = append(cur.raw, line)
				cur.Text += "\n" + strings.TrimPrefix(strings.TrimPrefix(clean, "  "), "\t")
				continue
			}
			// blank line in the middle of a multi-line note
			if strings.TrimSpace(clean) == "" && i+1 < len(lines) && isContinuation(strings.TrimRight(lines[i+1], "\r")) {
				cur.raw = append(cur.raw, line)
				cur.Text += "\n"
				continue
			}
			cur.Text = strings.TrimRight(cur.Text, "\n")
			cur = nil
		}
		if e := parseEntry(clean); e != nil {
			e.Line = i
			e.raw = []string{line}
			cur = e
			d.items = append(d.items, item{entry: e})
			continue
		}
		d.items = append(d.items, item{raw: line})
	}
	if cur != nil {
		cur.Text = strings.TrimRight(cur.Text, "\n")
	}
	return d
}

func isContinuation(l string) bool {
	return (strings.HasPrefix(l, "  ") || strings.HasPrefix(l, "\t")) && strings.TrimSpace(l) != ""
}

func parseEntry(line string) *Entry {
	if !strings.HasPrefix(line, "- ") && line != "-" {
		return nil
	}
	rest := strings.TrimPrefix(line, "- ")
	e := &Entry{Kind: Note}
	if m := reCheckbox.FindStringSubmatch(rest); m != nil {
		e.Kind = Todo
		e.Done = m[1] != " "
		rest = rest[len(m[0]):]
	} else if rest == "[ ]" || rest == "[x]" || rest == "[X]" {
		return &Entry{Kind: Todo, Done: rest != "[ ]"}
	}
	if m := reDate.FindStringSubmatch(rest); m != nil {
		if t, err := time.ParseInLocation(DateLayout, strings.ToLower(m[1]), time.Local); err == nil {
			e.Time = t
			rest = rest[len(m[0]):]
		}
	}
	for _, mark := range []string{AIMark, legacyAIMark} {
		if strings.HasPrefix(rest, mark+" ") || rest == mark {
			e.AI = true
			rest = strings.TrimPrefix(strings.TrimPrefix(rest, mark), " ")
			break
		}
	}
	if e.Kind == Todo {
		e.Text = unescape(rest)
		return e
	}
	switch {
	case reStash.MatchString(rest):
		m := reStash.FindStringSubmatch(rest)
		e.Kind, e.Hash, e.Text = Stash, strings.ToLower(m[1]), m[2]
	case reCommit.MatchString(rest):
		m := reCommit.FindStringSubmatch(rest)
		e.Kind, e.Hash, e.Text = Commit, strings.ToLower(m[1]), m[2]
	case reImage.MatchString(rest):
		m := reImage.FindStringSubmatch(rest)
		e.Kind, e.Text, e.Target = Image, unescapeLabel(m[1]), m[2]
	case reFile.MatchString(rest):
		m := reFile.FindStringSubmatch(rest)
		e.Kind, e.Text, e.Target = File, unescapeLabel(m[1]), m[2]
	default:
		e.Text = unescape(rest)
	}
	return e
}

// Format turns an entry into its markdown line(s).
func Format(e *Entry) []string {
	var p strings.Builder
	p.WriteString("- ")
	if e.Kind == Todo {
		if e.Done {
			p.WriteString("[x] ")
		} else {
			p.WriteString("[ ] ")
		}
	}
	if e.HasTime() {
		p.WriteString("[" + e.Time.Format(DateLayout) + "] ")
	}
	if e.AI {
		p.WriteString(AIMark + " ")
	}
	var body string
	switch e.Kind {
	case Commit:
		body = "`<" + e.Hash + ">`" + spaced(oneLine(e.Text))
	case Stash:
		body = "`<<" + e.Hash + ">>`" + spaced(oneLine(e.Text))
	case Image:
		body = "![" + escapeLabel(oneLine(e.Text)) + "](" + e.Target + ")"
	case File:
		body = "[" + escapeLabel(oneLine(e.Text)) + "](" + e.Target + ")"
	default:
		body = escape(e.Text)
	}
	lines := strings.Split(body, "\n")
	out := []string{strings.TrimRight(p.String()+lines[0], " ")}
	for _, l := range lines[1:] {
		out = append(out, "  "+l)
	}
	return out
}

// escape puts a backslash in front of text that would otherwise parse as
// a checkbox, hash, link or AI mark.
func escape(s string) string {
	if s != "" && (strings.ContainsRune("[`!\\", rune(s[0])) || startsWithMark(s)) {
		return `\` + s
	}
	return s
}

func unescape(s string) string {
	if len(s) > 1 && s[0] == '\\' && (strings.ContainsRune("[`!\\", rune(s[1])) || startsWithMark(s[1:])) {
		return s[1:]
	}
	return s
}

func escapeLabel(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`)
	return r.Replace(s)
}

func unescapeLabel(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
}

func spaced(s string) string {
	if s == "" {
		return ""
	}
	return " " + s
}

func Header(branch string) string { return "# " + branch }
