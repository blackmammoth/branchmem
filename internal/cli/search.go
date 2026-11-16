package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"

	"github.com/blackmammoth/branchmem/internal/notes"
	"github.com/blackmammoth/branchmem/internal/store"
	"github.com/blackmammoth/branchmem/internal/tui"
)

func searchCmd(out io.Writer) *cobra.Command {
	var everywhere bool
	c := &cobra.Command{
		Use:  `search "words" [--all]`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			words := strings.Fields(strings.ToLower(strings.Join(args, " ")))
			if len(words) == 0 {
				return fail(`Say what to look for: bm search "redis timeout"`)
			}
			var repos []string
			here := ""
			if s, err := open(); err == nil {
				here = s.repo.CommonDir
				repos = append(repos, here)
			} else if !everywhere {
				return err
			}
			if everywhere {
				for _, r := range store.Registered() {
					if r != here {
						repos = append(repos, r)
					}
				}
			}
			color := tui.IsTerminal() && os.Getenv("NO_COLOR") == ""
			hits, branches := 0, 0
			for _, repo := range repos {
				names, files := store.NoteFiles(repo)
				for _, b := range names {
					data, err := os.ReadFile(files[b])
					if err != nil {
						continue
					}
					var found []*notes.Entry
					for _, e := range notes.Parse(data).Entries() {
						if matchesAll(searchable(e), words) {
							found = append(found, e)
						}
					}
					if len(found) == 0 {
						continue
					}
					if branches > 0 {
						fmt.Fprintln(out)
					}
					title := b
					if everywhere {
						title = store.RepoName(repo) + " · " + b
					}
					fmt.Fprintln(out, style(color, lipgloss.NewStyle().Bold(true), title))
					for _, e := range found {
						when := ""
						if e.HasTime() {
							when = e.Time.Format("Jan 2 2006, 3:04 pm")
						}
						line := highlight(color, oneLine(contextLine(stripTime(e))), words)
						fmt.Fprintf(out, "  %s  %s\n", style(color, lipgloss.NewStyle().Faint(true), fmt.Sprintf("%-20s", when)), line)
					}
					hits += len(found)
					branches++
				}
			}
			if hits == 0 {
				where := "this repo"
				if everywhere {
					where = "any repo"
				}
				fmt.Fprintf(out, "Nothing in %s matches %q.\n", where, strings.Join(args, " "))
				if !everywhere {
					fmt.Fprintln(out, "  Search every repo you've used bm in: bm search --all "+strings.Join(args, " "))
				}
				return nil
			}
			fmt.Fprintf(out, "\n%s in %s. Open one: bm view <branch>\n", countWord(hits, "match", "matches"), countWord(branches, "branch", "branches"))
			return nil
		},
	}
	c.Flags().BoolVarP(&everywhere, "all", "a", false, "search every repo you've used bm in")
	return c
}

// stripTime drops the date, search prints that in its own column.
func stripTime(e *notes.Entry) *notes.Entry {
	c := *e
	c.Time = time.Time{}
	return &c
}

func searchable(e *notes.Entry) string {
	return strings.ToLower(contextLine(stripTime(e)) + " " + e.Hash)
}

func matchesAll(s string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(s, w) {
			return false
		}
	}
	return true
}

func style(on bool, st lipgloss.Style, s string) string {
	if !on {
		return s
	}
	return st.Render(s)
}

func highlight(on bool, s string, words []string) string {
	if !on {
		return s
	}
	lower := strings.ToLower(s)
	mark := make([]bool, len(s))
	for _, w := range words {
		for i := 0; ; {
			j := strings.Index(lower[i:], w)
			if j < 0 {
				break
			}
			for k := i + j; k < i+j+len(w); k++ {
				mark[k] = true
			}
			i += j + len(w)
		}
	}
	hl := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("5"))
	var b strings.Builder
	for i := 0; i < len(s); {
		j := i
		for j < len(s) && mark[j] == mark[i] {
			j++
		}
		if mark[i] {
			b.WriteString(hl.Render(s[i:j]))
		} else {
			b.WriteString(s[i:j])
		}
		i = j
	}
	return b.String()
}
