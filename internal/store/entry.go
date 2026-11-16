package store

import (
	"os"
	"strings"
	"time"

	"github.com/blackmammoth/branchmem/internal/git"
	"github.com/blackmammoth/branchmem/internal/notes"
)

// DatesOn reads branchmem.date from git config. On by default.
func DatesOn() bool { return git.Bool("branchmem.date", true) }

// FromAI is true when LLM=1 is set.
func FromAI() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("LLM"))) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func NewEntry(kind notes.Kind, text string) *notes.Entry {
	e := &notes.Entry{Kind: kind, Text: text}
	if DatesOn() {
		e.Time = time.Now().Truncate(time.Minute)
	}
	return e
}
