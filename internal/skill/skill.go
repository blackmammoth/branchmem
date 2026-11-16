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

func Add() ([]Location, error) {
	locs, err := Locations()
	if err != nil {
		return nil, err
	}
	for _, l := range locs {
		if err := os.MkdirAll(l.Dir, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(l.Dir, "SKILL.md"), content, 0o644); err != nil {
			return nil, err
		}
	}
	return locs, nil
}

func Installed() bool {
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

func Remove() error {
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
