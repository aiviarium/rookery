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

func runBoxOpen(ctx context.Context, e *Env, args []string) error {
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
	argv := desktopBrowser(raw)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %s: %w", raw, err)
	}
	return cmd.Process.Release()
}

// desktopBrowser is the command that opens a URL on the desktop:
// google-chrome when it is installed, else firefox, else xdg-open with
// BROWSER unset so it does not come back to box, and through agent-env
// when that exists.
func desktopBrowser(raw string) []string {
	browser := ""
	for _, name := range []string{"google-chrome", "firefox"} {
		if p, err := exec.LookPath(name); err == nil {
			browser = p
			break
		}
	}
	xdg := false
	if browser == "" {
		xdg = true
		if p, err := exec.LookPath("xdg-open"); err == nil {
			browser = p
		} else {
			browser = "xdg-open"
		}
	}
	if _, err := os.Stat(openAgentEnv); err == nil {
		if xdg {
			// agent-env sources the desktop's environment, which sets
			// BROWSER again: drop it after that.
			return []string{openAgentEnv, "env", "-u", "BROWSER", browser, raw}
		}
		return []string{openAgentEnv, browser, raw}
	}
	if xdg {
		os.Unsetenv("BROWSER")
	}
	return []string{browser, raw}
}
