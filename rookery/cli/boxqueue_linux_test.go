package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestQueuedTier(t *testing.T) {
	for in, want := range map[string]string{"heavy:1234": "heavy", "medium": "medium", "": "", ":12": ""} {
		if got, ok := queuedTier(in); got != want || ok != (want != "") {
			t.Errorf("queuedTier(%q) = %q, %v", in, got, ok)
		}
	}
}

func TestDurationText(t *testing.T) {
	for in, want := range map[time.Duration]string{30 * time.Minute: "30m", 2 * time.Hour: "2h", 90 * time.Second: "1m30s", 5 * time.Second: "5s", time.Hour + time.Minute: "1h1m"} {
		if got := durationText(in); got != want {
			t.Errorf("durationText(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestBoxRun(t *testing.T) {
	_, dir := hostEnv(t)
	t.Setenv("ROOKERY_SOCKET", filepath.Join(dir, "rookeryd.sock"))
	if err := os.MkdirAll(filepath.Join(dir, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "etc", "queue.json"), []byte(`{"tiers":{"heavy":1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	box := func(args ...string) (int, string, string) {
		return run(t, &Env{}, append([]string{"box", "run"}, args...)...)
	}

	// The command runs as box's child with its place in its environment.
	code, out, errOut := box("--tier", "heavy", "--timeout", "1m", "--", "sh", "-c", "echo $ROOKERY_QUEUE")
	if want := fmt.Sprintf("heavy:%d\n", os.Getpid()); code != 0 || out != want {
		t.Fatalf("run: %d %q %s", code, out, errOut)
	}
	if code, _, _ := box("--tier", "heavy", "--timeout", "1m", "--", "sh", "-c", "exit 3"); code != 3 {
		t.Fatalf("exit status: %d", code)
	}
	if code, _, errOut := box("--tier", "huge", "--timeout", "1m", "--", "true"); code == 0 || !strings.Contains(errOut, `no tier "huge"`) {
		t.Fatalf("unknown tier: %d %s", code, errOut)
	}
	if code, _, errOut := box("--tier", "heavy", "--", "true"); code != 2 || !strings.Contains(errOut, "--timeout") {
		t.Fatalf("no timeout: %d %s", code, errOut)
	}

	// A command past its timeout is stopped: 124.
	code, _, errOut = box("--tier", "heavy", "--timeout", "1s", "--", "sleep", "60")
	if code != 124 || !strings.Contains(errOut, "ran past its heavy timeout of 1s") {
		t.Fatalf("timeout: %d %s", code, errOut)
	}

	// While one command holds the only place, another gives up: 75.
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
	for _, f := range []string{started, release} {
		if err := syscall.Mkfifo(f, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	first := make(chan int, 1)
	go func() {
		c, _, _ := box("--tier", "heavy", "--timeout", "1m", "--", "sh", "-c", fmt.Sprintf("echo > %s; cat %s", started, release))
		first <- c
	}()
	f, err := os.Open(started) // blocks until the first command runs
	if err != nil {
		t.Fatal(err)
	}
	// Stay open: if the reader closed before the command's echo wrote to
	// the fifo, echo would die of SIGPIPE, the command would end, and its
	// place would be free for the no-wait run below.
	defer f.Close()
	code, _, errOut = box("--tier", "heavy", "--timeout", "1m", "--no-wait", "--", "true")
	if code != 75 || !strings.Contains(errOut, "box: waiting for a heavy place (0 ahead, 1/1 running) since ") || !strings.Contains(errOut, "no heavy place after 0s; try again later") {
		t.Fatalf("no-wait: %d %s", code, errOut)
	}
	code, out, _ = run(t, &Env{}, "box", "queue")
	if code != 0 || !strings.Contains(out, "heavy") || !strings.Contains(out, "running") {
		t.Fatalf("queue: %d %s", code, out)
	}

	// Inside a place, a command runs without queuing, even though the tier is full.
	t.Setenv("ROOKERY_QUEUE", "heavy:1")
	code, out, errOut = box("--", "echo", "inside")
	if code != 0 || out != "inside\n" || !strings.Contains(errOut, "box: already in a heavy place; running without queuing") {
		t.Fatalf("nested: %d %q %s", code, out, errOut)
	}
	t.Setenv("ROOKERY_QUEUE", "")

	w, err := os.OpenFile(release, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	if c := <-first; c != 0 {
		t.Fatalf("the first command ended with %d", c)
	}
}
