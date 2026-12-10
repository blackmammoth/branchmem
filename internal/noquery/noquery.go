// Package noquery stops the terminal library from asking the terminal what
// its background colour is.
//
// bubbletea asks in an init function, so it happened on every run of bm,
// "bm note" and the git hooks included. Most terminals answer within a
// millisecond. In one that doesn't answer, every command hung for five
// seconds. bm sticks to the 16 ANSI colours and has no use for the answer.
//
// It only works if this init runs before bubbletea's. Go initializes
// packages in import path order once their own imports are done, and this
// path sorts before github.com/charmbracelet/bubbletea. The e2e tests check
// it on a real terminal.
package noquery

import "github.com/charmbracelet/lipgloss"

func init() { lipgloss.SetHasDarkBackground(true) }
