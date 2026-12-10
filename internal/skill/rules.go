package skill

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
)

// The skill by itself turned out not to be enough. An agent only opens a
// skill when it thinks the task calls for it, and for normal coding work it
// almost never does. The files below are different, each agent loads its own
// one into every session. So the short version of the skill goes in there
// too, between two markers so it can be updated and taken out again.

//go:embed RULES.md
var rules string

const (
	rulesBegin = "<!-- branchmem:start -->"
	rulesEnd   = "<!-- branchmem:end -->"
)

// ruleFiles are the global instruction files, relative to home. Except for
// Claude Code they're only written when the agent's folder exists, there's
// no point creating ~/.gemini for someone who doesn't use it.
var ruleFiles = []struct {
	agent, dir, file string
	always           bool
}{
	{"Claude Code", ".claude", "CLAUDE.md", true},
	{"Codex", ".codex", "AGENTS.md", false},
	{"OpenCode", ".config/opencode", "AGENTS.md", false},
	{"Gemini CLI", ".gemini", "GEMINI.md", false},
	{"GitHub Copilot CLI", ".copilot", "copilot-instructions.md", false},
}

// addRules writes the block into every instruction file and returns the
// files it touched.
func addRules(home string) ([]Location, error) {
	var done []Location
	for _, rf := range ruleFiles {
		dir := filepath.Join(home, filepath.FromSlash(rf.dir))
		if _, err := os.Stat(dir); err != nil && !rf.always {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return done, err
		}
		file := filepath.Join(dir, rf.file)
		old, err := os.ReadFile(file)
		if err != nil && !os.IsNotExist(err) {
			return done, err
		}
		if err := os.WriteFile(file, []byte(withRules(string(old))), 0o644); err != nil {
			return done, err
		}
		done = append(done, Location{rf.agent, file})
	}
	return done, nil
}

// removeRules takes the block out again. A file that had nothing else in it
// is deleted.
func removeRules(home string) (found bool) {
	for _, rf := range ruleFiles {
		file := filepath.Join(home, filepath.FromSlash(rf.dir), rf.file)
		old, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(old), rulesBegin) {
			continue
		}
		found = true
		rest := withoutRules(string(old))
		if strings.TrimSpace(rest) == "" {
			os.Remove(file)
		} else {
			os.WriteFile(file, []byte(rest), 0o644)
		}
	}
	return found
}

func rulesInstalled(home string) bool { return len(ruleFilesWithBlock(home)) > 0 }

func ruleFilesWithBlock(home string) []string {
	var files []string
	for _, rf := range ruleFiles {
		file := filepath.Join(home, filepath.FromSlash(rf.dir), rf.file)
		data, err := os.ReadFile(file)
		if err == nil && strings.Contains(string(data), rulesBegin) {
			files = append(files, file)
		}
	}
	return files
}

func withRules(text string) string {
	block := rulesBegin + "\n" + strings.TrimSpace(rules) + "\n" + rulesEnd + "\n"
	text = withoutRules(text)
	if strings.TrimSpace(text) == "" {
		return block
	}
	return strings.TrimRight(text, "\n") + "\n\n" + block
}

func withoutRules(text string) string {
	i := strings.Index(text, rulesBegin)
	j := strings.Index(text, rulesEnd)
	if i < 0 || j < i {
		return text
	}
	before := strings.TrimRight(text[:i], "\n")
	after := strings.TrimLeft(text[j+len(rulesEnd):], "\n")
	switch {
	case before == "":
		return after
	case after == "":
		return before + "\n"
	}
	return before + "\n\n" + after
}
