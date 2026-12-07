//go:build linux

package hostd

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/rookery/forges"
)

// forgesTimeout bounds one CLI call, a listing of many pages included.
const forgesTimeout = 2 * time.Minute

// ForgesFacet is the name of a host's rookery.forges@1 facet, which serves
// the code hosts its agent account is signed in to.
func ForgesFacet(node string) string { return node + ".forges" }

// forgesFacet serves the code hosts through their CLIs and git, as the
// agent. The hub grants it as it grants the host.
func (d *Daemon) forgesFacet() (*node.Facet, error) {
	return forges.Facet(ForgesFacet(d.Node()), forges.Options{Host: forgesHost{d}, Wire: d.wire})
}

type forgesHost struct{ d *Daemon }

// forgesPath is the PATH the daemon gives a program run as the agent.
func forgesPath() string { return "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" }

func (h forgesHost) Locate(path string) (string, error) {
	return vcsHost(h).Locate(path)
}

func (h forgesHost) Has(cli string) bool {
	return lookLsp(cli, forgesPath()) != ""
}

func (h forgesHost) Run(ctx context.Context, argv []string, env map[string]string) ([]byte, error) {
	c, err := h.command(argv, env)
	if err != nil {
		return nil, err
	}
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	ctx, cancel := context.WithTimeout(ctx, forgesTimeout)
	defer cancel()
	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("running %s: %w", argv[0], err)
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = c.Process.Kill()
		case <-done:
		}
	}()
	err = c.Wait()
	close(done)
	if ctx.Err() != nil {
		return out.Bytes(), ctx.Err()
	}
	if err != nil {
		return out.Bytes(), fmt.Errorf("%s: %s", argv[0], failure(err, errb.String()))
	}
	return out.Bytes(), nil
}

func (h forgesHost) Stream(ctx context.Context, argv []string, env map[string]string, line func(string)) error {
	c, err := h.command(argv, env)
	if err != nil {
		return err
	}
	stdout, err := c.StdoutPipe()
	if err != nil {
		return fmt.Errorf("running %s: %w", argv[0], err)
	}
	stderr, err := c.StderrPipe()
	if err != nil {
		return fmt.Errorf("running %s: %w", argv[0], err)
	}
	if err := c.Start(); err != nil {
		return fmt.Errorf("running %s: %w", argv[0], err)
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = c.Process.Kill()
		case <-done:
		}
	}()
	var mu sync.Mutex
	var tail lineTail
	var wg sync.WaitGroup
	scan := func(r interface{ Read([]byte) (int, error) }, keep bool) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
		for sc.Scan() {
			text := sc.Text()
			if keep {
				tail.add(text)
			}
			mu.Lock()
			line(text)
			mu.Unlock()
		}
	}
	wg.Add(2)
	go scan(stdout, false)
	go scan(stderr, true)
	wg.Wait()
	err = c.Wait()
	close(done)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%s: %s", argv[0], failure(err, tail.String()))
	}
	return nil
}

// command builds the program as the agent, finding it on the PATH the
// daemon gives the agent.
func (h forgesHost) command(argv []string, env map[string]string) (*exec.Cmd, error) {
	if len(argv) == 0 {
		return nil, fmt.Errorf("%w: no program", errInvalid)
	}
	prog := argv[0]
	if !strings.Contains(prog, "/") {
		p := lookLsp(prog, forgesPath())
		if p == "" {
			return nil, fmt.Errorf("%w: %s is not on the agent's PATH", errUnavailable, prog)
		}
		prog = p
	}
	a, err := h.d.resolve("agent")
	if err != nil {
		return nil, err
	}
	return h.d.command(a, "agent", append([]string{prog}, argv[1:]...), "", env)
}

// failure is a program's error, with the last of what it said.
func failure(err error, stderr string) string {
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		if ee, ok := err.(*exec.ExitError); ok {
			return fmt.Sprintf("exit status %d", ee.ExitCode())
		}
		return err.Error()
	}
	if len(msg) > 4096 {
		msg = msg[len(msg)-4096:]
	}
	return msg
}

// lineTail keeps the last few lines a program said.
type lineTail struct {
	mu   sync.Mutex
	line []string
}

func (t *lineTail) add(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.line = append(t.line, s)
	if len(t.line) > 40 {
		t.line = t.line[len(t.line)-40:]
	}
}

func (t *lineTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.Join(t.line, "\n")
}
