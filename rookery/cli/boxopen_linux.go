//go:build linux

package cli

// box open: asks rookeryd where a URL a program wants to open goes, and
// opens the real browser here when it stays on the host's desktop
// (rookery.host Urls).

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// openAgentEnv wraps the browser as the agent, with the desktop's
// environment.
const openAgentEnv = "/usr/local/bin/agent-env"

// openGuard marks a browser that box started, so a program it starts
// cannot come back to box open and loop.
const openGuard = "ROOKERY_BOX_OPEN"

func runBoxOpen(ctx context.Context, e *Env, args []string) error {
	if os.Getenv(openGuard) != "" {
		return noDesktopBrowser(e)
	}
	var toUser bool
	var rest []string
	for _, a := range args {
		if a == "--user" {
			toUser = true
			continue
		}
		rest = append(rest, a)
	}
	if len(rest) != 1 {
		return usagef("box open [--user] URL")
	}
	raw := rest[0]
	program, pid := openParent()
	h, err := openBox(ctx)
	if err != nil {
		return openDesktop(e, raw, fmt.Sprintf("box: rookeryd is not reachable (%v); opening on the desktop", err))
	}
	f := map[string]any{"url": raw}
	if program != "" {
		f["program"] = program
	}
	if pid != 0 {
		f["pid"] = uint64(pid)
	}
	if toUser {
		f["toUser"] = true
	}
	in, err := h.t.Struct("OpenUrl", f)
	if err != nil {
		h.n.Close()
		return openDesktop(e, raw, fmt.Sprintf("box: rookeryd refused the URL (%v); opening on the desktop", err))
	}
	res, err := h.call(ctx, "Urls.open", in)
	h.n.Close()
	if err != nil {
		return openDesktop(e, raw, fmt.Sprintf("box: rookeryd is not reachable (%v); opening on the desktop", err))
	}
	f = h.fields("OpenResult", res)
	if h.t.EnumName(f["routed"]) == "user" {
		fmt.Fprintf(e.Stderr, "box: sent the sign-in to the user (request %d); finish it there.\n", uintOf(f["id"]))
		return nil
	}
	return openDesktop(e, raw, "")
}

// openParent is the program that asked box to open a URL, from /proc.
func openParent() (string, uint32) {
	pid := os.Getppid()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	if err != nil {
		return "", uint32(pid)
	}
	return strings.TrimSpace(string(b)), uint32(pid)
}

// openDesktop runs the host's own browser, detached, through the agent's
// environment when it is installed. A warning, when there is one, says why
// it went here.
func openDesktop(e *Env, raw, warning string) error {
	if warning != "" {
		fmt.Fprintln(e.Stderr, warning)
	}
	cmd, ok := desktopCommand(raw)
	if !ok {
		return noDesktopBrowser(e)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %s: %w", raw, err)
	}
	return cmd.Process.Release()
}

// noDesktopBrowser is what box open says when it cannot open a URL on the
// desktop, and when it was started from a browser it opened.
func noDesktopBrowser(e *Env) error {
	fmt.Fprintln(e.Stderr, "box: no desktop browser (google-chrome or firefox) to open URL; open it yourself")
	return exitCode(1)
}

// desktopCommand is the detached command that opens a URL on the desktop.
// It marks the browser's environment so a program the browser starts does
// not loop back to box.
func desktopCommand(raw string) (*exec.Cmd, bool) {
	argv, ok := desktopBrowser(raw)
	if !ok {
		return nil, false
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), openGuard+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, true
}

// desktopBrowser is the command that opens a URL on the desktop:
// google-chrome when it is installed, else firefox, and through agent-env
// when that exists. There is no xdg-open fallback: the workstation makes
// rookery-open.desktop the handler for http and https, so xdg-open would
// run box open again.
func desktopBrowser(raw string) ([]string, bool) {
	browser := ""
	for _, name := range []string{"google-chrome", "firefox"} {
		if p, err := exec.LookPath(name); err == nil {
			browser = p
			break
		}
	}
	if browser == "" {
		return nil, false
	}
	if _, err := os.Stat(openAgentEnv); err == nil {
		return []string{openAgentEnv, browser, raw}, true
	}
	return []string{browser, raw}, true
}
