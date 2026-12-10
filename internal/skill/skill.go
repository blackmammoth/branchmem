// Package skill installs the SKILL.md that tells coding agents how to use bm.
//
// Claude Code looks in ~/.claude/skills. Codex, Cursor, Gemini CLI, Copilot
// and OpenCode all read ~/.agents/skills, so it goes in both.
package skill

import (
	_ "embed"
	"os"
	"path/filepath"
)

//go:embed SKILL.md
var content []byte

type Location struct {
	Agents string // who reads it
	Dir    string
}

func Locations() ([]Location, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return []Location{
		{"Claude Code", filepath.Join(home, ".claude", "skills", "branchmem")},
		{"Codex, Cursor, Gemini CLI, GitHub Copilot, OpenCode and others", filepath.Join(home, ".agents", "skills", "branchmem")},
	}, nil
}

// Add installs the skill and the always-loaded instructions. It returns
// where the skill went and which instruction files were changed.
func Add() (skills, rules []Location, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, err
	}
	// before the skill folders get created, addRules looks at which agent
	// folders exist
	rules, err = addRules(home)
	if err != nil {
		return nil, nil, err
	}
	skills, err = Locations()
	if err != nil {
		return nil, nil, err
	}
	for _, l := range skills {
		if err := os.MkdirAll(l.Dir, 0o755); err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(filepath.Join(l.Dir, "SKILL.md"), content, 0o644); err != nil {
			return nil, nil, err
		}
	}
	return skills, rules, nil
}

func Installed() bool {
	if home, err := os.UserHomeDir(); err == nil && rulesInstalled(home) {
		return true
	}
	locs, err := Locations()
	if err != nil {
		return false
	}
	for _, l := range locs {
		if _, err := os.Stat(filepath.Join(l.Dir, "SKILL.md")); err == nil {
			return true
		}
	}
	return false
}

// Files lists what Add left on this machine: the skill folders first, then
// the instruction files that have our block in them.
func Files() []string {
	var files []string
	if locs, err := Locations(); err == nil {
		for _, l := range locs {
			if _, err := os.Stat(filepath.Join(l.Dir, "SKILL.md")); err == nil {
				files = append(files, l.Dir)
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		files = append(files, ruleFilesWithBlock(home)...)
	}
	return files
}

func Remove() error {
	if home, err := os.UserHomeDir(); err == nil {
		removeRules(home)
	}
	locs, err := Locations()
	if err != nil {
		return err
	}
	for _, l := range locs {
		if err := os.RemoveAll(l.Dir); err != nil {
			return err
		}
	}
	return nil
}
