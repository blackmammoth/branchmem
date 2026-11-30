// Package git shells out to the git binary.
package git

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type Opts struct {
	Dir   string   // "" = cwd
	Env   []string // KEY=VALUE, added on top of os.Environ
	Stdin string
}

// Run returns stdout without the trailing newline.
func Run(args ...string) (string, error) { return Exec(Opts{}, args...) }

func Exec(o Opts, args ...string) (string, error) {
	out, err := ExecRaw(o, args...)
	return strings.TrimRight(string(out), "\r\n"), err
}

// ExecRaw doesn't trim, use it for file contents.
func ExecRaw(o Opts, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = o.Dir
	if len(o.Env) > 0 {
		cmd.Env = append(os.Environ(), o.Env...)
	}
	if o.Stdin != "" {
		cmd.Stdin = strings.NewReader(o.Stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return stdout.Bytes(), &Error{Args: args, Msg: msg, Code: ee.ExitCode()}
		}
		return stdout.Bytes(), &Error{Args: args, Msg: msg, Code: -1}
	}
	return stdout.Bytes(), nil
}

type Error struct {
	Args []string
	Msg  string
	Code int
}

func (e *Error) Error() string { return fmt.Sprintf("git %s: %s", strings.Join(e.Args, " "), e.Msg) }

// Short is the first line of what git said, without "fatal: " and without
// the command line. Good enough to show to a person, the full error goes in
// the logs.
func Short(err error) string {
	var ge *Error
	if !errors.As(err, &ge) {
		return err.Error()
	}
	line, _, _ := strings.Cut(strings.TrimSpace(ge.Msg), "\n")
	for _, p := range []string{"fatal: ", "error: "} {
		line = strings.TrimPrefix(line, p)
	}
	return line
}

func Lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimRight(l, "\r")
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Bool reads a bool from git config, def if it's not set.
func Bool(key string, def bool) bool {
	v, err := Run("config", "--type=bool", "--get", key)
	if err != nil {
		return def
	}
	switch v {
	case "true":
		return true
	case "false":
		return false
	}
	return def
}

// IsZero: all zeros is how git says "no object" in hook input.
func IsZero(h string) bool { return strings.Trim(h, "0") == "" }
