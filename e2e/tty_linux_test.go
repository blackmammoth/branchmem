package e2e

import (
	"bytes"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// bm used to ask the terminal for its background colour on every run. A
// terminal that doesn't answer made each command, and each git hook, wait
// five seconds. This runs bm on a terminal that stays silent.
func TestNoQuestionsToTheTerminal(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip("no pty here: ", err)
	}
	defer master.Close()
	var unlock, n int32
	ioctl := func(req uintptr, arg unsafe.Pointer) error {
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), req, uintptr(arg)); e != 0 {
			return e
		}
		return nil
	}
	if err := ioctl(syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		t.Skip("no pty here: ", err)
	}
	if err := ioctl(syscall.TIOCGPTN, unsafe.Pointer(&n)); err != nil {
		t.Skip("no pty here: ", err)
	}
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pty here: ", err)
	}
	defer tty.Close()

	e := newEnv(t)
	e.dir = e.home
	for _, args := range [][]string{{"--version"}, {"hook", "post-commit"}} {
		c := e.cmd(bin, args...)
		c.Env = append(c.Env, "TERM=xterm-256color")
		c.Stdin, c.Stdout, c.Stderr = tty, tty, tty
		// the terminal has to be bm's own, in the foreground, or the
		// library doesn't ask in the first place
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
		start := time.Now()
		if err := c.Run(); err != nil {
			t.Fatalf("bm %v: %v", args, err)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Fatalf("bm %v took %s on a terminal that doesn't answer", args, took.Round(time.Millisecond))
		}
	}

	master.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	buf := make([]byte, 4096)
	got, _ := master.Read(buf)
	if bytes.Contains(buf[:got], []byte("\x1b]11;?")) || bytes.Contains(buf[:got], []byte("\x1b[6n")) {
		t.Fatalf("bm asked the terminal a question: %q", buf[:got])
	}
	if !bytes.Contains(buf[:got], []byte("bm version")) {
		t.Fatalf("expected the version on the terminal, got %q", buf[:got])
	}
}
