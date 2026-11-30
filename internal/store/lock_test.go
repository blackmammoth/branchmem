package store

import (
	"bufio"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Not a real test: the process the test below starts, which takes the lock
// and then waits to be killed.
func TestHoldLockHelper(t *testing.T) {
	dir := os.Getenv("BM_HOLD_LOCK")
	if dir == "" {
		t.Skip("helper process")
	}
	(&Repo{Base: dir}).withLock(func() error {
		os.Stdout.WriteString("locked\n")
		time.Sleep(time.Minute)
		return nil
	})
}

func TestLockGoesAwayWithItsProcess(t *testing.T) {
	dir := t.TempDir()
	r := &Repo{Base: dir}
	holder := exec.Command(os.Args[0], "-test.run=TestHoldLockHelper")
	holder.Env = append(os.Environ(), "BM_HOLD_LOCK="+dir)
	out, _ := holder.StdoutPipe()
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "locked\n" {
		t.Fatalf("helper said %q", line)
	}

	defer func(w time.Duration) { LockWait = w }(LockWait)
	LockWait = 300 * time.Millisecond
	if err := r.withLock(func() error { return nil }); err == nil {
		t.Fatal("got the lock while another process holds it")
	}

	holder.Process.Kill() // like a kill -9
	holder.Wait()
	start := time.Now()
	if err := r.withLock(func() error { return nil }); err != nil {
		t.Fatalf("lock still held after its process died: %v", err)
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("took %v to get a lock nobody holds", time.Since(start))
	}
}
