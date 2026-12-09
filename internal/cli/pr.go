package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/blackmammoth/branchmem/internal/git"
	"github.com/blackmammoth/branchmem/internal/notes"
	"github.com/blackmammoth/branchmem/internal/store"
)

const (
	prBegin = "<!-- branchmem:start -->"
	prEnd   = "<!-- branchmem:end -->"
)

func prCmd(out io.Writer) *cobra.Command {
	var update bool
	c := &cobra.Command{
		Use:  "pr [branch] [--update]",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := open()
			if err != nil {
				return err
			}
			var b string
			if len(args) == 1 {
				b = strings.TrimPrefix(args[0], "refs/heads/")
			} else if b, err = s.branch(); err != nil {
				return err
			}
			d, ok := s.repo.ReadShared(b)
			if !ok || len(d.Entries()) == 0 {
				return fail(`No notes for %q yet. Add one: bm note "your thought"`, b)
			}
			section := prSection(s.repo, b, d)
			if !update {
				fmt.Fprint(out, section)
				return nil
			}
			n, err := updatePR(b, section)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "✓ Added %s's decision log to pull request #%s\n", b, n)
			return nil
		},
	}
	c.Flags().BoolVarP(&update, "update", "u", false, "add it to the branch's GitHub pull request (needs gh)")
	return c
}

// prSection is the collapsible block for the PR description. Oldest first,
// it reads better as a story that way.
func prSection(r *store.Repo, branch string, d *notes.Doc) string {
	es := d.Entries()
	open := 0
	for _, e := range es {
		if e.Kind == notes.Todo && !e.Done {
			open++
		}
	}
	sum := countWord(len(es), "entry", "entries")
	if open > 0 {
		sum += " · " + countWord(open, "open todo", "open todos")
	}
	web := webURL()
	var b strings.Builder
	b.WriteString(prBegin + "\n<details>\n<summary><b>Decision log</b> · " + sum + "</summary>\n\n")
	day := ""
	for _, e := range es {
		if e.HasTime() {
			if d := e.Time.Format("January 2, 2006"); d != day {
				day = d
				b.WriteString("\n**" + d + "**\n\n")
			}
		}
		b.WriteString(prLine(e, r, branch, web) + "\n")
	}
	b.WriteString("\n<sub>Recorded with [branchmem](https://github.com/blackmammoth/branchmem)</sub>\n</details>\n" + prEnd + "\n")
	return b.String()
}

func countWord(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func prLine(e *notes.Entry, r *store.Repo, branch, web string) string {
	var p strings.Builder
	p.WriteString("- ")
	if e.Kind == notes.Todo {
		if e.Done {
			p.WriteString("[x] ")
		} else {
			p.WriteString("[ ] ")
		}
	}
	if e.HasTime() {
		p.WriteString("<sub>" + e.Time.Format("3:04 pm") + "</sub> ")
	}
	if e.AI {
		p.WriteString(notes.AIMark + " ")
	}
	text := strings.ReplaceAll(e.Text, "\n", "\n  ")
	switch e.Kind {
	case notes.Commit:
		p.WriteString(e.Hash + " " + text) // github links bare hashes by itself
	case notes.Stash:
		p.WriteString("stash `" + e.Hash + "` " + text)
	case notes.Image, notes.File:
		if web != "" && r.Tracked() {
			// attachments are next to the notes file on the notes branch
			link := web + "/blob/" + store.NotesBranch + "/" + path.Dir(store.NotesBranchPath(branch)) + "/" + e.Target
			if e.Kind == notes.Image {
				p.WriteString("attached: [" + text + "](" + link + "?raw=true)")
			} else {
				p.WriteString("attached: [" + text + "](" + link + ")")
			}
		} else {
			p.WriteString("attached: " + text)
		}
	default:
		p.WriteString(text)
	}
	return p.String()
}

var reGitHubRemote = regexp.MustCompile(`github\.com[:/]([^/]+)/([^/]+?)(?:\.git)?/?$`)

// webURL returns https://github.com/owner/repo, or "" if origin isn't on github.
func webURL() string {
	u, err := git.Run("remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	m := reGitHubRemote.FindStringSubmatch(strings.TrimSpace(u))
	if m == nil {
		return ""
	}
	return "https://github.com/" + m[1] + "/" + m[2]
}

// updatePR edits the PR body through gh. If our section is already in
// there it gets replaced. Returns the PR number.
func updatePR(branch, section string) (string, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return "", fail("--update needs the GitHub CLI (https://cli.github.com). Or paste the output of bm pr into the PR yourself.")
	}
	view := exec.Command("gh", "pr", "view", branch, "--json", "number,body", "--jq", `(.number|tostring) + "\n" + .body`)
	var stderr bytes.Buffer
	view.Stderr = &stderr
	raw, err := view.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "no pull requests found") {
			return "", fail("%s has no pull request yet. Open one first (gh pr create).", branch)
		}
		return "", fail("Couldn't read the pull request: %s", firstLine(msg, err))
	}
	number, body, _ := strings.Cut(string(raw), "\n")
	body = strings.TrimRight(body, "\n")
	if i, j := strings.Index(body, prBegin), strings.Index(body, prEnd); i >= 0 && j > i {
		body = body[:i] + strings.TrimSuffix(section, "\n") + body[j+len(prEnd):]
	} else if strings.TrimSpace(body) == "" {
		body = section
	} else {
		body += "\n\n" + section
	}
	// Through the REST api and not "gh pr edit". Many gh versions fail that
	// with a GraphQL error about classic projects being deprecated.
	payload, _ := json.Marshal(map[string]string{"body": body})
	edit := exec.Command("gh", "api", "--method", "PATCH", "repos/{owner}/{repo}/pulls/"+number, "--input", "-", "--silent")
	edit.Stdin = bytes.NewReader(payload)
	stderr.Reset()
	edit.Stderr = &stderr
	if err := edit.Run(); err != nil {
		return "", fail("Couldn't update the pull request: %s", firstLine(strings.TrimSpace(stderr.String()), err))
	}
	return number, nil
}

func firstLine(msg string, err error) string {
	if msg == "" {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.Error()
		}
		return err.Error()
	}
	l, _, _ := strings.Cut(msg, "\n")
	return l
}
